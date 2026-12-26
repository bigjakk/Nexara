package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/castore"
	"github.com/bigjakk/nexara/internal/castore/castoretest"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// trustedCARouteCount is how many endpoints registerTrustedCAEndpoints declares.
const trustedCARouteCount = 3

// trustedCARoutesOutsideTheClusterCheckShape records why none of the routes is a cluster's.
var trustedCARoutesOutsideTheClusterCheckShape = map[string]string{
	"GET /api/v1/trusted-cas":        "global: a CA is trusted for every connection of the install",
	"POST /api/v1/trusted-cas":       "global: a CA is trusted for every connection of the install",
	"DELETE /api/v1/trusted-cas/:id": "global: a CA is trusted for every connection of the install",
}

// trustedCADB is the table behind the routes; internal/db runs the SQL itself.
type trustedCADB struct {
	rows   []db.TrustedCaCertificate
	audits []string
}

func (d *trustedCADB) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if stmtName(sql) != "InsertAuditLog" {
		return pgconn.CommandTag{}, fmt.Errorf("unexpected Exec %s", stmtName(sql))
	}
	d.audits = append(d.audits, args[4].(string))
	return pgconn.NewCommandTag("INSERT 0 1"), nil
}

func (d *trustedCADB) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	out := &metricRows{}
	switch stmtName(sql) {
	case "AddTrustedCAs":
		for i, pem := range args[0].([]string) {
			print := args[1].([]string)[i]
			if slices.ContainsFunc(d.rows, func(r db.TrustedCaCertificate) bool { return r.Fingerprint == print }) {
				continue
			}
			row := db.TrustedCaCertificate{ID: uuid.New(), CertificatePem: pem, Fingerprint: print, CreatedAt: time.Now()}
			d.rows = append(d.rows, row)
			out.rows = append(out.rows, row)
		}
	case "ListTrustedCAs":
		for _, r := range d.rows {
			out.rows = append(out.rows, r)
		}
	case "ListTrustedCAPEMs":
		for _, r := range d.rows {
			out.rows = append(out.rows, r.CertificatePem)
		}
	default:
		return nil, fmt.Errorf("unexpected Query %s", stmtName(sql))
	}
	return out, nil
}

func (d *trustedCADB) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	i := slices.IndexFunc(d.rows, func(r db.TrustedCaCertificate) bool { return r.ID == args[0] })
	if stmtName(sql) != "DeleteTrustedCA" || i < 0 {
		return failedRow{pgx.ErrNoRows}
	}
	row := d.rows[i]
	d.rows = slices.Delete(d.rows, i, i+1)
	return structRow{row}
}

// An import is trusted when it answers, and a removal is not: the administrator tests the
// connection next. Not parallel: the trusted CAs are the process's.
func TestTrustedCAs_AChangeIsInUseWhenItAnswers(t *testing.T) {
	t.Cleanup(func() { castore.Set(nil) })
	fake := &trustedCADB{}
	h := handlers.NewTrustedCAHandler(db.New(fake), nil)
	const list, one = pathPrefix + "trusted-cas", pathPrefix + "trusted-cas/:id"
	routes := []realRoute{{fiber.MethodGet, list, h.List}, {fiber.MethodPost, list, h.Import}, {fiber.MethodDelete, one, h.Delete}}
	app := mountReal(t, stubAuth(grantsOf("manage:settings", "manage:user")), routes...)
	branding := mountReal(t, stubAuth(grantsOf("manage:settings")), routes...)
	if status, _, body := sendFull(t, branding, sweepHTTP(http.MethodGet, sweepRequest{target: list})); status != http.StatusForbidden {
		t.Errorf("without manage:user: %d %s, want 403", status, body)
	}
	root := castoretest.New(t, "root01", nil, time.Hour)
	leaf := castoretest.New(t, "dc01", root, time.Hour, "dc01.example.com")

	var got struct {
		Items []struct {
			ID, Name string
			IsCA     bool `json:"is_ca"`
		}
		AlreadyTrusted int `json:"already_trusted"`
	}
	call := func(method, target, pem string, want int, trusted bool) {
		t.Helper()
		req := sweepRequest{target: target}
		if pem != "" {
			req.body, _ = json.Marshal(map[string]string{"certificates": pem})
		}
		status, _, body := sendFull(t, app, sweepHTTP(method, req))
		got.Items, got.AlreadyTrusted = nil, 0
		_ = json.Unmarshal(body, &got)
		if status != want || (castore.Roots() != nil) != trusted {
			t.Fatalf("%s %s: %d %s, imported CAs in use %t; want %d, %t", method, target, status, body, castore.Roots() != nil, want, trusted)
		}
	}
	call(http.MethodPost, list, root.PEM()+leaf.PEM(), http.StatusBadRequest, false) // all or nothing
	call(http.MethodPost, list, root.PEM(), http.StatusCreated, true)
	call(http.MethodPost, list, root.PEM(), http.StatusOK, true)
	if len(got.Items) != 0 || got.AlreadyTrusted != 1 {
		t.Errorf("a second import answered %+v, want one already trusted", got)
	}
	call(http.MethodGet, list, "", http.StatusOK, true)
	if len(got.Items) != 1 || got.Items[0].Name != "root01" || !got.Items[0].IsCA {
		t.Fatalf("the list is %+v, want the one CA", got.Items)
	}
	id := got.Items[0].ID
	call(http.MethodDelete, list+"/"+id, "", http.StatusNoContent, false)
	call(http.MethodDelete, list+"/"+id, "", http.StatusNotFound, false)
	if want := []string{"trusted_ca_imported", "trusted_ca_removed"}; !slices.Equal(fake.audits, want) {
		t.Errorf("audited %v, want %v", fake.audits, want)
	}
}
