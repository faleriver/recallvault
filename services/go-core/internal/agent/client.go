package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var (
	// ErrFatalAuth indicates 401/403 (revoked or invalid rv_pat_), stopping retries immediately.
	ErrFatalAuth = errors.New("authentication rejected by server (check or regenerate rv_pat_ token)")
	// ErrNonRetryable indicates a client-side 4xx rejection (400/413/415) that should not be retried.
	ErrNonRetryable = errors.New("non-retryable server rejection")
)

type retryableHTTPError struct {
	StatusCode int
	RetryAfter time.Duration
	Body       string
}

func (e *retryableHTTPError) Error() string {
	return fmt.Sprintf("HTTP %d: %s", e.StatusCode, e.Body)
}

// SyncResult describes the outcome of synchronizing one local screenshot.
type SyncResult struct {
	ItemID       string
	SHA256       string
	Deduplicated bool
}

// Client handles streaming SHA-256 pre-checks and streaming multipart uploads to RecallVault Go Gateway.
type Client struct {
	serverURL   string
	pat         string
	httpClient  *http.Client
	maxRetries  int
	baseBackoff time.Duration
	logger      *slog.Logger
}

// NewClient creates an agent HTTP client targeting serverURL with Bearer rv_pat_ auth.
func NewClient(serverURL, pat string, httpClient *http.Client, logger *slog.Logger) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 45 * time.Second}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Client{
		serverURL:   strings.TrimRight(serverURL, "/"),
		pat:         strings.TrimSpace(pat),
		httpClient:  httpClient,
		maxRetries:  5,
		baseBackoff: 500 * time.Millisecond,
		logger:      logger,
	}
}

// VerifyAuth validates the configured rv_pat_ token against GET /direct/v1/auth/verify.
func (c *Client) VerifyAuth(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.serverURL+"/direct/v1/auth/verify", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.pat)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", ErrFatalAuth
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", fmt.Errorf("verify auth HTTP %d: %s", resp.StatusCode, string(b))
	}
	var payload struct {
		Username string `json:"username"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&payload)
	return payload.Username, nil
}

// StreamSHA256 computes a file's SHA-256 digest and byte size strictly by streaming (NEVER os.ReadFile).
func StreamSHA256(path string) (shaHex string, size int64, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = f.Close() }()

	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// CheckHash calls POST /direct/v1/ingest/check-hash to skip already-stored screenshots with 0 bytes uploaded.
func (c *Client) CheckHash(ctx context.Context, shaHex string) (exists bool, itemID string, err error) {
	body, err := json.Marshal(map[string][]string{"content_hashes": {shaHex}})
	if err != nil {
		return false, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.serverURL+"/direct/v1/ingest/check-hash", bytes.NewReader(body))
	if err != nil {
		return false, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.pat)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false, "", err
	}
	defer func() { _ = resp.Body.Close() }()

	if err := classifyStatus(resp); err != nil {
		return false, "", err
	}
	var parsed struct {
		Existing map[string]string `json:"existing"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return false, "", err
	}
	id, ok := parsed.Existing[shaHex]
	return ok, id, nil
}

// UploadFileStream streams a screenshot directly from disk via io.Pipe into multipart/form-data
// (O(1) constant memory, zero os.ReadFile) to POST /direct/v1/ingest/file.
func (c *Client) UploadFileStream(ctx context.Context, path, priority string) (SyncResult, error) {
	if priority == "" {
		priority = "realtime"
	}
	f, err := os.Open(path)
	if err != nil {
		return SyncResult{}, err
	}
	defer func() { _ = f.Close() }()

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	contentType := mw.FormDataContentType()

	go func() {
		defer func() { _ = pw.Close() }()
		if wErr := mw.WriteField("title", filepath.Base(path)); wErr != nil {
			_ = pw.CloseWithError(wErr)
			return
		}
		if wErr := mw.WriteField("source_channel", "agent"); wErr != nil {
			_ = pw.CloseWithError(wErr)
			return
		}
		if wErr := mw.WriteField("priority", priority); wErr != nil {
			_ = pw.CloseWithError(wErr)
			return
		}
		part, pErr := mw.CreateFormFile("file", filepath.Base(path))
		if pErr != nil {
			_ = pw.CloseWithError(pErr)
			return
		}
		if _, cErr := io.Copy(part, f); cErr != nil {
			_ = pw.CloseWithError(cErr)
			return
		}
		if closeErr := mw.Close(); closeErr != nil {
			_ = pw.CloseWithError(closeErr)
		}
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.serverURL+"/direct/v1/ingest/file", pr)
	if err != nil {
		_ = pr.Close()
		return SyncResult{}, err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+c.pat)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return SyncResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	if err := classifyStatus(resp); err != nil {
		return SyncResult{}, err
	}
	var item struct {
		ID          string `json:"id"`
		ContentHash string `json:"content_hash"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&item); err != nil {
		return SyncResult{}, fmt.Errorf("decode upload response: %w", err)
	}
	return SyncResult{
		ItemID:       item.ID,
		SHA256:       item.ContentHash,
		Deduplicated: resp.Header.Get("X-Recall-Deduplicated") == "true",
	}, nil
}

// SyncFileWithRetry computes streaming SHA-256, executes instant dedup check-hash,
// and streams upload on miss with exponential backoff (respecting 429 Retry-After,
// while aborting immediately on 401/400/413/415).
func (c *Client) SyncFileWithRetry(ctx context.Context, path, priority string) (SyncResult, error) {
	shaHex, _, err := StreamSHA256(path)
	if err != nil {
		return SyncResult{}, fmt.Errorf("hash %s: %w", path, err)
	}

	var lastErr error
	for attempt := 0; attempt <= c.maxRetries; attempt++ {
		if ctx.Err() != nil {
			return SyncResult{}, ctx.Err()
		}

		exists, itemID, checkErr := c.CheckHash(ctx, shaHex)
		if checkErr == nil {
			if exists {
				return SyncResult{
					ItemID:       itemID,
					SHA256:       shaHex,
					Deduplicated: true,
				}, nil
			}
			res, upErr := c.UploadFileStream(ctx, path, priority)
			if upErr == nil {
				if res.SHA256 == "" {
					res.SHA256 = shaHex
				}
				return res, nil
			}
			lastErr = upErr
		} else {
			lastErr = checkErr
		}

		// Immediately stop retrying on fatal auth (401/403) or bad client payloads (400/413/415).
		if errors.Is(lastErr, ErrFatalAuth) || errors.Is(lastErr, ErrNonRetryable) {
			return SyncResult{}, lastErr
		}

		if attempt == c.maxRetries {
			break
		}

		wait := c.baseBackoff << attempt
		if wait > 30*time.Second {
			wait = 30 * time.Second
		}
		var retryHTTP *retryableHTTPError
		if errors.As(lastErr, &retryHTTP) && retryHTTP.RetryAfter > 0 {
			wait = retryHTTP.RetryAfter
		}

		c.logger.Warn("sync attempt failed; retrying with backoff",
			"file", filepath.Base(path),
			"attempt", attempt+1,
			"wait", wait.String(),
			"error", lastErr,
		)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return SyncResult{}, ctx.Err()
		case <-timer.C:
		}
	}
	return SyncResult{}, fmt.Errorf("sync %s failed after %d retries: %w", path, c.maxRetries, lastErr)
}

func classifyStatus(resp *http.Response) error {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	msg := strings.TrimSpace(string(raw))

	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("%w (HTTP %d: %s)", ErrFatalAuth, resp.StatusCode, msg)
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType:
		return fmt.Errorf("%w (HTTP %d: %s)", ErrNonRetryable, resp.StatusCode, msg)
	case http.StatusTooManyRequests:
		retryAfter := parseRetryAfter(resp.Header.Get("Retry-After"))
		return &retryableHTTPError{StatusCode: resp.StatusCode, RetryAfter: retryAfter, Body: msg}
	default:
		return &retryableHTTPError{StatusCode: resp.StatusCode, Body: msg}
	}
}

func parseRetryAfter(header string) time.Duration {
	header = strings.TrimSpace(header)
	if header == "" {
		return 0
	}
	if secs, err := strconv.Atoi(header); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(header); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}
