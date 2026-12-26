-- name: CreatePBSServer :one
INSERT INTO pbs_servers (name, api_url, token_id, token_secret_encrypted, cluster_id, tls_fingerprint,
    token_cluster_api_url)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: GetPBSServer :one
SELECT * FROM pbs_servers WHERE id = $1;

-- name: ListPBSServers :many
SELECT * FROM pbs_servers ORDER BY created_at DESC;

-- name: ListPBSServersByCluster :many
SELECT * FROM pbs_servers WHERE cluster_id = $1 ORDER BY created_at DESC;

-- name: UpdatePBSServer :one
UPDATE pbs_servers
SET name = $2,
    api_url = $3,
    token_id = $4,
    token_secret_encrypted = $5,
    cluster_id = $6,
    tls_fingerprint = $7,
    token_cluster_api_url = $8,
    -- A new address may be another PBS: the collector reads the id again.
    instance_id = CASE WHEN pbs_servers.api_url = $3 THEN pbs_servers.instance_id ELSE '' END,
    served_fingerprint = CASE WHEN pbs_servers.api_url = $3 THEN pbs_servers.served_fingerprint ELSE '' END
WHERE id = $1
RETURNING *;

-- name: UpdatePBSServerIfUnchanged :one
-- Edit server as a compare-and-swap: it writes only while the row still holds the secret and the pin the edit was
-- read with, so an Edit racing a token Rotate or a Trust cannot write the revoked secret or the old pin back.
UPDATE pbs_servers
SET name = $2,
    api_url = $3,
    token_id = $4,
    token_secret_encrypted = $5,
    cluster_id = $6,
    tls_fingerprint = $7,
    token_cluster_api_url = $8,
    -- A new address may be another PBS: the collector reads the id again.
    instance_id = CASE WHEN pbs_servers.api_url = $3 THEN pbs_servers.instance_id ELSE '' END,
    served_fingerprint = CASE WHEN pbs_servers.api_url = $3 THEN pbs_servers.served_fingerprint ELSE '' END
WHERE id = $1
  AND token_secret_encrypted = sqlc.arg(seen_secret)
  AND tls_fingerprint = sqlc.arg(seen_fingerprint)
RETURNING *;

-- name: DeletePBSServer :exec
DELETE FROM pbs_servers WHERE id = $1;

-- name: ListActivePBSServers :many
SELECT * FROM pbs_servers ORDER BY created_at ASC;

-- name: UpdatePBSServerTLSFingerprint :one
-- Moves the pin only from the one the operator saw, at the URL they saw it on.
UPDATE pbs_servers
SET tls_fingerprint = sqlc.arg(new_fingerprint)
WHERE id = sqlc.arg(id) AND api_url = sqlc.arg(api_url) AND tls_fingerprint = sqlc.arg(seen_fingerprint)
RETURNING *;

-- name: UpdatePBSServerTokenSecret :one
-- Stores a rotated token secret only while the row still names that token at that URL; the pairing is kept.
UPDATE pbs_servers
SET token_secret_encrypted = $4
WHERE id = $1 AND token_id = $2 AND api_url = $3
RETURNING *;

-- name: LockPBSServerForUpdate :one
SELECT * FROM pbs_servers WHERE id = $1 FOR UPDATE;

-- name: SetPBSServerInstanceID :exec
-- The id PBS reports for itself; the collector stores it when it changes.
UPDATE pbs_servers SET instance_id = $2 WHERE id = $1 AND instance_id <> $2;

-- name: SetPBSServerServedFingerprint :exec
-- The certificate the server presented to the collector, stored when it changes.
UPDATE pbs_servers SET served_fingerprint = $2 WHERE id = $1 AND served_fingerprint <> $2;
