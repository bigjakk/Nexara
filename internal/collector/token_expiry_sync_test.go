package collector

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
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
