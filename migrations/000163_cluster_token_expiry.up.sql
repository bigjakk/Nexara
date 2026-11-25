-- Automatic in-place upgrade — no manual steps, no operator action required.
-- Purely additive: one nullable column. PostgreSQL adds it without touching a
-- row, and NULL is the honest value for every existing cluster until the
-- collector first reads its token. No row is changed or deleted.
--
-- clusters.token_expires_at is when the cluster's API token stops working, as
-- Proxmox reports it on GET /access/users/{userid}/token/{tokenid} (expire, in
-- seconds since the epoch; 0 is no expiration date and is stored as NULL).
-- Onboarding writes it from the token it mints; the collector reads it again
-- at most once an hour (collector.TokenExpirySyncInterval). The clusters API
-- reports a "token_expiry" issue from it. NULL also covers a token that cannot
-- read its own entry, which says nothing. PUT /clusters/:id clears it when the
-- credential changes, so a replaced token never inherits the old one's date.
--
-- Interrupted: the file is one transaction; it rolls back and re-runs cleanly
-- (ADD COLUMN IF NOT EXISTS).

ALTER TABLE clusters ADD COLUMN IF NOT EXISTS token_expires_at TIMESTAMPTZ;
COMMENT ON COLUMN clusters.token_expires_at IS 'When the API token expires, as Proxmox reports it; NULL when it never expires or is not known';
