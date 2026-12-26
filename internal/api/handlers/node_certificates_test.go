package handlers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

const (
	certKeyBody  = "MIIBVQIBADANBgkqhkiG9w0BAQEFAASC"
	certPrivateK = "-----BEGIN PRIVATE KEY-----\n" + certKeyBody + "\n-----END PRIVATE KEY-----\n"
	certChain    = "-----BEGIN CERTIFICATE-----\nMIIDdzCCAl+gAwIBAgIUexample\n-----END CERTIFICATE-----\n"
)

// certDBTX is captureDBTX that also answers the two reads the pin answer makes.
type certDBTX struct {
	*captureDBTX
	cluster db.Cluster
	members []db.ListNodeEndpointsRow
}

func (d certDBTX) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if strings.Contains(sql, "name: GetCluster ") {
		rows := &structRows{rows: []any{d.cluster}}
		rows.Next()
		return rows
	}
	return d.captureDBTX.QueryRow(ctx, sql, args...)
}

func (d certDBTX) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if strings.Contains(sql, "FROM nodes") {
		return &endpointRows{rows: d.members}, nil
	}
	return d.captureDBTX.Query(ctx, sql, args...)
}

type endpointRows struct {
	rows []db.ListNodeEndpointsRow
	i    int
}

func (r *endpointRows) Next() bool { r.i++; return r.i <= len(r.rows) }
func (r *endpointRows) Scan(dest ...any) error {
	m := r.rows[r.i-1]
	*(dest[0].(*string)), *(dest[1].(*string)), *(dest[2].(*string)), *(dest[3].(*string)) =
		m.Name, m.Address, m.SslFingerprint, m.Status
	return nil
}
func (*endpointRows) Err() error                                   { return nil }
func (*endpointRows) Close()                                       {}
func (*endpointRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (*endpointRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (*endpointRows) Values() ([]any, error)                       { return nil, nil }
func (*endpointRows) RawValues() [][]byte                          { return nil }
func (*endpointRows) TypeMap() *pgtype.Map                         { return nil }
func (*endpointRows) Conn() *pgx.Conn                              { return nil }

type certHarness struct {
	app       *fiber.App
	clusterID uuid.UUID
	dbtx      *captureDBTX
	cluster   db.Cluster
	members   []db.ListNodeEndpointsRow
	mu        sync.Mutex
	forms     []url.Values
	queries   []string
}

// newCertHarness is a real ACMEHandler over a fake Proxmox answering the custom-certificate
// routes in pve-certificate-info's shape; a chain containing REFUSE is refused with the key in the text.
func newCertHarness(t *testing.T) *certHarness {
	t.Helper()
	return newCertHarnessFor(t, "https://192.0.2.11:8006", "AA:BB", []db.ListNodeEndpointsRow{
		{Name: "pve-01", Address: "192.0.2.11", SslFingerprint: "AA:BB"},
	})
}

func newCertHarnessFor(t *testing.T, apiURL, pin string, members []db.ListNodeEndpointsRow) *certHarness {
	t.Helper()
	h := &certHarness{clusterID: uuid.New(), dbtx: &captureDBTX{}, cluster: db.Cluster{ApiUrl: apiURL, TlsFingerprint: pin}, members: members}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		_ = r.ParseForm()
		h.forms = append(h.forms, r.PostForm)
		h.queries = append(h.queries, r.Method+" "+r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.PostForm.Get("certificates"), "REFUSE") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"errors":{"key":"cannot parse ` + strings.ReplaceAll(certPrivateK, "\n", `\n`) + `"}}`))
			return
		}
		if r.Method == http.MethodDelete {
			_, _ = w.Write([]byte(`{"data":null}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"filename":"pveproxy-ssl.pem","fingerprint":"AA:BB:CC","subject":"CN=pve-01.example.com","san":["pve-01.example.com"]}}`))
	}))
	t.Cleanup(srv.Close)

	encrypted, err := crypto.Encrypt("token-secret-value", pathParamEncKey)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	cache := proxmox.NewClientCache(pathParamCacheQueries{cluster: db.Cluster{
		ID: h.clusterID, Name: "cluster01", ApiUrl: srv.URL, TokenID: "user@pam!test",
		TokenSecretEncrypted: encrypted, IsActive: true,
	}}, pathParamEncKey, nil, nil)

	h.app = fiber.New()
	h.app.Use(func(c fiber.Ctx) error {
		SetProxmoxCacheLocal(c, cache)
		c.Locals("user_id", uuid.New())
		return c.Next()
	})
	handler := NewACMEHandler(db.New(certDBTX{captureDBTX: h.dbtx, cluster: h.cluster, members: h.members}), pathParamEncKey, nil)
	str := func(n int) apischema.Property {
		return apischema.Property{Type: apischema.String, Optional: true, MaxLength: apischema.Ptr(n)}
	}
	flag := apischema.Property{Type: apischema.Boolean, Optional: true}
	mirror := compiledMirror(t, apischema.Properties{
		"cluster_id": apischema.StdOption("cluster-id"), "node": apischema.StdOption("node-name"),
		"certificates": str(1 << 20), "key": str(1 << 20), "force": flag, "restart": flag,
	})
	path := "/api/v1/clusters/:cluster_id/nodes/:node/certificates/custom"
	h.app.Post(path, withRequestParams(t, mirror, []string{"cluster_id", "node"}, handler.UploadNodeCustomCertificate))
	h.app.Delete(path, withRequestParams(t, mirror, []string{"cluster_id", "node"}, handler.DeleteNodeCustomCertificate))
	return h
}

func (h *certHarness) do(t *testing.T, method, query, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, "/api/v1/clusters/"+h.clusterID.String()+"/nodes/pve-01/certificates/custom"+query, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.app.Test(req)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

// The private key reaches Proxmox and nothing else: not the audit row, the answer, or a refusal.
func TestCustomCertificateKeyIsWriteOnly(t *testing.T) {
	t.Parallel()
	body := func(chain string) string {
		b, _ := json.Marshal(map[string]any{"certificates": chain, "key": certPrivateK, "force": true, "restart": true})
		return string(b)
	}
	h := newCertHarness(t)
	status, out := h.do(t, http.MethodPost, "", body(certChain))
	if status != 200 || !strings.Contains(out, `"fingerprint":"AA:BB:CC"`) || !strings.Contains(out, `"affects_pin":"yes"`) || !strings.Contains(out, `"affects_failover":true`) {
		t.Fatalf("upload = %d %s", status, out)
	}
	if got := h.forms[0]; got.Get("key") != certPrivateK || got.Get("force") != "1" || got.Get("restart") != "1" {
		t.Errorf("Proxmox saw %v", got)
	}
	rows := h.dbtx.auditInserts(t)
	if len(rows) != 1 || rows[0].Action != "custom_uploaded" {
		t.Fatalf("audit rows = %+v, want one custom_uploaded", rows)
	}
	if d := string(rows[0].Details); strings.Contains(d, certKeyBody) || strings.Contains(d, "CERTIFICATE") ||
		!strings.Contains(d, "AA:BB:CC") || !strings.Contains(d, `"key_supplied":true`) {
		t.Errorf("audit details = %s, want the fingerprint and neither key nor chain", d)
	}
	if strings.Contains(out, certKeyBody) {
		t.Errorf("answer carries the key: %s", out)
	}

	h = newCertHarness(t)
	status, out = h.do(t, http.MethodPost, "", body("REFUSE"))
	if status == 200 || strings.Contains(out, certKeyBody) {
		t.Errorf("refusal = %d %s, want an error without the key", status, out)
	}
	if rows := h.dbtx.auditInserts(t); len(rows) != 0 {
		t.Errorf("a refused upload wrote %d audit rows", len(rows))
	}
}

// The answer's pin field is the handler's own read of api_url and the members: a hard-wired value fails a row.
func TestCustomCertificateAnswerNamesThePin(t *testing.T) {
	t.Parallel()
	two := []db.ListNodeEndpointsRow{
		{Name: "pve-01", Address: "192.0.2.11", SslFingerprint: "AA:BB"},
		{Name: "pve-02", Address: "192.0.2.12", SslFingerprint: "CC:DD"},
	}
	for _, tt := range []struct{ apiURL, pin, want string }{
		{"https://192.0.2.11:8006", "AA:BB", "yes"},
		{"https://192.0.2.12:8006", "AA:BB", "no"},
		{"https://pve.example.com:8006", "AA:BB", "may"},
		// Not pinned: a trusted CA decides, but another member's certificate still does not matter.
		{"https://192.0.2.11:8006", "", "ca"},
		{"https://192.0.2.12:8006", "", "no"},
	} {
		h := newCertHarnessFor(t, tt.apiURL, tt.pin, two)
		status, out := h.do(t, http.MethodDelete, "", "")
		if status != 200 || !strings.Contains(out, `"affects_pin":"`+tt.want+`"`) {
			t.Errorf("api_url %s pinned %q: %d %s, want affects_pin %s", tt.apiURL, tt.pin, status, out, tt.want)
		}
	}
}

func TestCustomCertificateDeleteRestartsOnlyWhenAsked(t *testing.T) {
	t.Parallel()
	for query, want := range map[string]string{"": "DELETE ", "?restart=true": "DELETE restart=1"} {
		h := newCertHarness(t)
		if status, out := h.do(t, http.MethodDelete, query, ""); status != 200 {
			t.Fatalf("delete %q = %d %s", query, status, out)
		}
		if h.queries[0] != want {
			t.Errorf("delete %q reached Proxmox as %q, want %q", query, h.queries[0], want)
		}
		if rows := h.dbtx.auditInserts(t); len(rows) != 1 || rows[0].Action != "custom_deleted" {
			t.Errorf("audit rows = %+v", rows)
		}
	}
}

// nodePinImpact answers yes only for the node api_url names, no only for another member's
// direct address, and may for everything it cannot tell.
func TestNodePinImpact(t *testing.T) {
	t.Parallel()
	members := []db.ListNodeEndpointsRow{
		{Name: "pve-01", Address: "192.0.2.11", SslFingerprint: "AA:BB"},
		{Name: "pve-02", Address: "192.0.2.12", SslFingerprint: ""},
	}
	for _, tc := range []struct {
		name, apiURL, node, wantPin string
		wantFailover                bool
		members                     []db.ListNodeEndpointsRow
	}{
		{"the node api_url names", "https://192.0.2.11:8006", "pve-01", pinYes, true, members},
		{"another member's direct address", "https://192.0.2.12:8006", "pve-01", pinNo, true, members},
		{"a host name", "https://pve.example.com:8006", "pve-01", pinMay, true, members},
		{"a proxy port", "https://192.0.2.11", "pve-01", pinMay, true, members},
		{"an address not yet learned", "https://192.0.2.11:8006", "pve-01", pinMay, false, nil},
		{"a member with no fingerprint", "https://192.0.2.11:8006", "pve-02", pinNo, false, members},
	} {
		pin, failover := nodePinImpact(tc.apiURL, tc.node, tc.members)
		if pin != tc.wantPin || failover != tc.wantFailover {
			t.Errorf("%s: got %s/%v, want %s/%v", tc.name, pin, failover, tc.wantPin, tc.wantFailover)
		}
	}
}
