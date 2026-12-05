package handlers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// A dry-run diff shows what Proxmox would write, secrets included. Every
// credential spelling PVE's SDN (or a local frr.conf) can put in it must be
// masked, and a clean line must pass through unchanged.
func TestMaskSDNSecrets(t *testing.T) {
	t.Parallel()
	const secret = "s3cr3tvalue"
	tests := []struct {
		name, line, want string
	}{
		{"bgp neighbor", " neighbor 192.0.2.1 password " + secret, " neighbor 192.0.2.1 password ******"},
		{"added line keeps its sign", "+ neighbor 192.0.2.1 password " + secret, "+ neighbor 192.0.2.1 password ******"},
		{"ospf key", "-ip ospf authentication-key " + secret, "-ip ospf authentication-key ******"},
		{"digest key", " ip ospf message-digest-key 1 md5 " + secret, " ip ospf message-digest-key ******"},
		{"isis domain", "+domain-password md5 " + secret, "+domain-password ******"},
		{"key string", "  key-string " + secret, "  key-string ******"},
		{"ospf6 key", " ipv6 ospf6 authentication key-id 1 hmac-sha-256 key " + secret, " ipv6 ospf6 authentication ******"},
		{"wireguard", "+PrivateKey = " + secret, "+PrivateKey ******"},
		{"preshared", "+  PresharedKey=" + secret, "+  PresharedKey ******"},
		{"tcp-ao", " neighbor 192.0.2.2 tcp-ao " + secret, " neighbor 192.0.2.2 tcp-ao ******"},
		{"key chain is not a secret", " key chain chain01", " key chain chain01"},
		{"plain line", "+ neighbor 192.0.2.1 remote-as 65000", "+ neighbor 192.0.2.1 remote-as 65000"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := maskSDNSecrets(tt.line)
			if got != tt.want {
				t.Errorf("maskSDNSecrets(%q) = %q, want %q", tt.line, got, tt.want)
			}
			if strings.Contains(got, secret) {
				t.Errorf("secret survived: %q", got)
			}
		})
	}
	multi := "--- a\n+++ b\n router bgp 65000\n+ neighbor 192.0.2.1 password " + secret + "\n"
	if got := maskSDNSecrets(multi); strings.Contains(got, secret) || !strings.HasSuffix(got, "\n") || !strings.Contains(got, "router bgp 65000") {
		t.Errorf("multi-line diff mangled: %q", got)
	}
}

// The route masks what Proxmox answers before it leaves, and words a 501 as
// the version sentence. A fake in Proxmox's shape ({"data":{...}}).
func TestSDNDryRunRoute(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		status     int
		reply      string
		wantStatus int
		wantIn     string
	}{
		{"masks the diff", 200, `{"data":{"frr-diff":" neighbor 192.0.2.1 password s3cr3tvalue"}}`,
			200, "neighbor 192.0.2.1 password ******"},
		{"501 is the version sentence", 501, `{"data":null,"message":"not implemented"}`,
			422, sdnDryRunNeeds},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.reply))
			}))
			t.Cleanup(srv.Close)
			encrypted, err := crypto.Encrypt("token-secret-value", pathParamEncKey)
			if err != nil {
				t.Fatalf("Encrypt: %v", err)
			}
			cluster := db.Cluster{ID: uuid.New(), Name: "cluster01", ApiUrl: srv.URL,
				TokenID: "user@pam!test", TokenSecretEncrypted: encrypted, IsActive: true}
			cache := proxmox.NewClientCache(pathParamCacheQueries{cluster: cluster}, pathParamEncKey, nil, nil)
			h := NewNetworkHandler(db.New(pathParamDBTX{}), pathParamEncKey, nil)
			props := compiledMirror(t, apischema.Properties{
				"cluster_id": apischema.StdOption("cluster-id"),
				"node":       apischema.StdOption("node-name"),
			})
			app := fiber.New()
			app.Use(func(c fiber.Ctx) error {
				SetProxmoxCacheLocal(c, cache)
				return c.Next()
			})
			app.Get("/api/v1/clusters/:cluster_id/sdn/dry-run", withRequestParams(t, props, []string{"cluster_id"}, h.SDNDryRun))
			resp, err := app.Test(httptest.NewRequest(fiber.MethodGet,
				"/api/v1/clusters/"+cluster.ID.String()+"/sdn/dry-run?node=pve-01", nil), fiber.TestConfig{Timeout: 0})
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != tt.wantStatus || !strings.Contains(string(body), tt.wantIn) {
				t.Errorf("got %d %s, want %d containing %q", resp.StatusCode, body, tt.wantStatus, tt.wantIn)
			}
			if strings.Contains(string(body), "s3cr3tvalue") {
				t.Errorf("secret in response: %s", body)
			}
		})
	}
}
