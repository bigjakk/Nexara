package collector

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// TokenExpirySyncInterval is how often SyncAllTokenExpiries reads each
// cluster's API token. An expiry moves only when someone edits the token, and
// the issue it feeds warns 14 days ahead, so once an hour is plenty and keeps
// the read off the per-sync path.
const TokenExpirySyncInterval = time.Hour

// tokenExpirySyncTimeout bounds one cluster's read: a single GET.
const tokenExpirySyncTimeout = 30 * time.Second

// SyncAllTokenExpiries records when each active cluster's API token expires,
// read from the token's own entry (GET /access/users/{userid}/token/{tokenid}),
// for the clusters API's token_expiry issue. Each cluster runs in parallel.
//
// A read that fails, a 403 among them (a token without User.Modify over its
// user cannot see its own entry), changes nothing and reports nothing: the
// stored date, from onboarding or an earlier read, stays.
//
// Re-entrancy-guarded like SyncAllGuestOSTypes.
func (s *Syncer) SyncAllTokenExpiries(ctx context.Context) {
	if !s.tokenExpiryInFlight.CompareAndSwap(false, true) {
		return
	}
	defer s.tokenExpiryInFlight.Store(false)

	clusters, err := s.queries.ListActiveClusters(ctx)
	if err != nil {
		s.logger.Warn("token expiry sync: failed to list clusters", "error", err)
		return
	}

	var wg sync.WaitGroup
	for _, cluster := range clusters {
		wg.Add(1)
		go func(cluster db.Cluster) {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					s.logger.Error("token expiry sync panicked",
						"cluster_id", cluster.ID, "panic", r)
				}
			}()
			if err := s.syncClusterTokenExpiry(ctx, cluster); err != nil {
				// Debug, not Warn: the metrics pass already reports cluster
				// reachability problems loudly, and a refused read is expected.
				s.logger.Debug("token expiry sync failed",
					"cluster_id", cluster.ID, "error", err)
			}
		}(cluster)
	}
	wg.Wait()
}

// syncClusterTokenExpiry reads one cluster's token and stores its expiry, NULL
// for a token that never expires (expire 0).
func (s *Syncer) syncClusterTokenExpiry(ctx context.Context, cluster db.Cluster) error {
	ctx, cancel := context.WithTimeout(ctx, tokenExpirySyncTimeout)
	defer cancel()

	// Built from the row itself, never from the cache: a cached client can
	// outlive an edit of the credential or address (up to the cache's TTL when an
	// invalidation is missed), and the expiry it reads would be written onto a row
	// that now names another token or cluster.
	client, err := s.rowClient(cluster)
	if err != nil {
		return fmt.Errorf("build client: %w", err)
	}
	token, err := client.GetOwnToken(ctx)
	if err != nil {
		return err
	}
	var expires pgtype.Timestamptz
	if token.Expire > 0 {
		expires = pgtype.Timestamptz{Time: time.Unix(int64(token.Expire), 0).UTC(), Valid: true}
	}
	return s.queries.SetClusterTokenExpiry(ctx, db.SetClusterTokenExpiryParams{
		ID:             cluster.ID,
		ApiUrl:         cluster.ApiUrl,
		TokenID:        cluster.TokenID,
		TokenExpiresAt: expires,
	})
}

// rowClient builds a client from the cluster row's own address and credential.
func (s *Syncer) rowClient(cluster db.Cluster) (ProxmoxClient, error) {
	tokenSecret, err := crypto.Decrypt(cluster.TokenSecretEncrypted, s.encryptionKey)
	if err != nil {
		return nil, fmt.Errorf("token not decrypted: %w", err)
	}
	client, err := s.clientFactory(cluster.ApiUrl, cluster.TokenID, tokenSecret, cluster.TlsFingerprint)
	if err != nil {
		return nil, fmt.Errorf("create client: %w", err)
	}
	return client, nil
}
