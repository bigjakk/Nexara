package handlers

import (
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

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

const (
	pluginRawDigest = "0123456789abcdef0123456789abcdef01234567"
	pluginSecret    = "CF_Token=s3cr3t-value"
)

// pluginHarness is a real ACMEHandler over a fake Proxmox holding one dns plugin
// "plugin01" (api cf, credentials stored) in the shape GET /cluster/acme/plugins/{id} sends.
type pluginHarness struct {
	app       *fiber.App
	clusterID uuid.UUID
	dbtx      *captureDBTX
	mu        sync.Mutex
	digest    string
	puts      []url.Values
}

func newPluginHarness(t *testing.T) *pluginHarness {
	t.Helper()
	return newPluginHarnessRole(t, "admin")
}

func newPluginHarnessRole(t *testing.T, role string) *pluginHarness {
	t.Helper()
	h := &pluginHarness{clusterID: uuid.New(), dbtx: &captureDBTX{}, digest: pluginRawDigest}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPut {
			_ = r.ParseForm()
			h.puts = append(h.puts, r.PostForm)
			_, _ = w.Write([]byte(`{"data":null}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
			"plugin": "plugin01", "type": "dns", "api": "cf", "data": "Q0ZfVG9rZW49czNjcjN0LXZhbHVl",
			"validation-delay": 30, "digest": h.digest,
		}})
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
		c.Locals("rbac_engine", permissionEngine(&stubEngine{role: role}))
		return c.Next()
	})
	handler := NewACMEHandler(db.New(h.dbtx), pathParamEncKey, nil)
	str := func(n int) apischema.Property {
		return apischema.Property{Type: apischema.String, Optional: true, MaxLength: apischema.Ptr(n)}
	}
	mirror := compiledMirror(t, apischema.Properties{
		"cluster_id": apischema.StdOption("cluster-id"), "plugin_id": {Type: apischema.String},
		"api": str(64), "data": str(16384), "nodes": str(256), "digest": str(128),
		"validation-delay": {Type: apischema.Integer, Optional: true},
		"disable":          {Type: apischema.Boolean, Optional: true},
		"delete":           {Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}},
	})
	path := "/api/v1/clusters/:cluster_id/acme/plugins/:plugin_id"
	h.app.Get(path, withRequestParams(t, mirror, []string{"cluster_id", "plugin_id"}, handler.GetPlugin))
	h.app.Put(path, withRequestParams(t, mirror, []string{"cluster_id", "plugin_id"}, handler.UpdatePlugin))
	return h
}

func (h *pluginHarness) do(t *testing.T, method, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, "/api/v1/clusters/"+h.clusterID.String()+"/acme/plugins/plugin01", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.app.Test(req)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

// readToken is the save token a GET hands out, and fails if the read leaks anything.
func (h *pluginHarness) readToken(t *testing.T) string {
	t.Helper()
	status, body := h.do(t, http.MethodGet, "")
	if status != 200 {
		t.Fatalf("GET plugin = %d %s", status, body)
	}
	var view struct {
		Digest  string `json:"digest"`
		HasData bool   `json:"has_data"`
		Data    string `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &view); err != nil {
		t.Fatalf("GET body: %v", err)
	}
	if !view.HasData || view.Data != "" || strings.Contains(body, pluginRawDigest) ||
		strings.Contains(body, "Q0ZfVG9rZW4") || strings.Contains(body, pluginSecret) {
		t.Fatalf("GET plugin must say has_data and carry neither the data nor Proxmox's digest: %s", body)
	}
	return view.Digest
}

// A viewer reads the plugin without a save token: it would show credential rotations.
func TestACMEPluginReadGivesViewersNoToken(t *testing.T) {
	t.Parallel()
	h := newPluginHarnessRole(t, "viewer")
	status, body := h.do(t, http.MethodGet, "")
	if status != 200 || strings.Contains(body, `"digest"`) || !strings.Contains(body, `"has_data":true`) {
		t.Fatalf("viewer GET = %d %s, want has_data and no digest", status, body)
	}
}

// The credential gate, the save token and the pin to the gate's read, on the real
// handler: an edit that moves the stored DNS credentials is refused and audited; one
// that does not is written with the digest of the read the checks used.
func TestACMEPluginUpdateGate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		body       string // %T is the token read before the edit
		staleToken bool
		wantStatus int
		wantAudit  string
		wantForm   map[string]string // keys that must be in the PUT form
		noKeys     []string
	}{
		{"delay edit pinned, no data sent", `{"validation-delay":60,"digest":"%T"}`, false, 200, "updated",
			map[string]string{"validation-delay": "60", "digest": pluginRawDigest}, []string{"data", "api"}},
		{"stale token", `{"validation-delay":60,"digest":"%T"}`, true, 409, "", nil, nil},
		{"provider change without data", `{"api":"other","digest":"%T"}`, false, 400, "credential_redirect_refused", nil, nil},
		{"provider cleared without data", `{"delete":["api"]}`, false, 400, "credential_redirect_refused", nil, nil},
		{"provider change with data", `{"api":"other","data":"K=v","digest":"%T"}`, false, 200, "updated",
			map[string]string{"api": "other", "digest": pluginRawDigest}, nil},
		{"same provider without data", `{"api":"cf"}`, false, 200, "updated",
			map[string]string{"api": "cf", "digest": pluginRawDigest}, []string{"data"}},
		{"key sent and deleted", `{"validation-delay":60,"delete":["validation-delay"]}`, false, 400, "", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPluginHarness(t)
			token := h.readToken(t)
			if tt.staleToken {
				h.mu.Lock()
				h.digest = "fedcba9876543210fedcba9876543210fedcba98" // the file moved after the read
				h.mu.Unlock()
			}
			status, body := h.do(t, http.MethodPut, strings.ReplaceAll(tt.body, "%T", token))
			if status != tt.wantStatus {
				t.Fatalf("PUT = %d %s, want %d", status, body, tt.wantStatus)
			}
			if strings.Contains(body, pluginRawDigest) || strings.Contains(body, pluginSecret) {
				t.Errorf("the answer leaks a digest or the data: %s", body)
			}
			rows := h.dbtx.auditInserts(t)
			if tt.wantAudit == "" {
				if len(rows) != 0 {
					t.Errorf("a refused request wrote %d audit rows, want 0", len(rows))
				}
			} else if len(rows) != 1 || rows[0].Action != tt.wantAudit {
				t.Fatalf("audit rows = %+v, want one %q", rows, tt.wantAudit)
			} else if strings.Contains(string(rows[0].Details), "K=v") || strings.Contains(string(rows[0].Details), "other") {
				t.Errorf("audit details hold a value: %s", rows[0].Details)
			}
			if tt.wantStatus != 200 {
				if len(h.puts) != 0 {
					t.Fatalf("a refused edit reached Proxmox: %v", h.puts)
				}
				return
			}
			if len(h.puts) != 1 {
				t.Fatalf("Proxmox saw %d PUTs, want 1", len(h.puts))
			}
			for k, v := range tt.wantForm {
				if got := h.puts[0].Get(k); got != v {
					t.Errorf("PUT %s = %q, want %q", k, got, v)
				}
			}
			for _, k := range tt.noKeys {
				if _, ok := h.puts[0][k]; ok {
					t.Errorf("PUT carries %s, which the edit did not set", k)
				}
			}
		})
	}
}
