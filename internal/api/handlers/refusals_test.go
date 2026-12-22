package handlers

import (
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/audit"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// A signed-in account's 403 leaves a row naming the account and the declared route,
// whichever way the handler answered it. Proxmox refusing Nexara's token is not the
// caller's refusal, and one that has a row of its own gets no second.
func TestRecordRefusals(t *testing.T) {
	t.Parallel()
	forbidden := func(fiber.Ctx) error { return fiber.NewError(fiber.StatusForbidden, "Insufficient permissions") }
	upstream := func(fiber.Ctx) error {
		return mapProxmoxError(fmt.Errorf("stop: %w", proxmox.ErrForbidden))
	}
	for _, tt := range []struct {
		name    string
		method  string
		user    uuid.UUID
		handler fiber.Handler
		want    string // the row's details, "" for none
		routine bool
	}{
		{"a refused change", "PUT", uuid.New(), forbidden, `{"method":"PUT","route":"/things/:id"}`, false},
		{"a refused read is routine", "GET", uuid.New(), forbidden, `{"method":"GET","route":"/things/:id"}`, true},
		{"a refusal the handler wrote itself", "PUT", uuid.New(), func(c fiber.Ctx) error {
			return portalFail(c, fiber.StatusForbidden, "not_allowed", "You can't change this person.", nil)
		}, `{"method":"PUT","route":"/things/:id"}`, false},
		{"nobody signed in", "PUT", uuid.Nil, forbidden, "", false},
		{"not a refusal", "PUT", uuid.New(), func(fiber.Ctx) error { return fiber.ErrNotFound }, "", false},
		{"Proxmox refused Nexara", "PUT", uuid.New(), upstream, "", false},
		{"Proxmox refused Nexara, reworded", "PUT", uuid.New(), func(fiber.Ctx) error {
			return describeUnverifiable(fmt.Errorf("read: %w", proxmox.ErrForbidden), "Nothing was created")
		}, "", false},
		{"audited already", "PUT", uuid.New(), func(c fiber.Ctx) error {
			c.Locals(audit.LocalRefusalAudited, true)
			return fiber.ErrForbidden
		}, "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dbtx := &auditRowsDBTX{execOK: map[string]bool{"InsertAuditLog": true}}
			app := fiber.New()
			app.Use(RecordRefusals(db.New(dbtx), nil, nil))
			app.Add([]string{tt.method}, "/things/:id", func(c fiber.Ctx) error {
				if tt.user != uuid.Nil {
					c.Locals("user_id", tt.user)
				}
				return tt.handler(c)
			})
			resp, err := app.Test(httptest.NewRequest(tt.method, "/things/typed-by-the-caller", nil))
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			rows := dbtx.execsOf("InsertAuditLog")
			if tt.want == "" {
				if len(rows) != 0 {
					t.Errorf("rows = %v, want none", rows)
				}
				return
			}
			if len(rows) != 1 {
				t.Fatalf("%d rows, want 1", len(rows))
			}
			// The query's arguments, in its order: cluster, user, type, id, action, details, routine.
			if r := rows[0]; r[1] != UserUUID(tt.user) || r[3] != tt.user.String() || r[4] != audit.RequestRefused ||
				fmt.Sprintf("%s", r[5]) != tt.want || r[6] != tt.routine {
				t.Errorf("row = %v, want %s by %s, routine %v", r, tt.want, tt.user, tt.routine)
			}
		})
	}
}
