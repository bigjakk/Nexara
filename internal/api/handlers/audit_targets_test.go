package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// Which id in an entry's details is another person's: any of the writers' keys,
// never the actor's own, and never a Proxmox user name in the same key.
func TestTargetUserID(t *testing.T) {
	t.Parallel()
	actor, other := uuid.New(), uuid.New()
	for _, tt := range []struct {
		name, details string
		want          uuid.UUID
	}{
		{"shared with", `{"target_user_id":"` + other.String() + `"}`, other},
		{"invited", `{"invitee_id":"` + other.String() + `"}`, other},
		{"staff added", `{"user_id":"` + other.String() + `"}`, other},
		{"their API key revoked", `{"key_owner_id":"` + other.String() + `"}`, other},
		{"left by themself", `{"target_user_id":"` + actor.String() + `"}`, uuid.Nil},
		{"a Proxmox user", `{"user_id":"alice@pve"}`, uuid.Nil},
		{"nobody", `{"vmid":100}`, uuid.Nil},
		{"not an object", `[]`, uuid.Nil},
	} {
		if got := targetUserID(UserUUID(actor), tt.details); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}

// Every read of the audit rows names whom a machine was shared with, beside who shared it,
// to a caller who may view users, and to no other (the built-in Operator).
func TestAuditReadsNameTheOtherPerson(t *testing.T) {
	t.Parallel()
	other := uuid.New()
	details := json.RawMessage(`{"target_user_id":"` + other.String() + `"}`)
	const action = "portal_member_add"
	dbtx := func() *auditRowsDBTX {
		return &auditRowsDBTX{
			rowsFor: map[string][]any{
				"ListAuditLogAdvanced":       {db.ListAuditLogAdvancedRow{ID: uuid.New(), Action: action, Details: details}},
				"ListRecentAuditLogEnriched": {db.ListRecentAuditLogEnrichedRow{ID: uuid.New(), Action: action, Details: details}},
				"ListHistory": {db.ListHistoryRow{EntryID: "audit:" + uuid.NewString(), Kind: "audit", Source: "nexara", Action: action,
					Total: 1, Details: details, Fields: []string{}}},
				"ListUserNames": {db.ListUserNamesRow{ID: other, Email: "bob@example.com", DisplayName: "Bob"}},
			},
			rowFor: map[string]any{"CountAuditLogAdvanced": struct{ N int64 }{1}},
		}
	}
	vmid := historyTestProps("cluster_id", apischema.StdOption("cluster-id"))
	vmid["vmid"] = apischema.Property{Type: apischema.Integer}
	for name, route := range map[string]func(*auditRowsDBTX) (string, string, fiber.Handler){
		"audit log": func(d *auditRowsDBTX) (string, string, fiber.Handler) {
			return "/audit-log", "/audit-log", withRequestParams(t, auditListMirror(t), nil, NewAuditHandler(db.New(d), nil).List)
		},
		"a cluster's audit log": func(d *auditRowsDBTX) (string, string, fiber.Handler) {
			return "/clusters/:cluster_id/audit-log", "/clusters/" + uuid.NewString() + "/audit-log",
				withRequestParams(t, auditPerClusterMirror(t), []string{"cluster_id"}, NewAuditHandler(db.New(d), nil).ListByCluster)
		},
		"JSON export": func(d *auditRowsDBTX) (string, string, fiber.Handler) {
			return "/export", "/export?format=json", withRequestParams(t, auditExportMirror(t), nil, NewAuditHandler(db.New(d), nil).Export)
		},
		"activity drawer": func(d *auditRowsDBTX) (string, string, fiber.Handler) {
			return "/recent", "/recent", withRequestParams(t, apischema.Properties{}, nil, NewAuditHandler(db.New(d), nil).ListRecent)
		},
		"history": func(d *auditRowsDBTX) (string, string, fiber.Handler) {
			return "/clusters/:cluster_id/guests/:vmid/history", "/clusters/" + uuid.NewString() + "/guests/100/history",
				withRequestParams(t, vmid, []string{"cluster_id", "vmid"}, NewHistoryHandler(d, db.New(d)).Route(GuestHistory()).List)
		},
	} {
		for _, tt := range []struct {
			grants []string
			want   targetUser
		}{
			{[]string{"view:audit", "view:vm", "view:user"}, targetUser{TargetUserEmail: "bob@example.com", TargetUserDisplayName: "Bob"}},
			{[]string{"view:audit", "view:vm"}, targetUser{}},
		} {
			app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler})
			app.Use(func(c fiber.Ctx) error {
				c.Locals("user_id", uuid.New())
				c.Locals("rbac_engine", newGrantEngine(tt.grants...))
				return c.Next()
			})
			pattern, path, handler := route(dbtx())
			app.Get(pattern, handler)
			resp, err := app.Test(httptest.NewRequest(http.MethodGet, path, nil))
			if err != nil {
				t.Fatal(err)
			}
			var page struct {
				Items []targetUser `json:"items"`
			}
			err = json.NewDecoder(resp.Body).Decode(&page)
			_ = resp.Body.Close()
			if err != nil || len(page.Items) != 1 || page.Items[0] != tt.want {
				t.Errorf("%s as %v: %d %+v (%v), want %+v", name, tt.grants, resp.StatusCode, page.Items, err, tt.want)
			}
		}
	}
}
