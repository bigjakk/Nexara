-- name: CreateCluster :one
INSERT INTO clusters (
    name, api_url, token_id, token_secret_encrypted, tls_fingerprint,
    sync_interval_seconds, is_active,
    credential_source, bootstrap_user_id, bootstrap_token_name,
    bootstrap_created_user, bootstrap_created_acl, bootstrap_created_at,
    token_expires_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
RETURNING *;

-- name: GetCluster :one
SELECT * FROM clusters WHERE id = $1;

-- name: GetClusterAPIURL :one
-- The address alone, without the credentials: what a check reads before any
-- Proxmox client is built (migration.CheckRemoteTunnel).
SELECT api_url FROM clusters WHERE id = $1;

-- name: ListClusters :many
SELECT * FROM clusters ORDER BY created_at DESC;

-- name: UpdateCluster :one
-- token_expires_at describes the token the row named before: a new token id,
-- secret or address forgets it (the old row's values are what the CASE reads),
-- and the collector reads the new token's within the hour.
UPDATE clusters
SET name = $2,
    api_url = $3,
    token_id = $4,
    token_secret_encrypted = $5,
    tls_fingerprint = $6,
    sync_interval_seconds = $7,
    is_active = $8,
    token_expires_at = CASE
        WHEN api_url = $3 AND token_id = $4 AND token_secret_encrypted = $5 THEN token_expires_at
    END,
    -- It is about this address and this way of checking its certificate.
    certificate_error = CASE WHEN api_url = $3 AND tls_fingerprint = $6 THEN certificate_error ELSE '' END
WHERE id = $1
RETURNING *;

-- name: CountClustersSharingBootstrapUser :one
-- How many OTHER cluster rows authenticate to Proxmox as the same PVE user.
--
-- Asked before revoking anything at delete time. A privsep=0 token inherits its
-- owner's privileges outright, and a privsep=1 token's effective rights are the
-- intersection with its owner's — so removing the owner, or its only role
-- grant, silently kills every other token on that account. The sibling cluster
-- stays listed in Nexara and simply stops being able to reach Proxmox.
--
-- Matched on the OWNER PARSED OUT OF token_id, not on the bootstrap_* columns:
--
--   * it catches a manually-added cluster that happens to use the same account,
--     which the provenance columns never describe;
--   * it survives Update clearing provenance on a re-pointed cluster;
--   * it does not depend on two rows spelling api_url identically. Host is
--     deliberately NOT compared: the same account name on a genuinely different
--     hypervisor makes this over-report, which costs an un-revoked credential
--     that the audit row names — the opposite mistake costs a working cluster.
--
-- Self-exclusion is explicit rather than relying on the caller having already
-- deleted the row, so this stays correct if it is ever asked before the delete
-- (a dry-run or a preview endpoint).
--
-- The owner is everything before the LAST "!", as Proxmox splits a token id
-- (pve-access-control, PVE/AccessControl.pm token_full_regex): a user name may
-- contain "!" (user_regex is [^\s:/]+), a realm and a token name may not. A token
-- id with no "!" is compared whole, as split_part did.
SELECT count(*) FROM clusters
WHERE id <> sqlc.arg(exclude_cluster_id)
  AND left(token_id, length(token_id) - strpos(reverse(token_id), '!')) = sqlc.arg(bootstrap_user_id);

-- name: ClearClusterCredentialProvenance :exec
-- Forget that Nexara minted this cluster's credential.
--
-- Run when the cluster is re-pointed at a different endpoint or a different
-- token: the recorded PVE user and token name describe objects on the OLD
-- target, and acting on them against the new one would delete something Nexara
-- never created.
UPDATE clusters
SET credential_source      = 'manual',
    bootstrap_user_id      = '',
    bootstrap_token_name   = '',
    bootstrap_created_user = false,
    bootstrap_created_acl  = false,
    bootstrap_created_at   = NULL
WHERE id = $1;

-- DeleteClusterAndScopedRoles removes a cluster and, in the same statement and so
-- in the same transaction, the role assignments scoped to it. The key 000123 puts
-- on user_roles.scope_id would cascade them anyway; deleting them here is what lets
-- the statement say whose they were: one user id per assignment removed, so the
-- caller can clear those users' cached permissions, which would otherwise keep the
-- grant for up to five minutes after the rows are gone.
-- name: DeleteClusterAndScopedRoles :many
WITH revoked AS (
    DELETE FROM user_roles
    WHERE scope_type = 'cluster' AND scope_id = sqlc.arg('id')::uuid
    RETURNING user_id
), removed AS (
    DELETE FROM clusters WHERE id = sqlc.arg('id')::uuid
)
SELECT user_id FROM revoked;

-- name: ListActiveClusters :many
SELECT * FROM clusters WHERE is_active = true ORDER BY created_at;

-- name: UpdateClusterPVEVersion :exec
UPDATE clusters SET pve_version = $2 WHERE id = $1;

-- name: UpdateClusterQuorate :exec
UPDATE clusters SET quorate = $2 WHERE id = $1;

-- name: SetClusterPVEClusterID :exec
-- Records the cluster ID Proxmox VE reports (cluster-id on /cluster/status, from
-- 9.3), only on a change, as the updated_at trigger fires on any write. The
-- collector never sends an empty one: a node of a half-upgraded cluster reports
-- none, and must not clear what an upgraded one reported.
UPDATE clusters SET pve_cluster_id = $2 WHERE id = $1 AND pve_cluster_id IS DISTINCT FROM $2;

-- name: SetClusterTokenExpiry :exec
-- Records when the cluster's API token expires, as the token read its own
-- entry (NULL: it never expires). Only onto the row that still names that
-- token at that address, so a read racing an edit of the credential writes
-- nothing; and only on a change, as the updated_at trigger fires on any write.
UPDATE clusters SET token_expires_at = sqlc.narg('token_expires_at')
WHERE id = sqlc.arg('id')
  AND api_url = sqlc.arg('api_url')
  AND token_id = sqlc.arg('token_id')
  AND token_expires_at IS DISTINCT FROM sqlc.narg('token_expires_at');

-- name: UpdateClusterTLSFingerprint :execrows
-- Narrow on purpose. Re-pinning a rotated certificate is the one field the
-- verify-certificate flow may change, and going through the full UpdateCluster
-- would make it possible to clobber an api_url or credential that someone else
-- edited between the operator seeing the banner and clicking accept.
UPDATE clusters
SET tls_fingerprint = $2,
    updated_at = now()
-- api_url is part of the predicate, not just the row identity: the caller
-- dialled a specific address to obtain this fingerprint, so if someone
-- re-pointed the cluster in between, pinning would attach the old endpoint's
-- certificate to the new address. Zero rows means "it moved, start over".
WHERE id = $1 AND api_url = $3;

-- name: GetClusterCorosyncName :one
-- The corosync name the cluster's node rows were read from, another one its
-- API URL answered with since ('' when none), and whether an operator accepted
-- the name (AcceptClusterCorosyncName). Syncer.pruneRemovedNodes.
SELECT corosync_name, corosync_name_reported, corosync_name_accepted FROM clusters WHERE id = $1;

-- name: RecordClusterCorosyncName :execrows
-- Records the name a reading that can tell the cluster's members named: the
-- first one (none recorded yet), or the recorded one again, which clears a
-- reported mismatch. Never replaces another recorded name; writes nothing when
-- nothing changes.
UPDATE clusters
SET corosync_name = @name, corosync_name_reported = ''
WHERE id = @id
  AND @name::text <> ''
  AND (corosync_name = '' OR corosync_name = @name)
  AND (corosync_name <> @name OR corosync_name_reported <> '');

-- name: ReportClusterCorosyncNameMismatch :execrows
-- Records that the API URL answered with a cluster other than the recorded
-- one. One row only when the reported name changes, so the caller audits each
-- mismatch once.
UPDATE clusters
SET corosync_name_reported = @reported, corosync_name_accepted = false
WHERE id = @id
  AND corosync_name <> ''
  AND corosync_name <> @reported
  AND corosync_name_reported <> @reported;

-- name: AcceptClusterCorosyncName :execrows
-- An operator's acceptance of the reported name, for a renamed cluster or a
-- row moved to another cluster on purpose. Only the name they were shown: zero
-- rows when no mismatch is reported or another name is reported now.
UPDATE clusters
SET corosync_name = corosync_name_reported, corosync_name_reported = '', corosync_name_accepted = true
WHERE id = @id AND corosync_name_reported <> '' AND corosync_name_reported = @reported;

-- name: ClearClusterCorosyncNameAccepted :exec
-- An accepted name's waiver ends once a pass finds every node row listed.
UPDATE clusters SET corosync_name_accepted = false WHERE id = $1 AND corosync_name_accepted;

-- name: SetClusterCertificateError :exec
UPDATE clusters SET certificate_error = $2 WHERE id = $1 AND certificate_error <> $2;

-- name: ListClusterCertificateErrors :many
-- The clusters with no pin whose API URL serves a certificate Nexara refuses, for the clusters API's
-- health issues.
SELECT id, certificate_error FROM clusters WHERE is_active AND tls_fingerprint = '' AND certificate_error <> '';

-- name: ListClusterCorosyncNameMismatches :many
-- The clusters whose API URL answers with another cluster's name, for the
-- clusters API's health issues.
SELECT id, corosync_name, corosync_name_reported FROM clusters
WHERE corosync_name_reported <> '';
