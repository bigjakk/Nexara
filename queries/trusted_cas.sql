-- name: ListTrustedCAs :many
SELECT * FROM trusted_ca_certificates ORDER BY created_at, fingerprint;

-- name: ListTrustedCAPEMs :many
SELECT certificate_pem FROM trusted_ca_certificates ORDER BY fingerprint;

-- One statement, so a file's certificates are stored together or not at all. Answers the ones
-- that were not there yet.
-- name: AddTrustedCAs :many
INSERT INTO trusted_ca_certificates (certificate_pem, fingerprint)
SELECT unnest(@certificate_pems::text[]), unnest(@fingerprints::text[])
ON CONFLICT (fingerprint) DO NOTHING
RETURNING *;

-- name: DeleteTrustedCA :one
DELETE FROM trusted_ca_certificates WHERE id = $1 RETURNING *;
