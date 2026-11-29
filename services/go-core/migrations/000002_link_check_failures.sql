-- Track consecutive dead-link check failures so transient 404s or anti-bot 403/429 responses
-- never cause false-positive dead_404 markings.
ALTER TABLE items
    ADD COLUMN IF NOT EXISTS link_check_failures INT NOT NULL DEFAULT 0;
