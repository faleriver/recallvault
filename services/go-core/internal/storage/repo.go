package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	pgvec "github.com/pgvector/pgvector-go"
)

var (
	// ErrNotFound indicates a requested entity does not exist or is not owned by the caller.
	ErrNotFound = errors.New("not found")
	// ErrDemoSeedProtected forbids deleting seeded demo items when DEMO_MODE=true.
	ErrDemoSeedProtected = errors.New("cannot delete seeded demo items in DEMO_MODE")
)

// User represents a row in users.
type User struct {
	ID           string    `json:"id"`
	Username     string    `json:"username"`
	PasswordHash string    `json:"-"`
	Role         string    `json:"role"`
	IsDemo       bool      `json:"is_demo"`
	DemoLoaded   bool      `json:"demo_loaded"`
	CreatedAt    time.Time `json:"created_at"`
}

// APIToken represents a revocable rv_pat_ personal access token.
type APIToken struct {
	ID          string     `json:"id"`
	UserID      string     `json:"-"`
	Name        string     `json:"name"`
	TokenPrefix string     `json:"token_prefix"`
	Scopes      []string   `json:"scopes"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
	RevokedAt   *time.Time `json:"revoked_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

// ItemSummary is the list/search representation returned for 60fps virtual masonry.
type ItemSummary struct {
	ID             string    `json:"id"`
	UserID         string    `json:"-"`
	Kind           string    `json:"kind"`
	SourceChannel  string    `json:"source_channel"`
	Title          string    `json:"title"`
	OriginalURL    *string   `json:"original_url,omitempty"`
	NormalizedURL  *string   `json:"-"`
	ContentHash    string    `json:"content_hash"`
	StorageKey     *string   `json:"-"`
	SnapshotKey    *string   `json:"-"`
	ThumbKey       *string   `json:"-"`
	ThumbURL       *string   `json:"thumb_url,omitempty"`
	MIMEType       *string   `json:"mime_type,omitempty"`
	Width          *int      `json:"width,omitempty"`
	Height         *int      `json:"height,omitempty"`
	Blurhash       *string   `json:"blurhash,omitempty"`
	SizeBytes      int64     `json:"size_bytes"`
	IngestStatus   string    `json:"ingest_status"`
	LinkStatus     string    `json:"link_status"`
	SummarySnippet string    `json:"summary_snippet"`
	OCRTextPreview string    `json:"ocr_text_preview"`
	CreatedAt      time.Time `json:"created_at"`
}

// ItemDetail extends ItemSummary with full sanitized markdown and OCR text.
type ItemDetail struct {
	ItemSummary
	CleanMarkdown string     `json:"clean_markdown"`
	OCRText       string     `json:"ocr_text"`
	StorageURL    *string    `json:"storage_url,omitempty"`
	LastCheckedAt *time.Time `json:"last_checked_at,omitempty"`
}

// CreateItemParams holds fields required to insert or deduplicate an ingested item.
type CreateItemParams struct {
	UserID         string
	Kind           string
	SourceChannel  string
	Title          string
	OriginalURL    *string
	NormalizedURL  *string
	ContentHash    string
	StorageKey     *string
	SnapshotKey    *string
	ThumbKey       *string
	MIMEType       *string
	Width          *int
	Height         *int
	SizeBytes      int64
	LinkStatus     string
	CleanMarkdown  string
	SummarySnippet string
	FTSTokens      string
}

// AnalysisUpdate persists AI pipeline outputs atomically for one item.
type AnalysisUpdate struct {
	ItemID         string
	UserID         string
	OCRText        string
	CleanMarkdown  string
	SummarySnippet string
	FTSTokens      string
	TextVec        []float32
	ImageVec       []float32
	ModelVersion   string
}

// AutoCluster represents an HDBSCAN thematic cluster.
type AutoCluster struct {
	ID        string    `json:"id"`
	Label     string    `json:"label"`
	ItemCount int       `json:"item_count"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Collection represents a user collection with optional public share slug.
type Collection struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	ShareSlug   *string   `json:"share_slug,omitempty"`
	IsPublic    bool      `json:"is_public"`
	ItemCount   int       `json:"item_count"`
	CreatedAt   time.Time `json:"created_at"`
}

// Repo is the sole PostgreSQL business-table accessor owned by go-core.
type Repo struct {
	pool *pgxpool.Pool
}

// NewRepo creates a Repo backed by pool.
func NewRepo(pool *pgxpool.Pool) *Repo {
	return &Repo{pool: pool}
}

// Pool exposes the underlying pgxpool for search read-only transactions.
func (r *Repo) Pool() *pgxpool.Pool {
	return r.pool
}

// CountNonDemoUsers returns how many real local admin users exist (0 means setup wizard needed).
func (r *Repo) CountNonDemoUsers(ctx context.Context) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx, "SELECT COUNT(*) FROM users WHERE is_demo = FALSE").Scan(&n)
	return n, err
}

// CreateUser inserts a new user account.
func (r *Repo) CreateUser(ctx context.Context, username, passwordHash, role string, isDemo bool) (User, error) {
	var u User
	err := r.pool.QueryRow(ctx, `
		INSERT INTO users (username, password_hash, role, is_demo)
		VALUES ($1, $2, $3, $4)
		RETURNING id, username, password_hash, role, is_demo, demo_loaded, created_at
	`, username, passwordHash, role, isDemo).Scan(
		&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.IsDemo, &u.DemoLoaded, &u.CreatedAt,
	)
	return u, err
}

// GetUserByUsername fetches a user by username.
func (r *Repo) GetUserByUsername(ctx context.Context, username string) (User, error) {
	var u User
	err := r.pool.QueryRow(ctx, `
		SELECT id, username, password_hash, role, is_demo, demo_loaded, created_at
		FROM users WHERE username = $1
	`, username).Scan(
		&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.IsDemo, &u.DemoLoaded, &u.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

// GetUserByID fetches a user by UUID.
func (r *Repo) GetUserByID(ctx context.Context, id string) (User, error) {
	var u User
	err := r.pool.QueryRow(ctx, `
		SELECT id, username, password_hash, role, is_demo, demo_loaded, created_at
		FROM users WHERE id = $1
	`, id).Scan(
		&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.IsDemo, &u.DemoLoaded, &u.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

// EnsureDemoUser idempotently creates and returns the public DEMO_MODE sandbox user.
func (r *Repo) EnsureDemoUser(ctx context.Context) (User, error) {
	u, err := r.GetUserByUsername(ctx, "demo")
	if err == nil {
		return u, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return User{}, err
	}
	return r.CreateUser(ctx, "demo", "!demo-no-password-login!", "demo", true)
}

// CreateAPIToken inserts a SHA-256 hashed PAT.
func (r *Repo) CreateAPIToken(ctx context.Context, userID, name, prefix, hashHex string, scopes []string) (APIToken, error) {
	var tok APIToken
	err := r.pool.QueryRow(ctx, `
		INSERT INTO api_tokens (user_id, name, token_prefix, token_hash, scopes)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, user_id, name, token_prefix, scopes, last_used_at, revoked_at, created_at
	`, userID, name, prefix, hashHex, scopes).Scan(
		&tok.ID, &tok.UserID, &tok.Name, &tok.TokenPrefix, &tok.Scopes,
		&tok.LastUsedAt, &tok.RevokedAt, &tok.CreatedAt,
	)
	return tok, err
}

// LookupActivePAT finds an unrevoked PAT by SHA-256 hash and touches last_used_at.
func (r *Repo) LookupActivePAT(ctx context.Context, hashHex string) (APIToken, error) {
	var tok APIToken
	err := r.pool.QueryRow(ctx, `
		UPDATE api_tokens
		SET last_used_at = NOW()
		WHERE token_hash = $1 AND revoked_at IS NULL
		RETURNING id, user_id, name, token_prefix, scopes, last_used_at, revoked_at, created_at
	`, hashHex).Scan(
		&tok.ID, &tok.UserID, &tok.Name, &tok.TokenPrefix, &tok.Scopes,
		&tok.LastUsedAt, &tok.RevokedAt, &tok.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return APIToken{}, ErrNotFound
	}
	return tok, err
}

// ListAPITokens returns all PATs for a user.
func (r *Repo) ListAPITokens(ctx context.Context, userID string) ([]APIToken, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, user_id, name, token_prefix, scopes, last_used_at, revoked_at, created_at
		FROM api_tokens WHERE user_id = $1 ORDER BY created_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []APIToken
	for rows.Next() {
		var tok APIToken
		if err := rows.Scan(
			&tok.ID, &tok.UserID, &tok.Name, &tok.TokenPrefix, &tok.Scopes,
			&tok.LastUsedAt, &tok.RevokedAt, &tok.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, tok)
	}
	return out, rows.Err()
}

// RevokeAPIToken marks a user's PAT as revoked.
func (r *Repo) RevokeAPIToken(ctx context.Context, userID, tokenID string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE api_tokens SET revoked_at = NOW()
		WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL
	`, tokenID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// CheckExistingHashes returns map[content_hash]item_id for instant SHA-256 deduplication.
func (r *Repo) CheckExistingHashes(ctx context.Context, userID string, hashes []string) (map[string]string, error) {
	out := make(map[string]string, len(hashes))
	if len(hashes) == 0 {
		return out, nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT content_hash, id::text FROM items
		WHERE user_id = $1 AND content_hash = ANY($2)
	`, userID, hashes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var h, id string
		if err := rows.Scan(&h, &id); err != nil {
			return nil, err
		}
		out[h] = id
	}
	return out, rows.Err()
}

// CreateOrGetItem inserts a new item + initial item_contents + ingest_job atomically,
// or returns the existing item with deduplicated=true when (user_id, content_hash) already exists.
func (r *Repo) CreateOrGetItem(ctx context.Context, p CreateItemParams, priority int16) (ItemSummary, bool, error) {
	if p.LinkStatus == "" {
		p.LinkStatus = "n/a"
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return ItemSummary{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Fast dedup check inside transaction
	var existingID string
	err = tx.QueryRow(ctx, `
		SELECT id::text FROM items WHERE user_id = $1 AND content_hash = $2
	`, p.UserID, p.ContentHash).Scan(&existingID)
	if err == nil {
		if err := tx.Commit(ctx); err != nil {
			return ItemSummary{}, false, err
		}
		item, getErr := r.GetItemSummary(ctx, p.UserID, existingID)
		return item, true, getErr
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return ItemSummary{}, false, err
	}

	itemID := uuid.NewString()
	var item ItemSummary
	err = tx.QueryRow(ctx, `
		INSERT INTO items (
			id, user_id, kind, source_channel, title, original_url, normalized_url,
			content_hash, storage_key, snapshot_key, thumb_key, mime_type,
			width, height, size_bytes, ingest_status, link_status
		)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,'pending',$16)
		ON CONFLICT (user_id, content_hash) DO NOTHING
		RETURNING id::text, user_id::text, kind, source_channel, title, original_url,
		          normalized_url, content_hash, storage_key, snapshot_key, thumb_key,
		          mime_type, width, height, blurhash, size_bytes, ingest_status, link_status, created_at
	`,
		itemID, p.UserID, p.Kind, p.SourceChannel, p.Title, p.OriginalURL, p.NormalizedURL,
		p.ContentHash, p.StorageKey, p.SnapshotKey, p.ThumbKey, p.MIMEType,
		p.Width, p.Height, p.SizeBytes, p.LinkStatus,
	).Scan(
		&item.ID, &item.UserID, &item.Kind, &item.SourceChannel, &item.Title, &item.OriginalURL,
		&item.NormalizedURL, &item.ContentHash, &item.StorageKey, &item.SnapshotKey, &item.ThumbKey,
		&item.MIMEType, &item.Width, &item.Height, &item.Blurhash, &item.SizeBytes,
		&item.IngestStatus, &item.LinkStatus, &item.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		// Concurrent insert won the (user_id, content_hash) unique index; roll back and return existing item.
		_ = tx.Rollback(ctx)
		if lookupErr := r.pool.QueryRow(ctx, `
			SELECT id::text FROM items WHERE user_id = $1 AND content_hash = $2
		`, p.UserID, p.ContentHash).Scan(&existingID); lookupErr != nil {
			return ItemSummary{}, false, fmt.Errorf("lookup conflicted item: %w", lookupErr)
		}
		existing, getErr := r.GetItemSummary(ctx, p.UserID, existingID)
		return existing, true, getErr
	}
	if err != nil {
		return ItemSummary{}, false, fmt.Errorf("insert item: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO item_contents (item_id, clean_markdown, ocr_text, summary_snippet, fts_tokens)
		VALUES ($1, $2, '', $3, $4)
	`, item.ID, p.CleanMarkdown, p.SummarySnippet, p.FTSTokens); err != nil {
		return ItemSummary{}, false, fmt.Errorf("insert item_contents: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO ingest_jobs (item_id, priority, status)
		VALUES ($1, $2, 'queued')
	`, item.ID, priority); err != nil {
		return ItemSummary{}, false, fmt.Errorf("insert ingest_jobs: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return ItemSummary{}, false, err
	}

	item.SummarySnippet = p.SummarySnippet
	attachDerivedURLs(&item)
	return item, false, nil
}

// GetItemSummary fetches a single item summary owned by userID.
func (r *Repo) GetItemSummary(ctx context.Context, userID, itemID string) (ItemSummary, error) {
	var item ItemSummary
	err := r.pool.QueryRow(ctx, `
		SELECT i.id::text, i.user_id::text, i.kind, i.source_channel, i.title, i.original_url,
		       i.normalized_url, i.content_hash, i.storage_key, i.snapshot_key, i.thumb_key,
		       i.mime_type, i.width, i.height, i.blurhash, i.size_bytes, i.ingest_status,
		       i.link_status, COALESCE(c.summary_snippet, ''), LEFT(COALESCE(c.ocr_text, ''), 240),
		       i.created_at
		FROM items i
		LEFT JOIN item_contents c ON c.item_id = i.id
		WHERE i.id = $1 AND i.user_id = $2
	`, itemID, userID).Scan(
		&item.ID, &item.UserID, &item.Kind, &item.SourceChannel, &item.Title, &item.OriginalURL,
		&item.NormalizedURL, &item.ContentHash, &item.StorageKey, &item.SnapshotKey, &item.ThumbKey,
		&item.MIMEType, &item.Width, &item.Height, &item.Blurhash, &item.SizeBytes,
		&item.IngestStatus, &item.LinkStatus, &item.SummarySnippet, &item.OCRTextPreview,
		&item.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return ItemSummary{}, ErrNotFound
	}
	if err != nil {
		return ItemSummary{}, err
	}
	attachDerivedURLs(&item)
	return item, nil
}

// GetItemDetail fetches full item details including clean_markdown and ocr_text.
func (r *Repo) GetItemDetail(ctx context.Context, userID, itemID string) (ItemDetail, error) {
	var d ItemDetail
	err := r.pool.QueryRow(ctx, `
		SELECT i.id::text, i.user_id::text, i.kind, i.source_channel, i.title, i.original_url,
		       i.normalized_url, i.content_hash, i.storage_key, i.snapshot_key, i.thumb_key,
		       i.mime_type, i.width, i.height, i.blurhash, i.size_bytes, i.ingest_status,
		       i.link_status, COALESCE(c.summary_snippet, ''), LEFT(COALESCE(c.ocr_text, ''), 240),
		       i.created_at, COALESCE(c.clean_markdown, ''), COALESCE(c.ocr_text, ''), i.last_checked_at
		FROM items i
		LEFT JOIN item_contents c ON c.item_id = i.id
		WHERE i.id = $1 AND i.user_id = $2
	`, itemID, userID).Scan(
		&d.ID, &d.UserID, &d.Kind, &d.SourceChannel, &d.Title, &d.OriginalURL,
		&d.NormalizedURL, &d.ContentHash, &d.StorageKey, &d.SnapshotKey, &d.ThumbKey,
		&d.MIMEType, &d.Width, &d.Height, &d.Blurhash, &d.SizeBytes,
		&d.IngestStatus, &d.LinkStatus, &d.SummarySnippet, &d.OCRTextPreview,
		&d.CreatedAt, &d.CleanMarkdown, &d.OCRText, &d.LastCheckedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return ItemDetail{}, ErrNotFound
	}
	if err != nil {
		return ItemDetail{}, err
	}
	attachDerivedURLs(&d.ItemSummary)
	if d.StorageKey != nil && *d.StorageKey != "" {
		rawURL := fmt.Sprintf("/direct/v1/blobs/%s/raw", d.ID)
		d.StorageURL = &rawURL
	}
	return d, nil
}

// GetItemForWorker loads an item and its existing text content for background AI processing.
func (r *Repo) GetItemForWorker(ctx context.Context, itemID string) (ItemDetail, error) {
	var d ItemDetail
	err := r.pool.QueryRow(ctx, `
		SELECT i.id::text, i.user_id::text, i.kind, i.source_channel, i.title, i.original_url,
		       i.normalized_url, i.content_hash, i.storage_key, i.snapshot_key, i.thumb_key,
		       i.mime_type, i.width, i.height, i.blurhash, i.size_bytes, i.ingest_status,
		       i.link_status, COALESCE(c.summary_snippet, ''), LEFT(COALESCE(c.ocr_text, ''), 240),
		       i.created_at, COALESCE(c.clean_markdown, ''), COALESCE(c.ocr_text, ''), i.last_checked_at
		FROM items i
		LEFT JOIN item_contents c ON c.item_id = i.id
		WHERE i.id = $1
	`, itemID).Scan(
		&d.ID, &d.UserID, &d.Kind, &d.SourceChannel, &d.Title, &d.OriginalURL,
		&d.NormalizedURL, &d.ContentHash, &d.StorageKey, &d.SnapshotKey, &d.ThumbKey,
		&d.MIMEType, &d.Width, &d.Height, &d.Blurhash, &d.SizeBytes,
		&d.IngestStatus, &d.LinkStatus, &d.SummarySnippet, &d.OCRTextPreview,
		&d.CreatedAt, &d.CleanMarkdown, &d.OCRText, &d.LastCheckedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return ItemDetail{}, ErrNotFound
	}
	return d, err
}

// MarkItemProcessing marks item as processing and increments ingest_jobs attempts.
func (r *Repo) MarkItemProcessing(ctx context.Context, itemID string) (int, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		UPDATE items SET ingest_status = 'processing', updated_at = NOW() WHERE id = $1
	`, itemID); err != nil {
		return 0, err
	}

	var attempts int
	err = tx.QueryRow(ctx, `
		UPDATE ingest_jobs
		SET status = 'running', attempts = attempts + 1, updated_at = NOW()
		WHERE item_id = $1
		RETURNING attempts
	`, itemID).Scan(&attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		attempts = 1
	} else if err != nil {
		return 0, err
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return attempts, nil
}

// SaveAnalysisResult atomically stores OCR text, FTS tokens, 384d+768d vectors, and marks ready.
func (r *Repo) SaveAnalysisResult(ctx context.Context, u AnalysisUpdate) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		INSERT INTO item_contents (item_id, clean_markdown, ocr_text, summary_snippet, fts_tokens)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (item_id) DO UPDATE SET
			clean_markdown  = CASE WHEN EXCLUDED.clean_markdown <> '' THEN EXCLUDED.clean_markdown ELSE item_contents.clean_markdown END,
			ocr_text        = EXCLUDED.ocr_text,
			summary_snippet = EXCLUDED.summary_snippet,
			fts_tokens      = EXCLUDED.fts_tokens
	`, u.ItemID, u.CleanMarkdown, u.OCRText, u.SummarySnippet, u.FTSTokens); err != nil {
		return fmt.Errorf("upsert item_contents: %w", err)
	}

	var textVecArg any
	if len(u.TextVec) > 0 {
		v := pgvec.NewVector(u.TextVec)
		textVecArg = v
	}
	var imgVecArg any
	if len(u.ImageVec) > 0 {
		v := pgvec.NewVector(u.ImageVec)
		imgVecArg = v
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO item_embeddings (item_id, user_id, text_vec, image_vec, model_version, updated_at)
		VALUES ($1, $2, $3, $4, $5, NOW())
		ON CONFLICT (item_id) DO UPDATE SET
			user_id       = EXCLUDED.user_id,
			text_vec      = COALESCE(EXCLUDED.text_vec, item_embeddings.text_vec),
			image_vec     = COALESCE(EXCLUDED.image_vec, item_embeddings.image_vec),
			model_version = EXCLUDED.model_version,
			updated_at    = NOW()
	`, u.ItemID, u.UserID, textVecArg, imgVecArg, u.ModelVersion); err != nil {
		return fmt.Errorf("upsert item_embeddings: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE items SET ingest_status = 'ready', updated_at = NOW() WHERE id = $1
	`, u.ItemID); err != nil {
		return fmt.Errorf("mark item ready: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE ingest_jobs SET status = 'done', last_error = NULL, updated_at = NOW() WHERE item_id = $1
	`, u.ItemID); err != nil {
		return fmt.Errorf("mark ingest_jobs done: %w", err)
	}

	return tx.Commit(ctx)
}

// MarkItemFailed records an analysis error and optionally marks the job as DLQ.
func (r *Repo) MarkItemFailed(ctx context.Context, itemID, errMsg string, moveToDLQ bool) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	itemStatus := "pending"
	jobStatus := "queued"
	if moveToDLQ {
		itemStatus = "failed"
		jobStatus = "dlq"
	}
	if _, err := tx.Exec(ctx, `
		UPDATE items SET ingest_status = $2, updated_at = NOW() WHERE id = $1
	`, itemID, itemStatus); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE ingest_jobs SET status = $2, last_error = $3, updated_at = NOW() WHERE item_id = $1
	`, itemID, jobStatus, errMsg); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ListItems returns cursor-paginated items ordered newest first.
func (r *Repo) ListItems(ctx context.Context, userID, kind, linkStatus, clusterID string, limit int, cursorTime *time.Time) ([]ItemSummary, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := r.pool.Query(ctx, `
		SELECT i.id::text, i.user_id::text, i.kind, i.source_channel, i.title, i.original_url,
		       i.normalized_url, i.content_hash, i.storage_key, i.snapshot_key, i.thumb_key,
		       i.mime_type, i.width, i.height, i.blurhash, i.size_bytes, i.ingest_status,
		       i.link_status, COALESCE(c.summary_snippet, ''), LEFT(COALESCE(c.ocr_text, ''), 240),
		       i.created_at
		FROM items i
		LEFT JOIN item_contents c ON c.item_id = i.id
		WHERE i.user_id = $1
		  AND ($2 = '' OR i.kind = $2)
		  AND ($3 = '' OR i.link_status = $3)
		  AND ($4 = '' OR EXISTS (
		        SELECT 1 FROM item_clusters ic
		        WHERE ic.item_id = i.id AND ic.cluster_id::text = $4
		  ))
		  AND ($5::timestamptz IS NULL OR i.created_at < $5)
		ORDER BY i.created_at DESC, i.id DESC
		LIMIT $6
	`, userID, kind, linkStatus, clusterID, cursorTime, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []ItemSummary
	for rows.Next() {
		var item ItemSummary
		if err := rows.Scan(
			&item.ID, &item.UserID, &item.Kind, &item.SourceChannel, &item.Title, &item.OriginalURL,
			&item.NormalizedURL, &item.ContentHash, &item.StorageKey, &item.SnapshotKey, &item.ThumbKey,
			&item.MIMEType, &item.Width, &item.Height, &item.Blurhash, &item.SizeBytes,
			&item.IngestStatus, &item.LinkStatus, &item.SummarySnippet, &item.OCRTextPreview,
			&item.CreatedAt,
		); err != nil {
			return nil, err
		}
		attachDerivedURLs(&item)
		items = append(items, item)
	}
	return items, rows.Err()
}

// GetItemsByIDs hydrates a batch of item IDs owned by userID in a single SQL query.
func (r *Repo) GetItemsByIDs(ctx context.Context, userID string, ids []string) (map[string]ItemSummary, error) {
	out := make(map[string]ItemSummary, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT i.id::text, i.user_id::text, i.kind, i.source_channel, i.title, i.original_url,
		       i.normalized_url, i.content_hash, i.storage_key, i.snapshot_key, i.thumb_key,
		       i.mime_type, i.width, i.height, i.blurhash, i.size_bytes, i.ingest_status,
		       i.link_status, COALESCE(c.summary_snippet, ''), LEFT(COALESCE(c.ocr_text, ''), 240),
		       i.created_at
		FROM items i
		LEFT JOIN item_contents c ON c.item_id = i.id
		WHERE i.user_id = $1 AND i.id::text = ANY($2)
	`, userID, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item ItemSummary
		if err := rows.Scan(
			&item.ID, &item.UserID, &item.Kind, &item.SourceChannel, &item.Title, &item.OriginalURL,
			&item.NormalizedURL, &item.ContentHash, &item.StorageKey, &item.SnapshotKey, &item.ThumbKey,
			&item.MIMEType, &item.Width, &item.Height, &item.Blurhash, &item.SizeBytes,
			&item.IngestStatus, &item.LinkStatus, &item.SummarySnippet, &item.OCRTextPreview,
			&item.CreatedAt,
		); err != nil {
			return nil, err
		}
		attachDerivedURLs(&item)
		out[item.ID] = item
	}
	return out, rows.Err()
}

// DeleteItem deletes an item owned by userID, refusing to delete demo seed rows when demoMode is enabled.
func (r *Repo) DeleteItem(ctx context.Context, userID, itemID string, demoMode bool) (storageKeys []string, err error) {
	var sourceChannel string
	var storageKey, snapshotKey, thumbKey *string
	err = r.pool.QueryRow(ctx, `
		SELECT source_channel, storage_key, snapshot_key, thumb_key
		FROM items WHERE id = $1 AND user_id = $2
	`, itemID, userID).Scan(&sourceChannel, &storageKey, &snapshotKey, &thumbKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if demoMode && sourceChannel == "demo" {
		return nil, ErrDemoSeedProtected
	}

	if _, err := r.pool.Exec(ctx, "DELETE FROM items WHERE id = $1 AND user_id = $2", itemID, userID); err != nil {
		return nil, err
	}
	for _, k := range []*string{storageKey, snapshotKey, thumbKey} {
		if k != nil && *k != "" {
			storageKeys = append(storageKeys, *k)
		}
	}
	return storageKeys, nil
}

// ListClusters returns all auto_clusters for a user.
func (r *Repo) ListClusters(ctx context.Context, userID string) ([]AutoCluster, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id::text, label, item_count, updated_at
		FROM auto_clusters WHERE user_id = $1 ORDER BY item_count DESC, updated_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AutoCluster
	for rows.Next() {
		var c AutoCluster
		if err := rows.Scan(&c.ID, &c.Label, &c.ItemCount, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListCollections returns user collections with item counts.
func (r *Repo) ListCollections(ctx context.Context, userID string) ([]Collection, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT c.id::text, c.title, c.description, c.share_slug, c.is_public,
		       COUNT(ci.item_id)::int, c.created_at
		FROM collections c
		LEFT JOIN collection_items ci ON ci.collection_id = c.id
		WHERE c.user_id = $1
		GROUP BY c.id
		ORDER BY c.updated_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Collection
	for rows.Next() {
		var c Collection
		if err := rows.Scan(&c.ID, &c.Title, &c.Description, &c.ShareSlug, &c.IsPublic, &c.ItemCount, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// PublicCollectionDetail is returned for /share/[slug] and next/og share cards.
type PublicCollectionDetail struct {
	Collection
	Items []ItemSummary `json:"items"`
}

// VectorPointRow represents a user item's 384-dim text vector for HDBSCAN reclustering.
type VectorPointRow struct {
	ItemID    string
	TitleHint string
	TextVec   []float32
}

// ClusterWrite represents one HDBSCAN cluster persisted transactionally.
type ClusterWrite struct {
	Label       string
	CentroidVec []float32
	ItemIDs     []string
}

// MarkDemoLoaded flags that a user has loaded the 80 bilingual demo items.
func (r *Repo) MarkDemoLoaded(ctx context.Context, userID string) error {
	_, err := r.pool.Exec(ctx, "UPDATE users SET demo_loaded = TRUE, updated_at = NOW() WHERE id = $1", userID)
	return err
}

// AnyDemoLoaded returns whether any user has loaded demo data.
func (r *Repo) AnyDemoLoaded(ctx context.Context) (bool, error) {
	var loaded bool
	err := r.pool.QueryRow(ctx, "SELECT COALESCE(BOOL_OR(demo_loaded), FALSE) FROM users").Scan(&loaded)
	return loaded, err
}

// EnsurePublicCollection creates or updates a public collection with shareSlug and attaches itemIDs.
func (r *Repo) EnsurePublicCollection(
	ctx context.Context,
	userID, shareSlug, title, description string,
	itemIDs []string,
) (Collection, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Collection{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var c Collection
	err = tx.QueryRow(ctx, `
		INSERT INTO collections (user_id, title, description, share_slug, is_public)
		VALUES ($1, $2, $3, $4, TRUE)
		ON CONFLICT (share_slug) DO UPDATE SET
			title = EXCLUDED.title,
			description = EXCLUDED.description,
			is_public = TRUE,
			updated_at = NOW()
		RETURNING id::text, title, description, share_slug, is_public, created_at
	`, userID, title, description, shareSlug).Scan(
		&c.ID, &c.Title, &c.Description, &c.ShareSlug, &c.IsPublic, &c.CreatedAt,
	)
	if err != nil {
		return Collection{}, err
	}

	for idx, itemID := range itemIDs {
		if _, err := tx.Exec(ctx, `
			INSERT INTO collection_items (collection_id, item_id, position)
			VALUES ($1, $2, $3)
			ON CONFLICT (collection_id, item_id) DO NOTHING
		`, c.ID, itemID, idx); err != nil {
			return Collection{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Collection{}, err
	}
	c.ItemCount = len(itemIDs)
	return c, nil
}

// CreateCollection creates a user collection (optionally public with a share slug).
func (r *Repo) CreateCollection(
	ctx context.Context,
	userID, title, description string,
	isPublic bool,
	shareSlug *string,
	itemIDs []string,
) (Collection, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Collection{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var c Collection
	err = tx.QueryRow(ctx, `
		INSERT INTO collections (user_id, title, description, share_slug, is_public)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id::text, title, description, share_slug, is_public, created_at
	`, userID, title, description, shareSlug, isPublic).Scan(
		&c.ID, &c.Title, &c.Description, &c.ShareSlug, &c.IsPublic, &c.CreatedAt,
	)
	if err != nil {
		return Collection{}, err
	}
	for idx, itemID := range itemIDs {
		if _, err := tx.Exec(ctx, `
			INSERT INTO collection_items (collection_id, item_id, position)
			VALUES ($1, $2, $3)
			ON CONFLICT (collection_id, item_id) DO NOTHING
		`, c.ID, itemID, idx); err != nil {
			return Collection{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Collection{}, err
	}
	c.ItemCount = len(itemIDs)
	return c, nil
}

// GetPublicCollectionBySlug loads a publicly shared collection and its items without login.
func (r *Repo) GetPublicCollectionBySlug(ctx context.Context, slug string) (PublicCollectionDetail, string, error) {
	var out PublicCollectionDetail
	var ownerID string
	err := r.pool.QueryRow(ctx, `
		SELECT id::text, user_id::text, title, description, share_slug, is_public, created_at
		FROM collections
		WHERE share_slug = $1 AND is_public = TRUE
	`, slug).Scan(
		&out.ID, &ownerID, &out.Title, &out.Description, &out.ShareSlug, &out.IsPublic, &out.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return PublicCollectionDetail{}, "", ErrNotFound
	}
	if err != nil {
		return PublicCollectionDetail{}, "", err
	}

	rows, err := r.pool.Query(ctx, `
		SELECT i.id::text, i.user_id::text, i.kind, i.source_channel, i.title, i.original_url,
		       i.normalized_url, i.content_hash, i.storage_key, i.snapshot_key, i.thumb_key,
		       i.mime_type, i.width, i.height, i.blurhash, i.size_bytes, i.ingest_status,
		       i.link_status, COALESCE(c.summary_snippet, ''), LEFT(COALESCE(c.ocr_text, ''), 240),
		       i.created_at
		FROM collection_items ci
		JOIN items i ON i.id = ci.item_id
		LEFT JOIN item_contents c ON c.item_id = i.id
		WHERE ci.collection_id = $1
		ORDER BY ci.position ASC, ci.added_at DESC
		LIMIT 40
	`, out.ID)
	if err != nil {
		return PublicCollectionDetail{}, "", err
	}
	defer rows.Close()

	for rows.Next() {
		var item ItemSummary
		if err := rows.Scan(
			&item.ID, &item.UserID, &item.Kind, &item.SourceChannel, &item.Title, &item.OriginalURL,
			&item.NormalizedURL, &item.ContentHash, &item.StorageKey, &item.SnapshotKey, &item.ThumbKey,
			&item.MIMEType, &item.Width, &item.Height, &item.Blurhash, &item.SizeBytes,
			&item.IngestStatus, &item.LinkStatus, &item.SummarySnippet, &item.OCRTextPreview,
			&item.CreatedAt,
		); err != nil {
			return PublicCollectionDetail{}, "", err
		}
		attachDerivedURLs(&item)
		out.Items = append(out.Items, item)
	}
	if err := rows.Err(); err != nil {
		return PublicCollectionDetail{}, "", err
	}
	if out.Items == nil {
		out.Items = []ItemSummary{}
	}
	out.ItemCount = len(out.Items)
	return out, ownerID, nil
}

// ListItemVectorsForClustering fetches up to 2000 384-dim text vectors for HDBSCAN reclustering.
func (r *Repo) ListItemVectorsForClustering(ctx context.Context, userID string) ([]VectorPointRow, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT e.item_id::text, i.title, e.text_vec
		FROM item_embeddings e
		JOIN items i ON i.id = e.item_id
		WHERE e.user_id = $1 AND e.text_vec IS NOT NULL
		ORDER BY i.created_at DESC
		LIMIT 2000
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []VectorPointRow
	for rows.Next() {
		var row VectorPointRow
		var vec pgvec.Vector
		if err := rows.Scan(&row.ItemID, &row.TitleHint, &vec); err != nil {
			return nil, err
		}
		row.TextVec = vec.Slice()
		out = append(out, row)
	}
	return out, rows.Err()
}

// ReplaceUserClusters atomically replaces auto_clusters and item_clusters for userID.
func (r *Repo) ReplaceUserClusters(ctx context.Context, userID string, clusters []ClusterWrite) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, "DELETE FROM auto_clusters WHERE user_id = $1", userID); err != nil {
		return err
	}
	for _, c := range clusters {
		var centroidArg any
		if len(c.CentroidVec) > 0 {
			centroidArg = pgvec.NewVector(c.CentroidVec)
		}
		var clusterID string
		if err := tx.QueryRow(ctx, `
			INSERT INTO auto_clusters (user_id, label, centroid_vec, item_count, updated_at)
			VALUES ($1, $2, $3, $4, NOW())
			RETURNING id::text
		`, userID, c.Label, centroidArg, len(c.ItemIDs)).Scan(&clusterID); err != nil {
			return err
		}
		for _, itemID := range c.ItemIDs {
			if _, err := tx.Exec(ctx, `
				INSERT INTO item_clusters (item_id, cluster_id, confidence)
				VALUES ($1, $2, 1.0)
				ON CONFLICT DO NOTHING
			`, itemID, clusterID); err != nil {
				return err
			}
		}
	}
	return tx.Commit(ctx)
}

// LinkCheckCandidate holds the minimal item metadata needed for periodic dead-link probing.
type LinkCheckCandidate struct {
	ID                string
	UserID            string
	OriginalURL       string
	LinkStatus        string
	IngestStatus      string
	LinkCheckFailures int
}

// ListDueLinkChecks returns items with an original_url that have never been checked or
// whose last_checked_at is older than cooldown, ordered oldest-checked first.
func (r *Repo) ListDueLinkChecks(ctx context.Context, cooldown time.Duration, limit int) ([]LinkCheckCandidate, error) {
	if limit <= 0 || limit > 200 {
		limit = 25
	}
	cutoff := time.Now().UTC().Add(-cooldown)
	rows, err := r.pool.Query(ctx, `
		SELECT id::text, user_id::text, original_url, link_status, ingest_status, link_check_failures
		FROM items
		WHERE original_url IS NOT NULL
		  AND original_url <> ''
		  AND ingest_status = 'ready'
		  AND (last_checked_at IS NULL OR last_checked_at < $1)
		ORDER BY last_checked_at ASC NULLS FIRST, created_at ASC
		LIMIT $2
	`, cutoff, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []LinkCheckCandidate
	for rows.Next() {
		var c LinkCheckCandidate
		if err := rows.Scan(&c.ID, &c.UserID, &c.OriginalURL, &c.LinkStatus, &c.IngestStatus, &c.LinkCheckFailures); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UpdateLinkCheckResult updates link_status, consecutive failure count, and last_checked_at.
func (r *Repo) UpdateLinkCheckResult(ctx context.Context, itemID, newStatus string, failures int) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE items
		SET link_status = $2,
		    link_check_failures = $3,
		    last_checked_at = NOW(),
		    updated_at = NOW()
		WHERE id = $1
	`, itemID, newStatus, failures)
	return err
}

// ListUsersNeedingRecluster returns users who have at least minItems text embeddings
// and either have no auto_clusters yet or have newer embeddings since their last cluster update.
func (r *Repo) ListUsersNeedingRecluster(ctx context.Context, minItems int, staleAfter time.Duration) ([]string, error) {
	if minItems < 3 {
		minItems = 3
	}
	staleCutoff := time.Now().UTC().Add(-staleAfter)
	rows, err := r.pool.Query(ctx, `
		SELECT e.user_id::text
		FROM item_embeddings e
		LEFT JOIN (
			SELECT user_id, MAX(updated_at) AS last_clustered_at
			FROM auto_clusters
			GROUP BY user_id
		) c ON c.user_id = e.user_id
		WHERE e.text_vec IS NOT NULL
		GROUP BY e.user_id, c.last_clustered_at
		HAVING COUNT(*) >= $1
		   AND (
		       c.last_clustered_at IS NULL
		       OR MAX(e.updated_at) > c.last_clustered_at
		       OR c.last_clustered_at < $2
		   )
	`, minItems, staleCutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var userIDs []string
	for rows.Next() {
		var uid string
		if err := rows.Scan(&uid); err != nil {
			return nil, err
		}
		userIDs = append(userIDs, uid)
	}
	return userIDs, rows.Err()
}

func attachDerivedURLs(item *ItemSummary) {
	if item.ThumbKey != nil && *item.ThumbKey != "" {
		u := fmt.Sprintf("/direct/v1/blobs/%s/thumb", item.ID)
		item.ThumbURL = &u
	}
}
