-- RecallVault Initial Schema (PostgreSQL 16 + pgvector)
-- Text embedding: 384-dim multilingual-e5-small
-- Cross-modal visual embedding: 768-dim SigLIP 2 (onnx-community/siglip2-base-patch16-224-ONNX)

CREATE EXTENSION IF NOT EXISTS vector;
CREATE EXTENSION IF NOT EXISTS pgcrypto;

-- 1. Users (single local admin via setup wizard + optional DEMO_MODE user, multi-tenant compatible)
CREATE TABLE IF NOT EXISTS users (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    username        VARCHAR(64) NOT NULL UNIQUE,
    password_hash   TEXT NOT NULL,                 -- Argon2id PHC string
    role            VARCHAR(16) NOT NULL DEFAULT 'admin' CHECK (role IN ('admin', 'demo')),
    is_demo         BOOLEAN NOT NULL DEFAULT FALSE,
    demo_loaded     BOOLEAN NOT NULL DEFAULT FALSE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 2. Personal Access Tokens (PAT with rv_pat_ prefix; only SHA-256 hash stored)
CREATE TABLE IF NOT EXISTS api_tokens (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name            VARCHAR(64) NOT NULL,
    token_prefix    VARCHAR(16) NOT NULL,          -- Display hint e.g. 'rv_pat_8f3a'
    token_hash      CHAR(64) NOT NULL UNIQUE,      -- SHA-256 hex of full token
    scopes          TEXT[] NOT NULL DEFAULT ARRAY['read', 'ingest:write'],
    last_used_at    TIMESTAMPTZ,
    revoked_at      TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_api_tokens_user ON api_tokens (user_id) WHERE revoked_at IS NULL;

-- 3. Unified fragment asset table (screenshots, webpage snapshots, bookmarks, PDFs, notes)
CREATE TABLE IF NOT EXISTS items (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind            VARCHAR(24) NOT NULL CHECK (kind IN ('screenshot', 'webpage', 'bookmark', 'pdf', 'note')),
    source_channel  VARCHAR(24) NOT NULL,          -- 'extension', 'agent', 'web_drop', 'bookmark_import', 'bot', 'demo'
    title           TEXT NOT NULL DEFAULT '',
    original_url    TEXT,
    normalized_url  TEXT,                          -- Tracking-stripped canonical URL for dedup & link checks
    content_hash    CHAR(64) NOT NULL,             -- SHA-256 hash for instant dedup & idempotency
    storage_key     TEXT,                          -- Raw image/PDF relative key in persistent blob store
    snapshot_key    TEXT,                          -- Archived sanitized DOM HTML snapshot key for webpages
    thumb_key       TEXT,                          -- Pure-Go JPEG 480px thumbnail key
    mime_type       VARCHAR(64),
    width           INT,                           -- Stored upfront for zero-CLS 60fps virtual masonry
    height          INT,
    blurhash        VARCHAR(64),
    size_bytes      BIGINT NOT NULL DEFAULT 0,
    ingest_status   VARCHAR(24) NOT NULL DEFAULT 'pending' CHECK (ingest_status IN ('pending', 'processing', 'ready', 'failed')),
    link_status     VARCHAR(16) NOT NULL DEFAULT 'n/a' CHECK (link_status IN ('alive', 'dead_404', 'unreachable', 'n/a')),
    last_checked_at TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (user_id, content_hash)
);

CREATE INDEX IF NOT EXISTS idx_items_user_created ON items (user_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_items_norm_url ON items (user_id, normalized_url) WHERE normalized_url IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_items_status ON items (ingest_status) WHERE ingest_status <> 'ready';
CREATE INDEX IF NOT EXISTS idx_items_link_check ON items (link_status, last_checked_at NULLS FIRST) WHERE original_url IS NOT NULL;

-- 4. Hot/cold split text content & CJK+EN pre-tokenized FTS table
CREATE TABLE IF NOT EXISTS item_contents (
    item_id         UUID PRIMARY KEY REFERENCES items(id) ON DELETE CASCADE,
    clean_markdown  TEXT NOT NULL DEFAULT '',
    ocr_text        TEXT NOT NULL DEFAULT '',
    summary_snippet TEXT NOT NULL DEFAULT '',
    -- Go populates fts_tokens via bilingual tokenizer (CJK bigrams + EN/code identifier splitting)
    -- covering title + ocr_text + clean_markdown so stock PostgreSQL 'simple' config indexes ZH+EN accurately.
    fts_tokens      TEXT NOT NULL DEFAULT '',
    fts_document    TSVECTOR GENERATED ALWAYS AS (
        to_tsvector('simple', coalesce(fts_tokens, ''))
    ) STORED
);

CREATE INDEX IF NOT EXISTS idx_item_contents_fts ON item_contents USING GIN (fts_document);

-- 5. Multimodal embeddings (denormalized user_id + partial HNSW indexes for filtered search)
CREATE TABLE IF NOT EXISTS item_embeddings (
    item_id         UUID PRIMARY KEY REFERENCES items(id) ON DELETE CASCADE,
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    text_vec        VECTOR(384),                   -- multilingual-e5-small normalized embedding
    image_vec       VECTOR(768),                   -- SigLIP 2 base-patch16-224 normalized embedding
    model_version   VARCHAR(64) NOT NULL,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_emb_user_id ON item_embeddings (user_id);
CREATE INDEX IF NOT EXISTS idx_emb_text_hnsw
    ON item_embeddings USING hnsw (text_vec vector_cosine_ops)
    WHERE text_vec IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_emb_image_hnsw
    ON item_embeddings USING hnsw (image_vec vector_cosine_ops)
    WHERE image_vec IS NOT NULL;

-- 6. Zero-organization unsupervised topic clusters (HDBSCAN)
CREATE TABLE IF NOT EXISTS auto_clusters (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    label           VARCHAR(64) NOT NULL,
    centroid_vec    VECTOR(384),
    item_count      INT NOT NULL DEFAULT 0,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_auto_clusters_user ON auto_clusters (user_id, item_count DESC);

CREATE TABLE IF NOT EXISTS item_clusters (
    item_id         UUID NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    cluster_id      UUID NOT NULL REFERENCES auto_clusters(id) ON DELETE CASCADE,
    confidence      REAL NOT NULL DEFAULT 1.0,
    PRIMARY KEY (item_id, cluster_id)
);

-- 7. Curated collections & public share cards (for next/og)
CREATE TABLE IF NOT EXISTS collections (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title           VARCHAR(128) NOT NULL,
    description     TEXT NOT NULL DEFAULT '',
    share_slug      VARCHAR(64) UNIQUE,            -- Public URL slug when is_public = TRUE
    is_public       BOOLEAN NOT NULL DEFAULT FALSE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_collections_user ON collections (user_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS collection_items (
    collection_id   UUID NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
    item_id         UUID NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    position        INT NOT NULL DEFAULT 0,
    added_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (collection_id, item_id)
);

-- 8. Async ingestion & Dead-Letter Queue (DLQ) audit table
CREATE TABLE IF NOT EXISTS ingest_jobs (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    item_id         UUID NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    priority        SMALLINT NOT NULL DEFAULT 1 CHECK (priority IN (1, 2)), -- 1=realtime, 2=bulk
    attempts        INT NOT NULL DEFAULT 0,
    last_error      TEXT,
    status          VARCHAR(16) NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'done', 'dlq')),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_ingest_jobs_status ON ingest_jobs (status, priority, created_at);
CREATE INDEX IF NOT EXISTS idx_ingest_jobs_item ON ingest_jobs (item_id);
