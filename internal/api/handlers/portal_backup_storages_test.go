package handlers

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// backupStorageWorld is the choices query's world: the cluster's backup-capable storages and the chosen set.
type backupStorageWorld struct {
	capable []string
	chosen  []string
	audit   []string
}

func (w *backupStorageWorld) ListPortalBackupStorageChoices(context.Context, uuid.UUID) ([]db.ListPortalBackupStorageChoicesRow, error) {
	rows := make([]db.ListPortalBackupStorageChoicesRow, 0, len(w.capable))
	for _, s := range w.capable {
		rows = append(rows, db.ListPortalBackupStorageChoicesRow{Storage: s, Type: "dir", Chosen: slices.Contains(w.chosen, s)})
	}
	return rows, nil
}

func (w *backupStorageWorld) LockPortalBackupStorages(context.Context, string) error { return nil }

// A nil Keep is SQL NULL, so NOT (storage = ANY(NULL)) is NULL and drops nothing: the fake keeps that.
func (w *backupStorageWorld) DeletePortalBackupStoragesNotIn(_ context.Context, a db.DeletePortalBackupStoragesNotInParams) ([]string, error) {
	if a.Keep == nil {
		return nil, nil
	}
	var gone []string
	w.chosen = slices.DeleteFunc(w.chosen, func(s string) bool {
		drop := !slices.Contains(a.Keep, s)
		if drop {
			gone = append(gone, s)
		}
		return drop
	})
	return gone, nil
}

func (w *backupStorageWorld) InsertPortalBackupStorages(_ context.Context, a db.InsertPortalBackupStoragesParams) ([]string, error) {
	var added []string
	for _, s := range a.Storages {
		if !slices.Contains(w.chosen, s) {
			w.chosen = append(w.chosen, s)
			added = append(added, s)
		}
	}
	return added, nil
}

func backupStorageApp(t *testing.T, w *backupStorageWorld) *fiber.App {
	t.Helper()
	h := &PortalBackupStorageHandler{q: w,
		begin: func(_ context.Context, fn func(portalBackupStorageTx) error) error {
			saved := slices.Clone(w.chosen)
			if err := fn(w); err != nil {
				w.chosen = saved
				return err
			}
			return nil
		},
		record: func(_ fiber.Ctx, _ uuid.UUID, details json.RawMessage) { w.audit = append(w.audit, string(details)) }}
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() })
	cluster := apischema.Properties{"cluster_id": {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath}}
	props := apischema.Properties{
		"cluster_id": cluster["cluster_id"],
		"storages":   {Type: apischema.Array, Items: &apischema.Property{Type: apischema.String}},
	}
	app.Get("/c/:cluster_id/backup-storages", withRequestParams(t, cluster, []string{"cluster_id"}, h.List))
	app.Put("/c/:cluster_id/backup-storages", withRequestParams(t, props, []string{"cluster_id"}, h.Put))
	return app
}

func TestPortalBackupStorages(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		chosen      []string
		body        string
		want        int
		wantChosen  []string
		wantAudit   string // empty: no audit row
		wantInError []string
	}{
		{name: "replaces the set", chosen: []string{"store01", "store02"}, body: `{"storages":["store02","store03","store03"]}`,
			want: 200, wantChosen: []string{"store02", "store03"}, wantAudit: `{"added":["store03"],"removed":["store01"]}`},
		{name: "an empty list clears it", chosen: []string{"store01"}, body: `{"storages":[]}`,
			want: 200, wantChosen: []string{}, wantAudit: `{"added":[],"removed":["store01"]}`},
		{name: "unchanged is not audited", chosen: []string{"store01"}, body: `{"storages":["store01"]}`,
			want: 200, wantChosen: []string{"store01"}},
		{name: "a name that is not backup-capable refuses all", chosen: []string{"store01"}, body: `{"storages":["store02","iso-only","gone"]}`,
			want: 422, wantChosen: []string{"store01"}, wantInError: []string{"iso-only", "gone"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := &backupStorageWorld{capable: []string{"store01", "store02", "store03"}, chosen: slices.Clone(tc.chosen)}
			app := backupStorageApp(t, w)
			req := httptest.NewRequest("PUT", "/c/"+uuid.NewString()+"/backup-storages", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			raw, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != tc.want {
				t.Fatalf("status %d, want %d: %s", resp.StatusCode, tc.want, raw)
			}
			slices.Sort(w.chosen)
			if !slices.Equal(w.chosen, tc.wantChosen) {
				t.Fatalf("chosen %v, want %v", w.chosen, tc.wantChosen)
			}
			if got := strings.Join(w.audit, "|"); got != tc.wantAudit {
				t.Fatalf("audit %q, want %q", got, tc.wantAudit)
			}
			for _, name := range tc.wantInError {
				if !strings.Contains(string(raw), name) {
					t.Fatalf("422 does not name %q: %s", name, raw)
				}
			}
			if tc.want == 422 && strings.Contains(string(raw), "store02") {
				t.Fatalf("422 names a storage the request held that is fine: %s", raw)
			}
		})
	}
}

func TestPortalBackupStoragesList(t *testing.T) {
	t.Parallel()
	w := &backupStorageWorld{capable: []string{"store01", "store02"}, chosen: []string{"store02"}}
	req := httptest.NewRequest("GET", "/c/"+uuid.NewString()+"/backup-storages", nil)
	resp, err := backupStorageApp(t, w).Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	want := `{"items":[{"storage":"store01","type":"dir","shared":false,"chosen":false},` +
		`{"storage":"store02","type":"dir","shared":false,"chosen":true}],"total":2}`
	if string(raw) != want {
		t.Fatalf("got %s, want %s", raw, want)
	}
}
