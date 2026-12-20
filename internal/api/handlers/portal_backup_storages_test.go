package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// backupStorageWorld is the choices query's world: the cluster's backup-capable storages and the chosen set.
type backupStorageWorld struct {
	capable []string
	chosen  []string
	target  string // the chosen storage customers' own backups go to
	audit   []string
}

func (w *backupStorageWorld) ListPortalBackupStorageChoices(context.Context, uuid.UUID) ([]db.ListPortalBackupStorageChoicesRow, error) {
	rows := make([]db.ListPortalBackupStorageChoicesRow, 0, len(w.capable))
	for _, s := range w.capable {
		rows = append(rows, db.ListPortalBackupStorageChoicesRow{Storage: s, Type: "dir", Chosen: slices.Contains(w.chosen, s), Target: s == w.target})
	}
	for _, s := range w.chosen { // a chosen storage that left, as the query's second branch answers it
		if !slices.Contains(w.capable, s) {
			rows = append(rows, db.ListPortalBackupStorageChoicesRow{Storage: s, Chosen: true, Missing: true})
		}
	}
	return rows, nil
}

func (w *backupStorageWorld) GetPortalBackupTarget(context.Context, uuid.UUID) (string, error) {
	if w.target == "" {
		return "", pgx.ErrNoRows
	}
	return w.target, nil
}

func (w *backupStorageWorld) ClearPortalBackupTarget(context.Context, uuid.UUID) error {
	w.target = ""
	return nil
}

func (w *backupStorageWorld) SetPortalBackupTarget(_ context.Context, a db.SetPortalBackupTargetParams) error {
	if w.target != "" { // the unique index: one target a cluster
		return errors.New("two targets")
	}
	w.target = a.Target
	return nil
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
			saved, savedTarget := slices.Clone(w.chosen), w.target
			if err := fn(w); err != nil {
				w.chosen, w.target = saved, savedTarget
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
		"target":     {Type: apischema.String, Optional: true},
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
		target      string // the target before
		wantTarget  string
		body        string
		want        int
		wantChosen  []string
		wantAudit   string // empty: no audit row
		wantInError []string
	}{
		{name: "replaces the set", chosen: []string{"store01", "store02"}, body: `{"storages":["store02","store03","store03"]}`,
			want: 200, wantChosen: []string{"store02", "store03"}, wantAudit: `{"added":["store03"],"removed":["store01"],"target":""}`},
		{name: "an empty list clears it", chosen: []string{"store01"}, body: `{"storages":[]}`,
			want: 200, wantChosen: []string{}, wantAudit: `{"added":[],"removed":["store01"],"target":""}`},
		{name: "unchanged is not audited", chosen: []string{"store01"}, body: `{"storages":["store01"]}`,
			want: 200, wantChosen: []string{"store01"}},
		{name: "a target is set in the same change", chosen: []string{"store01"}, body: `{"storages":["store01","store02"],"target":"store02"}`,
			want: 200, wantChosen: []string{"store01", "store02"}, wantTarget: "store02", wantAudit: `{"added":["store02"],"removed":[],"target":"store02"}`},
		{name: "the target moves from one storage to another", chosen: []string{"store01", "store02"}, target: "store01", body: `{"storages":["store01","store02"],"target":"store02"}`,
			want: 200, wantChosen: []string{"store01", "store02"}, wantTarget: "store02", wantAudit: `{"added":[],"removed":[],"target":"store02"}`},
		{name: "a target alone is audited", chosen: []string{"store01"}, body: `{"storages":["store01"],"target":"store01"}`,
			want: 200, wantChosen: []string{"store01"}, wantTarget: "store01", wantAudit: `{"added":[],"removed":[],"target":"store01"}`},
		{name: "an empty target clears it", chosen: []string{"store01"}, target: "store01", body: `{"storages":["store01"],"target":""}`,
			want: 200, wantChosen: []string{"store01"}, wantAudit: `{"added":[],"removed":[],"target":""}`},
		{name: "no target key keeps it", chosen: []string{"store01", "store02"}, target: "store02", body: `{"storages":["store01","store02"]}`,
			want: 200, wantChosen: []string{"store01", "store02"}, wantTarget: "store02"},
		{name: "a target whose storage leaves the set goes with it", chosen: []string{"store01", "store02"}, target: "store02", body: `{"storages":["store01"]}`,
			want: 200, wantChosen: []string{"store01"}, wantAudit: `{"added":[],"removed":["store02"],"target":""}`},
		{name: "a target that is not one of the storages sent is refused, naming only itself", chosen: []string{"store01"}, target: "store01",
			body: `{"storages":["store01"],"target":"store03"}`, want: 422, wantChosen: []string{"store01"}, wantTarget: "store01", wantInError: []string{"store03"}},
		{name: "a name that is not backup-capable refuses all", chosen: []string{"store01"}, body: `{"storages":["store02","iso-only","gone"]}`,
			want: 422, wantChosen: []string{"store01"}, wantInError: []string{"iso-only", "gone"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := &backupStorageWorld{capable: []string{"store01", "store02", "store03"}, chosen: slices.Clone(tc.chosen), target: tc.target}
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
			if w.target != tc.wantTarget {
				t.Fatalf("target %q, want %q", w.target, tc.wantTarget)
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
	want := `{"items":[{"storage":"store01","type":"dir","shared":false,"chosen":false,"target":false,"missing":false},` +
		`{"storage":"store02","type":"dir","shared":false,"chosen":true,"target":false,"missing":false}],"total":2}`
	if string(raw) != want {
		t.Fatalf("got %s, want %s", raw, want)
	}
}

// A chosen storage that left the cluster is listed as missing; the PUT may keep or drop it, and a new unknown name is
// refused. It stays the target if it was one, but can't become one: Back up now would be offered on it, then refused.
func TestPortalBackupStoragesMissing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		target     string // the target before
		body       string
		want       int
		wantChosen []string
		wantTarget string
	}{
		{name: "keeps it", body: `{"storages":["store01","store09"]}`, want: 200, wantChosen: []string{"store01", "store09"}},
		{name: "drops it", body: `{"storages":["store01"]}`, want: 200, wantChosen: []string{"store01"}},
		{name: "a new unknown name is refused", body: `{"storages":["store09","store10"]}`, want: 422, wantChosen: []string{"store01", "store09"}},
		{name: "it can't become the target", body: `{"storages":["store01","store09"],"target":"store09"}`, want: 422, wantChosen: []string{"store01", "store09"}},
		{name: "it stays the target it was", target: "store09", body: `{"storages":["store01","store09"]}`, want: 200,
			wantChosen: []string{"store01", "store09"}, wantTarget: "store09"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := &backupStorageWorld{capable: []string{"store01"}, chosen: []string{"store01", "store09"}, target: tc.target}
			app := backupStorageApp(t, w)
			url := "/c/" + uuid.NewString() + "/backup-storages"
			resp, err := app.Test(httptest.NewRequest("GET", url, nil))
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if !strings.Contains(string(raw), `{"storage":"store09","type":"","shared":false,"chosen":true,"target":false,"missing":true}`) {
				t.Fatalf("GET does not list the missing storage: %s", raw)
			}
			req := httptest.NewRequest("PUT", url, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			resp, err = app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			slices.Sort(w.chosen)
			if resp.StatusCode != tc.want || !slices.Equal(w.chosen, tc.wantChosen) || w.target != tc.wantTarget {
				t.Fatalf("status %d chosen %v target %q, want %d %v %q", resp.StatusCode, w.chosen, w.target, tc.want, tc.wantChosen, tc.wantTarget)
			}
		})
	}
}
