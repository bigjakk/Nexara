package collector

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The hourly read stores the expiry the cluster's token reads on its own entry
// (User.pm read_token answers expire as a number, 0 for none), NULL for one
// that never expires, and writes nothing when Proxmox refuses the read.
func TestSyncAllTokenExpiries(t *testing.T) {
	t.Parallel()
	expiring := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		answer http.HandlerFunc
		want   []pgtype.Timestamptz // the expiries written, in order
	}{
		{"an expiring token", func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, map[string]any{"expire": expiring.Unix(), "privsep": 1, "comment": "Managed by Nexara"})
		}, []pgtype.Timestamptz{{Time: expiring, Valid: true}}},
		{"a token that never expires", func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, map[string]any{"expire": 0, "privsep": 0})
		}, []pgtype.Timestamptz{{}}},
		{"a refused read", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, `{"data":null}`, http.StatusForbidden)
		}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := newTestServer(t, map[string]http.HandlerFunc{"/api2/json/access/users/user@pam/token/test": tc.answer})
			t.Cleanup(srv.Close)
			mq := newMockQueries()
			mq.clusters = []db.Cluster{makeCluster(t, srv.URL)}
			newTestSyncer(mq).SyncAllTokenExpiries(context.Background())

			if len(mq.tokenExpiries) != len(tc.want) {
				t.Fatalf("writes = %+v, want %d", mq.tokenExpiries, len(tc.want))
			}
			for i, w := range mq.tokenExpiries {
				c := mq.clusters[0]
				if w.ID != c.ID || w.ApiUrl != c.ApiUrl || w.TokenID != c.TokenID ||
					w.TokenExpiresAt.Valid != tc.want[i].Valid || !w.TokenExpiresAt.Time.Equal(tc.want[i].Time) {
					t.Errorf("write %+v, want expiry %+v for the cluster's own token", w, tc.want[i])
				}
			}
		})
	}
}

// A cached client that still points at the row's previous address (a missed
// invalidation) must not have its expiry written onto the row as it is now.
func TestSyncAllTokenExpiries_ReadsThroughTheRowNotTheCache(t *testing.T) {
	t.Parallel()
	answer := func(expire time.Time) *httptest.Server {
		srv := newTestServer(t, map[string]http.HandlerFunc{
			"/api2/json/access/users/user@pam/token/test": func(w http.ResponseWriter, _ *http.Request) {
				jsonResponse(w, map[string]any{"expire": expire.Unix()})
			}})
		t.Cleanup(srv.Close)
		return srv
	}
	stale, current := time.Date(2029, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC)
	old, now := answer(stale), answer(current)

	row := makeCluster(t, now.URL)
	cached := row
	cached.ApiUrl = old.URL
	cache := proxmox.NewClientCache(staleClusterQueries{cached}, testEncryptionKey, nil, nil)
	if _, err := cache.Get(context.Background(), row.ID); err != nil { // primes the stale entry
		t.Fatal(err)
	}
	mq := newMockQueries()
	mq.clusters = []db.Cluster{row}
	s := newTestSyncer(mq)
	s.SetProxmoxCache(cache)
	s.SyncAllTokenExpiries(context.Background())
	if len(mq.tokenExpiries) != 1 || !mq.tokenExpiries[0].TokenExpiresAt.Time.Equal(current) {
		t.Errorf("writes = %+v, want the expiry %v read from the row's own address", mq.tokenExpiries, current)
	}
}

// staleClusterQueries answers the cache with a row an edit has since replaced.
type staleClusterQueries struct{ row db.Cluster }

func (q staleClusterQueries) GetCluster(context.Context, uuid.UUID) (db.Cluster, error) {
	return q.row, nil
}
func (q staleClusterQueries) GetPBSServer(context.Context, uuid.UUID) (db.PbsServer, error) {
	return db.PbsServer{}, errors.New("not used")
}
func (q staleClusterQueries) ListNodeEndpoints(context.Context, uuid.UUID) ([]db.ListNodeEndpointsRow, error) {
	return nil, nil
}
