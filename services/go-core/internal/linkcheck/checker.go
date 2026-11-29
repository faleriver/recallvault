// Package linkcheck implements RecallVault's low-priority anti-rot dead-link checker worker.
// It enforces SSRF protection, polite per-domain rate limiting, HEAD -> bounded GET fallback,
// and a strict false-positive-resistant state machine (403/429 anti-bot NEVER marks dead_404).
package linkcheck

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/faleriver/recallvault/services/go-core/internal/ingest"
	"github.com/faleriver/recallvault/services/go-core/internal/realtime"
	"github.com/faleriver/recallvault/services/go-core/internal/storage"
)

const (
	defaultMaxFallbackReadBytes = 4096 // 4 KiB cap when falling back from HEAD to GET
	defaultUserAgent            = "RecallVault-LinkChecker/1.0 (+https://github.com/faleriver/recallvault)"
)

// Store abstracts the PostgreSQL calls required by Checker.
type Store interface {
	ListDueLinkChecks(ctx context.Context, cooldown time.Duration, limit int) ([]storage.LinkCheckCandidate, error)
	UpdateLinkCheckResult(ctx context.Context, itemID, newStatus string, failures int) error
}

// ProbeOutcome captures the classification of one outbound URL probe.
type ProbeOutcome struct {
	NewStatus    string // "alive" | "dead_404" | "unreachable" | "n/a"
	NewFailures  int
	StatusCode   int
	UsedFallback bool
	SSRFBlocked  bool
	AntiBot      bool
}

// Config configures the periodic dead-link checker worker.
type Config struct {
	Store            Store
	Hub              *realtime.Hub
	HTTPClient       *http.Client // Defaults to ingest.NewSSRFSafeHTTPClient(10s)
	Logger           *slog.Logger
	Interval         time.Duration // Sweep interval (default 10m; <=0 disables loop)
	Cooldown         time.Duration // Minimum time before re-checking an URL (default 24h)
	DomainMinGap     time.Duration // Polite per-domain spacing (default 2s)
	BatchSize        int           // Max URLs per sweep (default 20)
	ConfirmThreshold int           // Consecutive 404/410 hits before marking dead_404 (default 2)
	SkipSSRFValidate bool          // Strictly false in production; only for localhost httptest unit tests
}

// Checker runs periodic SSRF-safe dead-link checks and emits SSE item.link_status events.
type Checker struct {
	store            Store
	hub              *realtime.Hub
	client           *http.Client
	logger           *slog.Logger
	interval         time.Duration
	cooldown         time.Duration
	domainMinGap     time.Duration
	batchSize        int
	confirmThreshold int
	skipSSRFValidate bool

	domainMu      sync.Mutex
	domainLastHit map[string]time.Time
}

// NewChecker initializes a dead-link Checker backed by an SSRF-safe HTTP client.
func NewChecker(cfg Config) *Checker {
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = ingest.NewSSRFSafeHTTPClient(10 * time.Second)
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Cooldown <= 0 {
		cfg.Cooldown = 24 * time.Hour
	}
	if cfg.DomainMinGap < 0 {
		cfg.DomainMinGap = 0
	} else if cfg.DomainMinGap == 0 {
		cfg.DomainMinGap = 2 * time.Second
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 20
	}
	if cfg.ConfirmThreshold < 1 {
		cfg.ConfirmThreshold = 2
	}
	return &Checker{
		store:            cfg.Store,
		hub:              cfg.Hub,
		client:           cfg.HTTPClient,
		logger:           cfg.Logger,
		interval:         cfg.Interval,
		cooldown:         cfg.Cooldown,
		domainMinGap:     cfg.DomainMinGap,
		batchSize:        cfg.BatchSize,
		confirmThreshold: cfg.ConfirmThreshold,
		skipSSRFValidate: cfg.SkipSSRFValidate,
		domainLastHit:    make(map[string]time.Time),
	}
}

// Run executes the low-priority periodic sweep loop until ctx is cancelled.
func (c *Checker) Run(ctx context.Context) {
	if c.interval <= 0 {
		<-ctx.Done()
		return
	}
	c.logger.Info("anti-rot dead-link checker started",
		"interval", c.interval.String(),
		"cooldown", c.cooldown.String(),
		"confirm_threshold", c.confirmThreshold,
	)

	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			c.logger.Info("anti-rot dead-link checker stopped")
			return
		case <-ticker.C:
			if _, err := c.RunOnce(ctx); err != nil && ctx.Err() == nil {
				c.logger.Warn("dead-link checker sweep failed", "error", err)
			}
		}
	}
}

// RunOnce processes one batch of due URLs from PostgreSQL.
func (c *Checker) RunOnce(ctx context.Context) (int, error) {
	due, err := c.store.ListDueLinkChecks(ctx, c.cooldown, c.batchSize)
	if err != nil {
		return 0, fmt.Errorf("list due link checks: %w", err)
	}
	checked := 0
	for _, item := range due {
		if ctx.Err() != nil {
			return checked, ctx.Err()
		}
		outcome := c.CheckCandidate(ctx, item)
		if err := c.store.UpdateLinkCheckResult(ctx, item.ID, outcome.NewStatus, outcome.NewFailures); err != nil {
			c.logger.Warn("update link check result failed", "item_id", item.ID, "error", err)
			continue
		}
		checked++

		if outcome.NewStatus != item.LinkStatus && c.hub != nil {
			c.hub.Publish(ctx, realtime.Event{
				Type:         "item.link_status",
				UserID:       item.UserID,
				ItemID:       item.ID,
				IngestStatus: item.IngestStatus,
				LinkStatus:   outcome.NewStatus,
			})
			c.logger.Info("item link_status updated",
				"item_id", item.ID,
				"old_status", item.LinkStatus,
				"new_status", outcome.NewStatus,
				"http_status", outcome.StatusCode,
				"failures", outcome.NewFailures,
			)
		}
	}
	return checked, nil
}

// CheckCandidate probes a single item's original_url and applies the strict false-positive-resistant state machine.
func (c *Checker) CheckCandidate(ctx context.Context, item storage.LinkCheckCandidate) ProbeOutcome {
	rawURL := strings.TrimSpace(item.OriginalURL)
	if rawURL == "" {
		return ProbeOutcome{NewStatus: item.LinkStatus, NewFailures: item.LinkCheckFailures}
	}

	var parsed *url.URL
	var err error
	if !c.skipSSRFValidate {
		parsed, err = ingest.ValidateOutboundURL(rawURL)
		if err != nil {
			// SSRF-blocked URLs (private IPs, localhost, non-http schemes) are never dialed and never marked dead_404.
			preserved := item.LinkStatus
			if preserved == "" || preserved == "n/a" {
				preserved = "unreachable"
			}
			return ProbeOutcome{
				NewStatus:   preserved,
				NewFailures: item.LinkCheckFailures,
				SSRFBlocked: true,
			}
		}
	} else {
		parsed, err = url.Parse(rawURL)
		if err != nil {
			return ProbeOutcome{NewStatus: "unreachable", NewFailures: item.LinkCheckFailures + 1}
		}
	}

	// Enforce polite per-domain spacing so we never hammer any origin host.
	if err := c.waitDomainSlot(ctx, strings.ToLower(parsed.Hostname())); err != nil {
		return ProbeOutcome{NewStatus: item.LinkStatus, NewFailures: item.LinkCheckFailures}
	}

	statusCode, usedFallback, probeErr := c.probeURL(ctx, parsed.String())
	if probeErr != nil {
		if errors.Is(probeErr, ingest.ErrSSRFBlocked) {
			preserved := item.LinkStatus
			if preserved == "" || preserved == "n/a" {
				preserved = "unreachable"
			}
			return ProbeOutcome{
				NewStatus:   preserved,
				NewFailures: item.LinkCheckFailures,
				SSRFBlocked: true,
			}
		}
		// Network error / DNS failure / timeout -> unreachable with backoff, NEVER dead_404.
		return ProbeOutcome{
			NewStatus:    "unreachable",
			NewFailures:  item.LinkCheckFailures + 1,
			UsedFallback: usedFallback,
		}
	}

	return ClassifyHTTPStatus(item.LinkStatus, item.LinkCheckFailures, statusCode, usedFallback, c.confirmThreshold)
}

// ClassifyHTTPStatus implements the deterministic link status state machine:
//   - 2xx / 3xx -> "alive" (resets failures to 0)
//   - 403 / 429 -> anti-bot / rate-limit: NEVER mark dead_404, preserve previous status (or "alive")
//   - 404 / 410 -> increment failures; mark "dead_404" once failures >= confirmThreshold (else "unreachable")
//   - 5xx / other -> "unreachable", increment failures, NEVER mark dead_404
func ClassifyHTTPStatus(
	prevStatus string,
	prevFailures int,
	statusCode int,
	usedFallback bool,
	confirmThreshold int,
) ProbeOutcome {
	if confirmThreshold < 1 {
		confirmThreshold = 2
	}

	switch {
	case statusCode >= 200 && statusCode < 400:
		return ProbeOutcome{
			NewStatus:    "alive",
			NewFailures:  0,
			StatusCode:   statusCode,
			UsedFallback: usedFallback,
		}
	case statusCode == http.StatusForbidden || statusCode == http.StatusTooManyRequests:
		// Anti-bot (Cloudflare/WAF 403) or rate-limit (429): strictly forbid false-positive dead_404!
		preserved := prevStatus
		if preserved == "" || preserved == "n/a" {
			preserved = "alive"
		}
		return ProbeOutcome{
			NewStatus:    preserved,
			NewFailures:  prevFailures,
			StatusCode:   statusCode,
			UsedFallback: usedFallback,
			AntiBot:      true,
		}
	case statusCode == http.StatusNotFound || statusCode == http.StatusGone:
		nextFailures := prevFailures + 1
		nextStatus := "unreachable"
		if nextFailures >= confirmThreshold {
			nextStatus = "dead_404"
		}
		return ProbeOutcome{
			NewStatus:    nextStatus,
			NewFailures:  nextFailures,
			StatusCode:   statusCode,
			UsedFallback: usedFallback,
		}
	default:
		// 5xx or unexpected status codes -> transient unreachable, never dead_404
		return ProbeOutcome{
			NewStatus:    "unreachable",
			NewFailures:  prevFailures + 1,
			StatusCode:   statusCode,
			UsedFallback: usedFallback,
		}
	}
}

func (c *Checker) probeURL(ctx context.Context, targetURL string) (statusCode int, usedFallback bool, err error) {
	code, err := c.doProbeRequest(ctx, http.MethodHead, targetURL)
	if err != nil {
		return 0, false, err
	}
	// Many servers reject HEAD with 405 Method Not Allowed or 501 Not Implemented;
	// automatically fall back to a strictly byte-capped GET probe.
	if code == http.StatusMethodNotAllowed || code == http.StatusNotImplemented {
		code, err = c.doProbeRequest(ctx, http.MethodGet, targetURL)
		return code, true, err
	}
	return code, false, nil
}

func (c *Checker) doProbeRequest(ctx context.Context, method, targetURL string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, method, targetURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")

	resp, err := c.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, defaultMaxFallbackReadBytes))
		_ = resp.Body.Close()
	}()
	return resp.StatusCode, nil
}

func (c *Checker) waitDomainSlot(ctx context.Context, host string) error {
	if host == "" || c.domainMinGap <= 0 {
		return nil
	}
	for {
		c.domainMu.Lock()
		last, ok := c.domainLastHit[host]
		now := time.Now()
		if !ok || now.Sub(last) >= c.domainMinGap {
			c.domainLastHit[host] = now
			// Keep map bounded if checking thousands of unique domains over months.
			if len(c.domainLastHit) > 4096 {
				c.domainLastHit = map[string]time.Time{host: now}
			}
			c.domainMu.Unlock()
			return nil
		}
		wait := c.domainMinGap - now.Sub(last)
		c.domainMu.Unlock()

		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
