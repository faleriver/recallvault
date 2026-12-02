// Package api implements the RecallVault Go HTTP gateway (direct uploads, blobs, SSE, search, auth, tokens).
package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	intelv1 "github.com/faleriver/recallvault/services/go-core/gen/intel/v1"
	"github.com/faleriver/recallvault/services/go-core/internal/auth"
	"github.com/faleriver/recallvault/services/go-core/internal/cluster"
	"github.com/faleriver/recallvault/services/go-core/internal/config"
	"github.com/faleriver/recallvault/services/go-core/internal/ingest"
	"github.com/faleriver/recallvault/services/go-core/internal/metrics"
	"github.com/faleriver/recallvault/services/go-core/internal/queue"
	"github.com/faleriver/recallvault/services/go-core/internal/realtime"
	"github.com/faleriver/recallvault/services/go-core/internal/search"
	"github.com/faleriver/recallvault/services/go-core/internal/seed"
	"github.com/faleriver/recallvault/services/go-core/internal/storage"
	"github.com/faleriver/recallvault/services/go-core/internal/telemetry"
)

// Server wires all RecallVault HTTP endpoints behind Go 1.22+ stdlib ServeMux.
type Server struct {
	cfg      config.Config
	repo     *storage.Repo
	blobs    *storage.LocalBlobStore
	queue    *queue.StreamsQueue
	limiter  *queue.RateLimiter
	thumbs   *ingest.ThumbnailPool
	fetcher  *ingest.URLFetcher
	searcher *search.Searcher
	hub      *realtime.Hub
	tickets  *auth.TicketSigner
	intel    intelv1.IntelligenceServiceClient
	cluster  *cluster.Service
	logger   *slog.Logger
	mux      *http.ServeMux

	authRLMu     sync.Mutex
	authRLWindow map[string][]time.Time
}

// Dependencies bundles collaborators for Server construction.
type Dependencies struct {
	Config   config.Config
	Repo     *storage.Repo
	Blobs    *storage.LocalBlobStore
	Queue    *queue.StreamsQueue
	Limiter  *queue.RateLimiter
	Thumbs   *ingest.ThumbnailPool
	Fetcher  *ingest.URLFetcher
	Searcher *search.Searcher
	Hub      *realtime.Hub
	Intel    intelv1.IntelligenceServiceClient
	Cluster  *cluster.Service
	Logger   *slog.Logger
}

// NewServer constructs an HTTP Server with all routes registered.
func NewServer(deps Dependencies) *Server {
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	clusterSvc := deps.Cluster
	if clusterSvc == nil && deps.Intel != nil && deps.Repo != nil {
		clusterSvc = cluster.NewService(cluster.Config{
			Store:    deps.Repo,
			Intel:    deps.Intel,
			Hub:      deps.Hub,
			Logger:   logger,
			DemoMode: deps.Config.DemoMode,
		})
	}
	s := &Server{
		cfg:          deps.Config,
		repo:         deps.Repo,
		blobs:        deps.Blobs,
		queue:        deps.Queue,
		limiter:      deps.Limiter,
		thumbs:       deps.Thumbs,
		fetcher:      deps.Fetcher,
		searcher:     deps.Searcher,
		hub:          deps.Hub,
		tickets:      auth.NewTicketSigner(deps.Config.TicketSecret),
		intel:        deps.Intel,
		cluster:      clusterSvc,
		logger:       logger,
		mux:          http.NewServeMux(),
		authRLWindow: make(map[string][]time.Time),
	}
	s.registerRoutes()
	return s
}

// Handler returns the root http.Handler wrapped with bounded-cardinality Prometheus RED metrics
// and zero-overhead optional OpenTelemetry middleware.
func (s *Server) Handler() http.Handler {
	return telemetry.HTTPMiddleware(s.metricsMiddleware(s.mux))
}

func (s *Server) registerRoutes() {
	// System & direct PAT verification (used by recall-agent and browser extension)
	s.mux.HandleFunc("GET /direct/v1/health", s.handleHealth)
	s.mux.HandleFunc("GET /direct/v1/auth/verify", s.handleVerifyDirectAuth)
	// Internal-only Prometheus 0.0.4 metrics endpoint (never exposed through Caddy /direct/*)
	s.mux.HandleFunc("GET /metrics", s.handleMetrics)

	// Internal BFF-only endpoint protected by X-Internal-Secret
	s.mux.HandleFunc("POST /internal/v1/tickets", s.handleMintInternalTicket)

	// Auth & first-run setup
	s.mux.HandleFunc("GET /api/v1/auth/status", s.handleAuthStatus)
	s.mux.HandleFunc("POST /api/v1/auth/setup", s.handleAuthSetup)
	s.mux.HandleFunc("POST /api/v1/auth/login", s.handleAuthLogin)

	// PAT token management
	s.mux.HandleFunc("GET /api/v1/tokens", s.handleListTokens)
	s.mux.HandleFunc("POST /api/v1/tokens", s.handleCreateToken)
	s.mux.HandleFunc("DELETE /api/v1/tokens/{id}", s.handleRevokeToken)

	// Direct data-plane ingestion (bypasses Next.js via Caddy /direct/*)
	s.mux.HandleFunc("POST /direct/v1/ingest/check-hash", s.handleCheckHash)
	s.mux.HandleFunc("POST /direct/v1/ingest/file", s.handleIngestFile)
	s.mux.HandleFunc("POST /direct/v1/ingest/webpage", s.handleIngestWebpage)
	s.mux.HandleFunc("POST /direct/v1/ingest/bookmarks", s.handleIngestBookmarks)

	// Direct binary blob & SSE streaming
	s.mux.HandleFunc("GET /direct/v1/blobs/{id}/thumb", s.handleServeThumb)
	s.mux.HandleFunc("GET /direct/v1/blobs/{id}/raw", s.handleServeRaw)
	s.mux.HandleFunc("GET /direct/v1/events/stream", s.handleSSE)

	// Search, feed, clusters, demo seed & collections
	s.mux.HandleFunc("GET /api/v1/search", s.handleSearch)
	s.mux.HandleFunc("GET /api/v1/items", s.handleListItems)
	s.mux.HandleFunc("GET /api/v1/items/{id}", s.handleGetItem)
	s.mux.HandleFunc("DELETE /api/v1/items/{id}", s.handleDeleteItem)
	s.mux.HandleFunc("POST /api/v1/items/{id}/retry", s.handleRetryItem)
	s.mux.HandleFunc("GET /api/v1/clusters", s.handleListClusters)
	s.mux.HandleFunc("POST /api/v1/clusters/recluster", s.handleRecluster)
	s.mux.HandleFunc("GET /api/v1/collections", s.handleListCollections)
	s.mux.HandleFunc("POST /api/v1/collections", s.handleCreateCollection)
	s.mux.HandleFunc("GET /api/v1/public/collections/{slug}", s.handleGetPublicCollection)
	s.mux.HandleFunc("POST /api/v1/demo/seed", s.handleLoadDemoSeed)
}

type authPrincipal struct {
	UserID string
	IsDemo bool
	Via    string // "ticket" | "pat" | "internal" | "demo"
}

func (s *Server) authenticate(r *http.Request, requiredPATScope, requiredTicketScope string) (authPrincipal, error) {
	// 1. Short-lived 30s HMAC ticket (header or query for SSE)
	ticket := strings.TrimSpace(r.Header.Get("X-Recall-Ticket"))
	if ticket == "" {
		ticket = strings.TrimSpace(r.URL.Query().Get("ticket"))
	}
	if ticket != "" {
		claims, err := s.tickets.Verify(ticket, requiredTicketScope)
		if err != nil {
			return authPrincipal{}, fmt.Errorf("invalid ticket: %w", err)
		}
		return authPrincipal{UserID: claims.UserID, Via: "ticket"}, nil
	}

	// 2. Trusted Next.js BFF internal call via X-Internal-Secret + X-User-ID
	if sec := r.Header.Get("X-Internal-Secret"); sec != "" {
		if !auth.VerifyInternalSecret(sec, s.cfg.InternalSecret) {
			return authPrincipal{}, errors.New("invalid internal secret")
		}
		uid := strings.TrimSpace(r.Header.Get("X-User-ID"))
		if uid == "" {
			return authPrincipal{}, errors.New("missing X-User-ID")
		}
		return authPrincipal{UserID: uid, Via: "internal"}, nil
	}

	// 3. Personal Access Token (Bearer rv_pat_...) for recall-agent and browser extension
	if authz := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(authz, "Bearer ") {
		rawTok := strings.TrimSpace(strings.TrimPrefix(authz, "Bearer "))
		if !strings.HasPrefix(rawTok, auth.PATPrefix) {
			return authPrincipal{}, errors.New("invalid PAT prefix")
		}
		tok, err := s.repo.LookupActivePAT(r.Context(), auth.HashPAT(rawTok))
		if err != nil {
			return authPrincipal{}, errors.New("invalid or revoked PAT")
		}
		if requiredPATScope != "" && !auth.HasScope(tok.Scopes, requiredPATScope) {
			return authPrincipal{}, fmt.Errorf("PAT missing required scope %q", requiredPATScope)
		}
		return authPrincipal{UserID: tok.UserID, Via: "pat"}, nil
	}

	// 4. Zero-login DEMO_MODE sandbox fallback
	if s.cfg.DemoMode {
		u, err := s.repo.EnsureDemoUser(r.Context())
		if err != nil {
			return authPrincipal{}, fmt.Errorf("resolve demo user: %w", err)
		}
		return authPrincipal{UserID: u.ID, IsDemo: true, Via: "demo"}, nil
	}

	return authPrincipal{}, errors.New("authentication required")
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	resp := map[string]any{
		"status":    "ok",
		"mode":      s.cfg.Mode,
		"demo_mode": s.cfg.DemoMode,
	}
	if s.intel != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 300*time.Millisecond)
		defer cancel()
		if tel, err := s.intel.GetWorkerTelemetry(ctx, &intelv1.GetWorkerTelemetryRequest{}); err == nil {
			resp["py_intel"] = map[string]any{
				"models_loaded":      tel.GetModelsLoaded(),
				"models_downloading": tel.GetModelsDownloading(),
				"rss_memory_bytes":   tel.GetRssMemoryBytes(),
				"pending_batch_size": tel.GetPendingBatchSize(),
				"avg_inference_ms":   tel.GetAvgInferenceMs(),
				"model_version":      tel.GetModelVersion(),
			}
		} else {
			resp["py_intel"] = map[string]any{"status": "unreachable"}
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleVerifyDirectAuth(w http.ResponseWriter, r *http.Request) {
	p, err := s.authenticate(r, "ingest:write", "")
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return
	}
	u, err := s.repo.GetUserByID(r.Context(), p.UserID)
	username := "user"
	if err == nil {
		username = u.Username
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"valid":    true,
		"user_id":  p.UserID,
		"username": username,
		"via":      p.Via,
	})
}

func (s *Server) handleMintInternalTicket(w http.ResponseWriter, r *http.Request) {
	if !auth.VerifyInternalSecret(r.Header.Get("X-Internal-Secret"), s.cfg.InternalSecret) {
		writeError(w, http.StatusUnauthorized, "unauthorized", "invalid X-Internal-Secret")
		return
	}
	var body struct {
		UserID string `json:"user_id"`
		Scope  string `json:"scope"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json body")
		return
	}
	targetUserID := strings.TrimSpace(body.UserID)
	if s.cfg.DemoMode && (targetUserID == "" || targetUserID == "demo") {
		demoUser, err := s.repo.EnsureDemoUser(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "db_error", err.Error())
			return
		}
		targetUserID = demoUser.ID
	}
	if targetUserID == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "user_id is required")
		return
	}
	ttl := auth.DefaultTicketTTL
	if body.Scope == auth.ScopeBlobRead {
		ttl = auth.BlobReadTicketTTL
	}
	tok, exp, err := s.tickets.Mint(targetUserID, body.Scope, ttl)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "ticket_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ticket":     tok,
		"expires_at": exp.Format(time.RFC3339),
	})
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	n, err := s.repo.CountNonDemoUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	demoLoaded, _ := s.repo.AnyDemoLoaded(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"initialized": n > 0,
		"demo_mode":   s.cfg.DemoMode,
		"demo_loaded": demoLoaded,
	})
}

func (s *Server) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	if !s.enforceAuthRateLimit(w, r) {
		return
	}
	if s.cfg.DemoMode {
		writeError(w, http.StatusForbidden, "demo_protected", "admin setup is disabled in DEMO_MODE")
		return
	}
	n, err := s.repo.CountNonDemoUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	if n > 0 {
		writeError(w, http.StatusConflict, "already_initialized", "local admin account already exists")
		return
	}

	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json body")
		return
	}
	body.Username = strings.TrimSpace(body.Username)
	if len(body.Username) < 3 {
		writeError(w, http.StatusBadRequest, "bad_request", "username must be at least 3 characters")
		return
	}
	hash, err := auth.HashPassword(body.Password)
	if err != nil {
		writeError(w, http.StatusBadRequest, "weak_password", err.Error())
		return
	}
	user, err := s.repo.CreateUser(r.Context(), body.Username, hash, "admin", false)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, user)
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if !s.enforceAuthRateLimit(w, r) {
		metrics.Default.IncAuthLogin("rate_limited")
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json body")
		return
	}
	u, err := s.repo.GetUserByUsername(r.Context(), strings.TrimSpace(body.Username))
	if err != nil || u.IsDemo {
		metrics.Default.IncAuthLogin("invalid")
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "invalid username or password")
		return
	}
	ok, err := auth.VerifyPassword(body.Password, u.PasswordHash)
	if err != nil || !ok {
		metrics.Default.IncAuthLogin("invalid")
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "invalid username or password")
		return
	}
	metrics.Default.IncAuthLogin("ok")
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) handleListTokens(w http.ResponseWriter, r *http.Request) {
	p, err := s.authenticate(r, "read", "")
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return
	}
	toks, err := s.repo.ListAPITokens(r.Context(), p.UserID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	if toks == nil {
		toks = []storage.APIToken{}
	}
	writeJSON(w, http.StatusOK, toks)
}

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	p, err := s.authenticate(r, "", "")
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return
	}
	if s.cfg.DemoMode && p.IsDemo {
		writeError(w, http.StatusForbidden, "demo_protected", "cannot create PATs in public DEMO_MODE")
		return
	}
	var body struct {
		Name   string   `json:"name"`
		Scopes []string `json:"scopes"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json body")
		return
	}
	if strings.TrimSpace(body.Name) == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "name is required")
		return
	}
	if len(body.Scopes) == 0 {
		body.Scopes = []string{"read", "ingest:write"}
	}
	gen, err := auth.GeneratePAT()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "token_error", err.Error())
		return
	}
	tok, err := s.repo.CreateAPIToken(r.Context(), p.UserID, strings.TrimSpace(body.Name), gen.Prefix, gen.HashHex, body.Scopes)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":              tok.ID,
		"name":            tok.Name,
		"token_prefix":    tok.TokenPrefix,
		"scopes":          tok.Scopes,
		"created_at":      tok.CreatedAt,
		"plaintext_token": gen.Plaintext,
	})
}

func (s *Server) handleRevokeToken(w http.ResponseWriter, r *http.Request) {
	p, err := s.authenticate(r, "", "")
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return
	}
	if s.cfg.DemoMode && p.IsDemo {
		writeError(w, http.StatusForbidden, "demo_protected", "cannot revoke PATs in public DEMO_MODE")
		return
	}
	if err := s.repo.RevokeAPIToken(r.Context(), p.UserID, r.PathValue("id")); err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "token not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleCheckHash(w http.ResponseWriter, r *http.Request) {
	p, err := s.authenticate(r, "ingest:write", "upload")
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return
	}
	var body struct {
		ContentHashes []string `json:"content_hashes"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json body")
		return
	}
	existing, err := s.repo.CheckExistingHashes(r.Context(), p.UserID, body.ContentHashes)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"existing": existing})
}

func (s *Server) enforceRateLimit(w http.ResponseWriter, r *http.Request, userID, bucket string) bool {
	if s.limiter == nil {
		return true
	}
	res, err := s.limiter.Allow(r.Context(), fmt.Sprintf("rl:%s:%s", bucket, userID), s.cfg.RateLimitPerMinute, time.Minute)
	if err != nil {
		s.logger.Warn("rate limiter error (fail-open)", "error", err)
		return true
	}
	if !res.Allowed {
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(res.RetryAfter.Seconds()))))
		writeError(w, http.StatusTooManyRequests, "rate_limited", "rate limit exceeded")
		return false
	}
	return true
}

// handleIngestFile streams multipart uploads via http.MaxBytesReader + MultipartReader + io.TeeReader
// directly to content-addressed disk storage without ever calling io.ReadAll on the upload body.
func (s *Server) handleIngestFile(w http.ResponseWriter, r *http.Request) {
	p, err := s.authenticate(r, "ingest:write", "upload")
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return
	}
	if !s.enforceRateLimit(w, r, p.UserID, "ingest") {
		return
	}

	// Hard body ceiling on incoming stream (default 25 MiB + multipart overhead).
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MaxUploadBytes+(1<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "expected multipart/form-data")
		return
	}

	var saved storage.SavedBlob
	hasFile := false
	title := ""
	filename := ""
	sourceChannel := "web_drop"
	priority := queue.PriorityRealtime

	for {
		part, partErr := mr.NextPart()
		if errors.Is(partErr, io.EOF) {
			break
		}
		if partErr != nil {
			writeError(w, http.StatusRequestEntityTooLarge, "upload_error", partErr.Error())
			return
		}
		name := part.FormName()
		switch name {
		case "file":
			filename = part.FileName()
			saved, err = s.blobs.SaveStream(part, s.cfg.MaxUploadBytes)
			_ = part.Close()
			if err != nil {
				status := http.StatusBadRequest
				if errors.Is(err, storage.ErrUnsupportedMagic) {
					status = http.StatusUnsupportedMediaType
				}
				writeError(w, status, "invalid_file", err.Error())
				return
			}
			hasFile = true
		case "title":
			b, _ := io.ReadAll(io.LimitReader(part, 1024))
			_ = part.Close()
			title = strings.TrimSpace(string(b))
		case "source_channel":
			b, _ := io.ReadAll(io.LimitReader(part, 64))
			_ = part.Close()
			if v := strings.TrimSpace(string(b)); v != "" {
				sourceChannel = v
			}
		case "priority":
			b, _ := io.ReadAll(io.LimitReader(part, 32))
			_ = part.Close()
			if strings.EqualFold(strings.TrimSpace(string(b)), "bulk") {
				priority = queue.PriorityBulk
			}
		default:
			_, _ = io.Copy(io.Discard, part)
			_ = part.Close()
		}
	}

	if !hasFile {
		writeError(w, http.StatusBadRequest, "bad_request", "multipart field 'file' is required")
		return
	}
	if title == "" {
		title = filename
	}
	if title == "" {
		title = "Untitled Capture"
	}

	kind := "screenshot"
	if saved.MIMEType == "application/pdf" {
		kind = "pdf"
	} else if !strings.HasPrefix(saved.MIMEType, "image/") {
		kind = "note"
	}

	var thumbKey *string
	var origW, origH *int
	if strings.HasPrefix(saved.MIMEType, "image/") && s.thumbs != nil {
		f, openErr := s.blobs.Open(saved.Key)
		if openErr == nil {
			tr, thumbErr := s.thumbs.Generate(r.Context(), f, ingest.DefaultThumbMaxWidth)
			_ = f.Close()
			if thumbErr == nil {
				tk, saveErr := s.blobs.SaveDerived(saved.SHA256Hex, "thumb.jpg", tr.JPEGBytes)
				if saveErr == nil {
					thumbKey = &tk
				} else {
					s.logger.Warn("save derived thumbnail failed", "error", saveErr)
				}
				wVal, hVal := tr.OriginalWidth, tr.OriginalHeight
				origW, origH = &wVal, &hVal
			} else {
				s.logger.Warn("thumbnail generation failed", "error", thumbErr)
			}
		}
	}

	cleanMarkdown := ""
	summarySnippet := ""
	ftsInput := title
	if kind == "note" && strings.HasPrefix(saved.MIMEType, "text/") {
		if f, openErr := s.blobs.Open(saved.Key); openErr == nil {
			rawText, readErr := io.ReadAll(io.LimitReader(f, 256<<10))
			_ = f.Close()
			if readErr == nil && utf8.Valid(rawText) {
				cleanMarkdown = strings.TrimSpace(string(rawText))
				if cleanMarkdown != "" {
					ftsInput = title + " " + cleanMarkdown
					compact := strings.Join(strings.Fields(cleanMarkdown), " ")
					runes := []rune(compact)
					if len(runes) > 240 {
						summarySnippet = string(runes[:240]) + "..."
					} else {
						summarySnippet = compact
					}
				}
			}
		}
	}

	storageKey := saved.Key
	mimeType := saved.MIMEType
	item, dedup, err := s.repo.CreateOrGetItem(r.Context(), storage.CreateItemParams{
		UserID:         p.UserID,
		Kind:           kind,
		SourceChannel:  sourceChannel,
		Title:          title,
		ContentHash:    saved.SHA256Hex,
		StorageKey:     &storageKey,
		ThumbKey:       thumbKey,
		MIMEType:       &mimeType,
		Width:          origW,
		Height:         origH,
		SizeBytes:      saved.SizeBytes,
		LinkStatus:     "n/a",
		CleanMarkdown:  cleanMarkdown,
		SummarySnippet: summarySnippet,
		FTSTokens:      ingest.TokenizeBilingual(ftsInput),
	}, priority)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}

	if dedup {
		metrics.Default.IncIngest(kind, true)
		s.signItemSummary(p.UserID, &item)
		w.Header().Set("X-Recall-Deduplicated", "true")
		writeJSON(w, http.StatusOK, item)
		return
	}
	metrics.Default.IncIngest(kind, false)

	if s.queue != nil {
		if _, err := s.queue.Enqueue(r.Context(), priority, item.ID, p.UserID); err != nil {
			s.logger.Error("enqueue file item failed", "item_id", item.ID, "error", err)
		}
	}
	if s.hub != nil {
		s.hub.Publish(r.Context(), realtime.Event{
			Type:         "item.created",
			UserID:       p.UserID,
			ItemID:       item.ID,
			IngestStatus: item.IngestStatus,
		})
	}
	s.signItemSummary(p.UserID, &item)
	writeJSON(w, http.StatusAccepted, item)
}

func (s *Server) handleIngestWebpage(w http.ResponseWriter, r *http.Request) {
	p, err := s.authenticate(r, "ingest:write", "upload")
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return
	}
	if !s.enforceRateLimit(w, r, p.UserID, "ingest") {
		return
	}

	var body struct {
		URL           string `json:"url"`
		Title         string `json:"title"`
		RawHTML       string `json:"raw_html"`
		HTMLSnapshot  string `json:"html_snapshot"`
		SelectedText  string `json:"selected_text"`
		OGImage       string `json:"og_image"`
		SourceChannel string `json:"source_channel"`
		Priority      string `json:"priority"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, s.cfg.MaxFetchBytes)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json body")
		return
	}
	if strings.TrimSpace(body.URL) == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "url is required")
		return
	}
	normURL, err := ingest.NormalizeURL(body.URL)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_url", err.Error())
		return
	}

	inlineHTML := strings.TrimSpace(body.HTMLSnapshot)
	if inlineHTML == "" {
		inlineHTML = strings.TrimSpace(body.RawHTML)
	}

	var page ingest.FetchedPage
	if inlineHTML != "" {
		// Extension / client provided rendered DOM snapshot directly: NEVER perform outbound fetch.
		page = s.fetcher.SanitizeDOM(body.URL, normURL, body.Title, inlineHTML)
	} else {
		page, err = s.fetcher.Fetch(r.Context(), body.URL)
		if err != nil {
			status := http.StatusBadGateway
			if errors.Is(err, ingest.ErrSSRFBlocked) {
				status = http.StatusForbidden
			}
			writeError(w, status, "fetch_failed", err.Error())
			return
		}
		if strings.TrimSpace(body.Title) != "" {
			page.Title = strings.TrimSpace(body.Title)
		}
	}

	if sel := strings.TrimSpace(body.SelectedText); sel != "" {
		page.CleanText = "> " + sel + "\n\n" + page.CleanText
		if len([]rune(sel)) <= 240 {
			page.Summary = sel
		}
	}

	sum := sha256.Sum256([]byte("webpage:" + normURL))
	hashHex := hex.EncodeToString(sum[:])

	var snapshotKey *string
	if page.SanitizedHTML != "" {
		if sk, saveErr := s.blobs.SaveDerived(hashHex, "snapshot.html", []byte(page.SanitizedHTML)); saveErr == nil {
			snapshotKey = &sk
		}
	}

	src := strings.TrimSpace(body.SourceChannel)
	if src == "" {
		src = "web_drop"
	}
	prio := queue.PriorityRealtime
	if strings.EqualFold(body.Priority, "bulk") {
		prio = queue.PriorityBulk
	}
	origURL := body.URL
	mimeHTML := "text/html"
	ftsTokens := ingest.TokenizeBilingual(page.Title + " " + page.CleanText)

	item, dedup, err := s.repo.CreateOrGetItem(r.Context(), storage.CreateItemParams{
		UserID:         p.UserID,
		Kind:           "webpage",
		SourceChannel:  src,
		Title:          page.Title,
		OriginalURL:    &origURL,
		NormalizedURL:  &normURL,
		ContentHash:    hashHex,
		SnapshotKey:    snapshotKey,
		MIMEType:       &mimeHTML,
		SizeBytes:      int64(len(page.SanitizedHTML)),
		LinkStatus:     "alive",
		CleanMarkdown:  page.CleanText,
		SummarySnippet: page.Summary,
		FTSTokens:      ftsTokens,
	}, prio)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	if dedup {
		w.Header().Set("X-Recall-Deduplicated", "true")
		writeJSON(w, http.StatusOK, item)
		return
	}
	if s.queue != nil {
		_, _ = s.queue.Enqueue(r.Context(), prio, item.ID, p.UserID)
	}
	if s.hub != nil {
		s.hub.Publish(r.Context(), realtime.Event{
			Type:         "item.created",
			UserID:       p.UserID,
			ItemID:       item.ID,
			IngestStatus: item.IngestStatus,
		})
	}
	writeJSON(w, http.StatusAccepted, item)
}

func (s *Server) handleIngestBookmarks(w http.ResponseWriter, r *http.Request) {
	p, err := s.authenticate(r, "ingest:write", "upload")
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 20<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "expected multipart/form-data")
		return
	}
	var entries []ingest.BookmarkEntry
	for {
		part, partErr := mr.NextPart()
		if errors.Is(partErr, io.EOF) {
			break
		}
		if partErr != nil {
			writeError(w, http.StatusBadRequest, "bad_request", partErr.Error())
			return
		}
		if part.FormName() == "file" {
			entries, err = ingest.ParseBookmarksHTML(part, 5000)
			_ = part.Close()
			if err != nil {
				writeError(w, http.StatusBadRequest, "parse_error", err.Error())
				return
			}
			break
		}
		_ = part.Close()
	}

	queued := 0
	deduped := 0
	for _, e := range entries {
		normURL, normErr := ingest.NormalizeURL(e.URL)
		if normErr != nil {
			continue
		}
		sum := sha256.Sum256([]byte("bookmark:" + normURL))
		hashHex := hex.EncodeToString(sum[:])
		orig := e.URL
		item, isDup, createErr := s.repo.CreateOrGetItem(r.Context(), storage.CreateItemParams{
			UserID:         p.UserID,
			Kind:           "bookmark",
			SourceChannel:  "bookmark_import",
			Title:          e.Title,
			OriginalURL:    &orig,
			NormalizedURL:  &normURL,
			ContentHash:    hashHex,
			LinkStatus:     "alive",
			CleanMarkdown:  e.Title + "\n" + e.URL,
			SummarySnippet: e.URL,
			FTSTokens:      ingest.TokenizeBilingual(e.Title + " " + e.URL),
		}, queue.PriorityBulk)
		if createErr != nil {
			continue
		}
		if isDup {
			deduped++
			continue
		}
		if s.queue != nil {
			_, _ = s.queue.Enqueue(r.Context(), queue.PriorityBulk, item.ID, p.UserID)
		}
		queued++
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"total_parsed": len(entries),
		"queued":       queued,
		"deduplicated": deduped,
	})
}

func (s *Server) handleServeThumb(w http.ResponseWriter, r *http.Request) {
	s.serveItemBlob(w, r, true)
}

func (s *Server) handleServeRaw(w http.ResponseWriter, r *http.Request) {
	s.serveItemBlob(w, r, false)
}

func (s *Server) serveItemBlob(w http.ResponseWriter, r *http.Request, thumb bool) {
	p, err := s.authenticate(r, "read", auth.ScopeBlobRead)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return
	}
	item, err := s.repo.GetItemSummary(r.Context(), p.UserID, r.PathValue("id"))
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "item not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	var key string
	contentType := "application/octet-stream"
	if thumb {
		if item.ThumbKey == nil || *item.ThumbKey == "" {
			writeError(w, http.StatusNotFound, "not_found", "thumbnail not available")
			return
		}
		key = *item.ThumbKey
		contentType = "image/jpeg"
	} else {
		if item.StorageKey == nil || *item.StorageKey == "" {
			writeError(w, http.StatusNotFound, "not_found", "raw asset not available")
			return
		}
		key = *item.StorageKey
		if item.MIMEType != nil && *item.MIMEType != "" {
			contentType = *item.MIMEType
		}
	}

	f, err := s.blobs.Open(key)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "blob missing on disk")
		return
	}
	defer func() { _ = f.Close() }()

	stat, err := f.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "io_error", err.Error())
		return
	}
	// Mandatory attachment security headers
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("Cache-Control", "private, max-age=86400, immutable")
	if mediaType, _, parseErr := mime.ParseMediaType(contentType); parseErr == nil {
		w.Header().Set("Content-Type", mediaType)
	}
	http.ServeContent(w, r, item.ID, stat.ModTime(), f)
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	p, err := s.authenticate(r, "read", "sse")
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "sse_unsupported", "streaming unsupported")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	client, unsub := s.hub.Subscribe(p.UserID)
	defer unsub()

	_, _ = fmt.Fprintf(w, "event: connected\ndata: {\"user_id\":%q}\n\n", p.UserID)
	flusher.Flush()

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case evt, open := <-client.Ch:
			if !open {
				return
			}
			payload, err := json.Marshal(evt)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", evt.Type, payload)
			flusher.Flush()
		}
	}
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	p, err := s.authenticate(r, "read", "")
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	res, err := s.searcher.Search(r.Context(), search.QueryParams{
		UserID:     p.UserID,
		Query:      r.URL.Query().Get("q"),
		Kind:       r.URL.Query().Get("kind"),
		LinkStatus: r.URL.Query().Get("link_status"),
		Limit:      limit,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "search_error", err.Error())
		return
	}
	s.signSearchResponse(p.UserID, &res)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleListItems(w http.ResponseWriter, r *http.Request) {
	p, err := s.authenticate(r, "read", "")
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	var cursor *time.Time
	if rawCursor := strings.TrimSpace(r.URL.Query().Get("cursor")); rawCursor != "" {
		if parsed, parseErr := time.Parse(time.RFC3339Nano, rawCursor); parseErr == nil {
			cursor = &parsed
		}
	}
	items, err := s.repo.ListItems(
		r.Context(),
		p.UserID,
		r.URL.Query().Get("kind"),
		r.URL.Query().Get("link_status"),
		r.URL.Query().Get("cluster_id"),
		limit,
		cursor,
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	if items == nil {
		items = []storage.ItemSummary{}
	}
	s.signItemSummaries(p.UserID, items)
	var nextCursor *string
	if len(items) > 0 {
		nc := items[len(items)-1].CreatedAt.UTC().Format(time.RFC3339Nano)
		nextCursor = &nc
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"next_cursor": nextCursor,
	})
}

func (s *Server) handleGetItem(w http.ResponseWriter, r *http.Request) {
	p, err := s.authenticate(r, "read", "")
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return
	}
	detail, err := s.repo.GetItemDetail(r.Context(), p.UserID, r.PathValue("id"))
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "item not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	s.signItemDetail(p.UserID, &detail)
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleDeleteItem(w http.ResponseWriter, r *http.Request) {
	p, err := s.authenticate(r, "ingest:write", "")
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return
	}
	keys, err := s.repo.DeleteItem(r.Context(), p.UserID, r.PathValue("id"), s.cfg.DemoMode)
	if err != nil {
		switch {
		case errors.Is(err, storage.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", "item not found")
		case errors.Is(err, storage.ErrDemoSeedProtected):
			writeError(w, http.StatusForbidden, "demo_protected", err.Error())
		default:
			writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		}
		return
	}
	for _, k := range keys {
		_ = s.blobs.Delete(k)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListClusters(w http.ResponseWriter, r *http.Request) {
	p, err := s.authenticate(r, "read", "")
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return
	}
	clusters, err := s.repo.ListClusters(r.Context(), p.UserID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	if clusters == nil {
		clusters = []storage.AutoCluster{}
	}
	writeJSON(w, http.StatusOK, clusters)
}

func (s *Server) handleListCollections(w http.ResponseWriter, r *http.Request) {
	p, err := s.authenticate(r, "read", "")
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return
	}
	cols, err := s.repo.ListCollections(r.Context(), p.UserID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	if cols == nil {
		cols = []storage.Collection{}
	}
	writeJSON(w, http.StatusOK, cols)
}

func (s *Server) handleRetryItem(w http.ResponseWriter, r *http.Request) {
	p, err := s.authenticate(r, "ingest:write", "")
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return
	}
	item, err := s.repo.GetItemSummary(r.Context(), p.UserID, r.PathValue("id"))
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "item not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	if s.queue != nil {
		_, _ = s.queue.Enqueue(r.Context(), queue.PriorityRealtime, item.ID, p.UserID)
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"item_id": item.ID, "status": "requeued"})
}

func (s *Server) handleRecluster(w http.ResponseWriter, r *http.Request) {
	p, err := s.authenticate(r, "ingest:write", "")
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return
	}
	if s.cluster == nil {
		writeError(w, http.StatusServiceUnavailable, "intel_unavailable", "py-intel gRPC unavailable")
		return
	}
	clusters, err := s.cluster.ReclusterUser(r.Context(), p.UserID, 3, true)
	if err != nil {
		switch {
		case errors.Is(err, cluster.ErrReclusterInProgress):
			writeError(w, http.StatusConflict, "recluster_in_progress", err.Error())
		case errors.Is(err, cluster.ErrReclusterCooldown):
			w.Header().Set("Retry-After", strconv.Itoa(s.cluster.DemoCooldownSeconds()))
			writeError(w, http.StatusTooManyRequests, "demo_recluster_cooldown", "Please wait a moment before re-running HDBSCAN clustering in public Demo Mode")
		default:
			writeError(w, http.StatusBadGateway, "recluster_failed", err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, clusters)
}

func (s *Server) handleCreateCollection(w http.ResponseWriter, r *http.Request) {
	p, err := s.authenticate(r, "ingest:write", "")
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return
	}
	var body struct {
		Title       string   `json:"title"`
		Description string   `json:"description"`
		IsPublic    bool     `json:"is_public"`
		ShareSlug   string   `json:"share_slug"`
		ItemIDs     []string `json:"item_ids"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json body")
		return
	}
	body.Title = strings.TrimSpace(body.Title)
	if body.Title == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "title is required")
		return
	}
	var slugPtr *string
	if sl := strings.TrimSpace(body.ShareSlug); sl != "" {
		slugPtr = &sl
	}
	col, err := s.repo.CreateCollection(r.Context(), p.UserID, body.Title, strings.TrimSpace(body.Description), body.IsPublic, slugPtr, body.ItemIDs)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, col)
}

func (s *Server) handleGetPublicCollection(w http.ResponseWriter, r *http.Request) {
	col, ownerID, err := s.repo.GetPublicCollectionBySlug(r.Context(), r.PathValue("slug"))
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "public collection not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	s.signItemSummaries(ownerID, col.Items)
	writeJSON(w, http.StatusOK, col)
}

func (s *Server) handleLoadDemoSeed(w http.ResponseWriter, r *http.Request) {
	p, err := s.authenticate(r, "ingest:write", "")
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return
	}
	res, err := seed.LoadBilingualDemo(r.Context(), s.repo, s.blobs, s.thumbs, s.queue, p.UserID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "seed_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) mintBlobReadToken(userID string) string {
	tok, _, err := s.tickets.Mint(userID, auth.ScopeBlobRead, auth.BlobReadTicketTTL)
	if err != nil {
		return ""
	}
	return tok
}

func (s *Server) signItemSummary(userID string, item *storage.ItemSummary) {
	tok := s.mintBlobReadToken(userID)
	if tok == "" || item.ThumbURL == nil || *item.ThumbURL == "" {
		return
	}
	signed := *item.ThumbURL + "?ticket=" + url.QueryEscape(tok)
	item.ThumbURL = &signed
}

func (s *Server) signItemSummaries(userID string, items []storage.ItemSummary) {
	if len(items) == 0 {
		return
	}
	tok := s.mintBlobReadToken(userID)
	if tok == "" {
		return
	}
	q := "?ticket=" + url.QueryEscape(tok)
	for i := range items {
		if items[i].ThumbURL != nil && *items[i].ThumbURL != "" {
			signed := *items[i].ThumbURL + q
			items[i].ThumbURL = &signed
		}
	}
}

func (s *Server) signItemDetail(userID string, detail *storage.ItemDetail) {
	tok := s.mintBlobReadToken(userID)
	if tok == "" {
		return
	}
	q := "?ticket=" + url.QueryEscape(tok)
	if detail.ThumbURL != nil && *detail.ThumbURL != "" {
		signed := *detail.ThumbURL + q
		detail.ThumbURL = &signed
	}
	if detail.StorageURL != nil && *detail.StorageURL != "" {
		signed := *detail.StorageURL + q
		detail.StorageURL = &signed
	}
}

func (s *Server) signSearchResponse(userID string, resp *search.Response) {
	if len(resp.Hits) == 0 {
		return
	}
	tok := s.mintBlobReadToken(userID)
	if tok == "" {
		return
	}
	q := "?ticket=" + url.QueryEscape(tok)
	for i := range resp.Hits {
		if resp.Hits[i].Item.ThumbURL != nil && *resp.Hits[i].Item.ThumbURL != "" {
			signed := *resp.Hits[i].Item.ThumbURL + q
			resp.Hits[i].Item.ThumbURL = &signed
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{
		"code":    code,
		"message": message,
	})
}

const authRateLimitPerMinute = 10

func clientIPFromRequest(r *http.Request) string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		first := strings.TrimSpace(strings.Split(xff, ",")[0])
		if first != "" {
			return first
		}
	}
	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		return xri
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

// enforceAuthRateLimit protects login/setup against brute-force attempts (10 req/min per IP)
// using Valkey Lua sliding window with a local in-memory fallback when Valkey is absent.
func (s *Server) enforceAuthRateLimit(w http.ResponseWriter, r *http.Request) bool {
	ip := clientIPFromRequest(r)
	if ip == "" {
		ip = "unknown"
	}
	if s.limiter != nil {
		res, err := s.limiter.Allow(r.Context(), "rl:auth:"+ip, authRateLimitPerMinute, time.Minute)
		if err == nil {
			if !res.Allowed {
				w.Header().Set("Retry-After", strconv.Itoa(max(1, int(res.RetryAfter.Seconds()))))
				writeError(w, http.StatusTooManyRequests, "rate_limited", "too many authentication attempts; please wait before retrying")
				return false
			}
			return true
		}
		s.logger.Warn("auth rate limiter valkey error; using in-memory fallback", "error", err)
	}

	now := time.Now()
	cutoff := now.Add(-time.Minute)
	s.authRLMu.Lock()
	defer s.authRLMu.Unlock()

	if len(s.authRLWindow) > 4096 {
		// Prevent unbounded memory growth under IP-spoof floods.
		s.authRLWindow = make(map[string][]time.Time)
	}
	hist := s.authRLWindow[ip]
	kept := hist[:0]
	for _, ts := range hist {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= authRateLimitPerMinute {
		s.authRLWindow[ip] = kept
		retrySec := max(1, int(time.Until(kept[0].Add(time.Minute)).Seconds()))
		w.Header().Set("Retry-After", strconv.Itoa(retrySec))
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many authentication attempts; please wait before retrying")
		return false
	}
	s.authRLWindow[ip] = append(kept, now)
	return true
}

// handleMetrics exposes internal Prometheus 0.0.4 metrics (never proxied publicly by Caddy).
func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	gauges := metrics.LiveGauges{}
	if s.hub != nil {
		gauges.SSEActiveClients = s.hub.ActiveClients()
	}
	if s.searcher != nil {
		gauges.QueryCacheEntries = s.searcher.QueryCacheLen()
	}
	if s.queue != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 500*time.Millisecond)
		defer cancel()
		gauges.StreamRealtimeLen, gauges.StreamBulkLen, gauges.StreamDLQLen = s.queue.StreamLengths(ctx)
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	metrics.Default.WritePrometheus(w, gauges)
}

type metricsResponseRecorder struct {
	http.ResponseWriter
	status int
}

func (rw *metricsResponseRecorder) WriteHeader(code int) {
	rw.status = code
	rw.ResponseWriter.WriteHeader(code)
}

func (rw *metricsResponseRecorder) Flush() {
	if f, ok := rw.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (rw *metricsResponseRecorder) Unwrap() http.ResponseWriter {
	return rw.ResponseWriter
}

func normalizeMetricRoute(path string) string {
	switch {
	case path == "/metrics" || path == "/direct/v1/health" || path == "/direct/v1/auth/verify" ||
		path == "/direct/v1/events/stream" || path == "/internal/v1/tickets" ||
		strings.HasPrefix(path, "/direct/v1/ingest/") || strings.HasPrefix(path, "/api/v1/auth/") ||
		path == "/api/v1/search" || path == "/api/v1/items" || path == "/api/v1/clusters" ||
		path == "/api/v1/clusters/recluster" || path == "/api/v1/collections" ||
		path == "/api/v1/tokens" || path == "/api/v1/demo/seed":
		return path
	case strings.HasPrefix(path, "/direct/v1/blobs/") && strings.HasSuffix(path, "/thumb"):
		return "/direct/v1/blobs/{id}/thumb"
	case strings.HasPrefix(path, "/direct/v1/blobs/") && strings.HasSuffix(path, "/raw"):
		return "/direct/v1/blobs/{id}/raw"
	case strings.HasPrefix(path, "/api/v1/items/") && strings.HasSuffix(path, "/retry"):
		return "/api/v1/items/{id}/retry"
	case strings.HasPrefix(path, "/api/v1/items/"):
		return "/api/v1/items/{id}"
	case strings.HasPrefix(path, "/api/v1/tokens/"):
		return "/api/v1/tokens/{id}"
	case strings.HasPrefix(path, "/api/v1/public/collections/"):
		return "/api/v1/public/collections/{slug}"
	default:
		return "/other"
	}
}

func (s *Server) metricsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/metrics" {
			next.ServeHTTP(w, r)
			return
		}
		t0 := time.Now()
		rec := &metricsResponseRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		statusClass := fmt.Sprintf("%dxx", rec.status/100)
		metrics.Default.ObserveHTTP(normalizeMetricRoute(r.URL.Path), r.Method, statusClass, time.Since(t0))
	})
}
