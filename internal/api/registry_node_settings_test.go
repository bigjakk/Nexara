package api

import (
	"net/http"
	"slices"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// The collector reads a node's settings only every two minutes, and the node and cluster pages show
// what is stored: a save stores what it set, as the collector would, and touches nothing else.
func TestNodeSettingsAreStoredWhenSaved(t *testing.T) {
	t.Parallel()
	text := func(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }
	unset := pgtype.Text{}
	for _, tt := range []struct {
		path, body string
		save       func(*handlers.NodeHandler) func(fiber.Ctx, *apischema.Params) error
		want       []any // dns_servers, dns_search, timezone, subscription_status, subscription_level
	}{
		{"/dns", `{"search":"example.com","dns1":"192.0.2.53","dns2":"","dns3":"192.0.2.54"}`,
			func(h *handlers.NodeHandler) func(fiber.Ctx, *apischema.Params) error { return h.SetNodeDNS },
			[]any{text("192.0.2.53, 192.0.2.54"), text("example.com"), unset, unset, unset}},
		{"/time", `{"timezone":"Etc/UTC"}`,
			func(h *handlers.NodeHandler) func(fiber.Ctx, *apischema.Params) error { return h.SetNodeTimezone },
			[]any{unset, unset, text("Etc/UTC"), unset, unset}},
		{"/subscription", `{"key":"pve2c-0123456789"}`, // which stores what the node then answers
			func(h *handlers.NodeHandler) func(fiber.Ctx, *apischema.Params) error {
				return h.SetNodeSubscriptionKey
			},
			[]any{unset, unset, unset, text("active"), text("c")}},
	} {
		t.Run(tt.path, func(t *testing.T) {
			t.Parallel()
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path != "/api2/json/nodes/"+testNodeName+tt.path {
					return false
				}
				answer := `{"data":null}`
				if r.Method == http.MethodGet {
					answer = `{"data":{"status":"active","level":"c"}}`
				}
				_, _ = w.Write([]byte(answer))
				return true
			}}
			path := nodeScope + "/:node_name" + tt.path
			app, dbtx := newPVEAppAs(t, pve, grantsOf("manage:node"), fiber.MethodPut, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return tt.save(handlers.NewNodeHandler(q, backupRunEncKey, nil))
				})
			dbtx.execs = []string{"UpdateNodeSettings"}
			if status, body := sendAs(t, app, http.MethodPut, nodeRoute(path), tt.body); status != http.StatusOK {
				t.Fatalf("answered %d: %s", status, body)
			}
			want := append(tt.want, uuid.MustParse(testClusterID), testNodeName)
			if got := dbtx.execArgs["UpdateNodeSettings"]; !slices.Equal(got, want) {
				t.Errorf("stored %v, want %v", got, want)
			}
		})
	}
}
