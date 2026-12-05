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
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// TestSDNSubnetCreateSendsSubnetForAnEmptyType drives the real CreateSDNSubnet
// against a stand-in Proxmox that records the form it was sent.
//
// Before the registry, the handler substituted "subnet" for an EMPTY type as
// well as an absent one. The declaration's Default now covers the absent
// case, but a Default never applies to a key the caller sent, so an explicit
// "" has to be substituted by the handler — or it reaches the form builder,
// which drops an empty value, and Proxmox refuses the create for a missing
// type it has no default for.
func TestSDNSubnetCreateSendsSubnetForAnEmptyType(t *testing.T) {
	var mu sync.Mutex
	var sent []url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		form, _ := url.ParseQuery(string(body))
		// The create's own form; the listing the handler reads afterwards for
		// the subnet's id (sdnSubnetKey) is not what this case is about.
		if r.Method == http.MethodPost {
			mu.Lock()
			sent = append(sent, form)
			mu.Unlock()
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":null}`))
	}))
	t.Cleanup(srv.Close)

	clusterID := uuid.New()
	encrypted, err := crypto.Encrypt("token-secret-value", pathParamEncKey)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	cache := proxmox.NewClientCache(pathParamCacheQueries{cluster: db.Cluster{
		ID:                   clusterID,
		Name:                 "cluster01",
		ApiUrl:               srv.URL,
		TokenID:              "user@pam!test",
		TokenSecretEncrypted: encrypted,
		IsActive:             true,
	}}, pathParamEncKey, nil, nil)

	// A mirror of the POST .../sdn/vnets/:vnet/subnets declaration's parts
	// this case sends; the type property is the declaration's own shape —
	// optional, Default "subnet", no MinLength.
	mirror := compiledMirror(t, apischema.Properties{
		"cluster_id": {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
		"vnet":       {Type: apischema.String, Source: apischema.SourcePath},
		"subnet":     {Type: apischema.String, Format: "cidr"},
		"type":       {Type: apischema.String, Optional: true, MaxLength: apischema.Ptr(32), Default: "subnet"},
		// Read by sdnSubnetSettingsFromParams; declared so the handler can
		// read them, and never sent.
		"gateway":         {Type: apischema.String, Optional: true},
		"snat":            {Type: apischema.Integer, Optional: true},
		"dhcp-range":      {Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}},
		"dhcp-dns-server": {Type: apischema.String, Optional: true},
		"dnszoneprefix":   {Type: apischema.String, Optional: true},
		"lock-token":      {Type: apischema.String, Optional: true},
	})
	handler := NewNetworkHandler(db.New(pathParamDBTX{}), pathParamEncKey, nil)
	app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler})
	app.Use(func(c fiber.Ctx) error {
		SetProxmoxCacheLocal(c, cache)
		return c.Next()
	})
	app.Post("/clusters/:cluster_id/sdn/vnets/:vnet/subnets",
		withRequestParams(t, mirror, []string{"cluster_id", "vnet"}, handler.CreateSDNSubnet))

	for _, tt := range []struct {
		name string
		body string
	}{
		{"omitted", `{"subnet":"192.0.2.0/24"}`},
		{"empty", `{"subnet":"192.0.2.0/24","type":""}`},
		{"explicit", `{"subnet":"192.0.2.0/24","type":"subnet"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mu.Lock()
			sent = nil
			mu.Unlock()

			req := httptest.NewRequest(http.MethodPost,
				"/clusters/"+clusterID.String()+"/sdn/vnets/vnet01/subnets", strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusCreated {
				body, _ := io.ReadAll(resp.Body)
				t.Fatalf("status = %d (body: %s), want 201", resp.StatusCode, body)
			}

			mu.Lock()
			defer mu.Unlock()
			if len(sent) != 1 {
				t.Fatalf("Proxmox was sent %d requests, want 1", len(sent))
			}
			if got := sent[0].Get("type"); got != "subnet" {
				t.Errorf("Proxmox was sent type=%q, want \"subnet\"", got)
			}
		})
	}
}

// sdnSubnetKey files a create under the id Proxmox derived (zone, then the CIDR
// dashed) because update and delete address the subnet by it. The listing is the
// only place that id is reported, so a listing that cannot say leaves the CIDR.
func TestSDNSubnetKey(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"the entry ending in the dashed CIDR", http.StatusOK,
			`{"data":[{"subnet":"zone01-198.51.100.0-24"},{"subnet":"zone01-192.0.2.0-24"}]}`, "zone01-192.0.2.0-24"},
		{"no entry for it yet", http.StatusOK, `{"data":[{"subnet":"zone01-198.51.100.0-24"}]}`, "192.0.2.0/24"},
		{"listing refused", http.StatusInternalServerError, `{"data":null}`, "192.0.2.0/24"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			t.Cleanup(srv.Close)
			client, err := proxmox.NewClient(proxmox.ClientConfig{
				BaseURL: srv.URL, TokenID: "user@pam!test", TokenSecret: "secret-token-value",
			})
			if err != nil {
				t.Fatalf("NewClient: %v", err)
			}
			if got := sdnSubnetKey(context.Background(), client, "vnet01", "192.0.2.0/24"); got != tt.want {
				t.Errorf("sdnSubnetKey = %q, want %q", got, tt.want)
			}
		})
	}
}

// A listing that never answers must not hold the audit row back: the key falls
// back to the CIDR as sent once the bound is up.
func TestSDNSubnetKeyIsBounded(t *testing.T) {
	t.Parallel()
	hang := func(ctx context.Context, _ string) ([]proxmox.SDNSubnet, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(10 * time.Second): // the valve: an unbounded call answers wrongly instead of hanging
			return []proxmox.SDNSubnet{{Subnet: "zone01-192.0.2.0-24"}}, nil
		}
	}
	if got := sdnSubnetKeyWithin(context.Background(), 50*time.Millisecond, hang, "vnet01", "192.0.2.0/24"); got != "192.0.2.0/24" {
		t.Errorf("sdnSubnetKeyWithin = %q, want the CIDR as sent", got)
	}
}

// SDN apply-impact reports each non-offline node's staged diff, and a node it could
// not read as an error — never as clean. "unknown" nodes are asked; offline ones are not.
func TestSDNApplyImpact(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/nodes/pve-01/"):
			_, _ = w.Write([]byte(`{"data":[],"changes":"--- a\n+++ b\n"}`))
		case strings.Contains(r.URL.Path, "/nodes/pve-02/"):
			w.WriteHeader(http.StatusInternalServerError)
		case strings.Contains(r.URL.Path, "/nodes/pve-04/"):
			_, _ = w.Write([]byte(`{"data":[]}`))
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)

	clusterID := uuid.New()
	encrypted, err := crypto.Encrypt("token-secret-value", pathParamEncKey)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	cache := proxmox.NewClientCache(pathParamCacheQueries{cluster: db.Cluster{
		ID: clusterID, Name: "cluster01", ApiUrl: srv.URL, TokenID: "user@pam!test",
		TokenSecretEncrypted: encrypted, IsActive: true,
	}}, pathParamEncKey, nil, nil)
	node := func(name, status string) db.Node {
		return db.Node{ID: uuid.New(), ClusterID: clusterID, Name: name, Status: status}
	}
	handler := NewNetworkHandler(db.New(pathParamDBTX{
		node:  node("pve-01", "online"),
		extra: []db.Node{node("pve-02", "online"), node("pve-03", "offline"), node("pve-04", "unknown")},
	}), pathParamEncKey, nil)
	app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler})
	app.Use(func(c fiber.Ctx) error {
		SetProxmoxCacheLocal(c, cache)
		return c.Next()
	})
	mirror := compiledMirror(t, apischema.Properties{
		"cluster_id": {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
	})
	app.Get("/clusters/:cluster_id/sdn/apply-impact",
		withRequestParams(t, mirror, []string{"cluster_id"}, handler.SDNApplyImpact))

	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/clusters/"+clusterID.String()+"/sdn/apply-impact", nil))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var got struct {
		Nodes []sdnApplyImpactNode `json:"nodes"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&got) != nil {
		t.Fatalf("status = %d, want 200 with a JSON body", resp.StatusCode)
	}
	if len(got.Nodes) != 3 {
		t.Fatalf("nodes = %+v, want the three that are not offline", got.Nodes)
	}
	if n := got.Nodes[0]; n.Node != "pve-01" || !n.Pending || n.Diff == "" || n.Error != "" {
		t.Errorf("pve-01 = %+v, want pending with its diff", n)
	}
	if n := got.Nodes[1]; n.Node != "pve-02" || n.Pending || n.Error == "" {
		t.Errorf("pve-02 = %+v, want an error and not pending", n)
	}
	if n := got.Nodes[2]; n.Node != "pve-04" || n.Pending || n.Error != "" {
		t.Errorf("pve-04 = %+v, want clean", n)
	}
}
