package proxmox

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// newTestServer creates a test HTTP server with the given route handlers.
func newTestServer(t *testing.T, routes map[string]http.HandlerFunc) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	for pattern, handler := range routes {
		mux.HandleFunc(pattern, handler)
	}
	return httptest.NewServer(mux)
}

// newTestClient creates a Client pointing at the given test server URL.
func newTestClient(t *testing.T, serverURL string) *Client {
	t.Helper()
	c, err := NewClient(ClientConfig{
		BaseURL:     serverURL,
		TokenID:     "user@pam!test",
		TokenSecret: "secret-token-value",
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c
}

// jsonResponse wraps data in a Proxmox API envelope and writes it.
func jsonResponse(w http.ResponseWriter, data interface{}) {
	raw, _ := json.Marshal(data)
	resp := map[string]json.RawMessage{"data": raw}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// --- Constructor validation ---

func TestNewClient_MissingBaseURL(t *testing.T) {
	_, err := NewClient(ClientConfig{
		TokenID:     "user@pam!test",
		TokenSecret: "secret",
	})
	if err == nil {
		t.Fatal("expected error for missing BaseURL")
	}
}

func TestNewClient_MissingTokenID(t *testing.T) {
	_, err := NewClient(ClientConfig{
		BaseURL:     "https://pve.example.com:8006",
		TokenSecret: "secret",
	})
	if err == nil {
		t.Fatal("expected error for missing TokenID")
	}
}

func TestNewClient_MissingTokenSecret(t *testing.T) {
	_, err := NewClient(ClientConfig{
		BaseURL: "https://pve.example.com:8006",
		TokenID: "user@pam!test",
	})
	if err == nil {
		t.Fatal("expected error for missing TokenSecret")
	}
}

func TestNewClient_TrailingSlashNormalized(t *testing.T) {
	c, err := NewClient(ClientConfig{
		BaseURL:     "https://pve.example.com:8006/",
		TokenID:     "user@pam!test",
		TokenSecret: "secret",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.HasSuffix(c.baseURL, "/") {
		t.Errorf("baseURL should not have trailing slash, got %q", c.baseURL)
	}
}

// --- Auth header ---

func TestAuthHeaderFormat(t *testing.T) {
	var gotAuth string
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			jsonResponse(w, []NodeListEntry{})
		},
	})
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	_, _ = c.GetNodes(context.Background())

	expected := "PVEAPIToken=user@pam!test=secret-token-value"
	if gotAuth != expected {
		t.Errorf("auth header = %q, want %q", gotAuth, expected)
	}
}

// --- GetNodes ---

func TestGetNodes(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []NodeListEntry{
				{Node: "pve1", Status: "online", CPU: 0.15, MaxCPU: 8, Mem: 4294967296, MaxMem: 17179869184, Uptime: 86400},
				{Node: "pve2", Status: "online", CPU: 0.45, MaxCPU: 16, Mem: 8589934592, MaxMem: 34359738368, Uptime: 172800},
			})
		},
	})
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	nodes, err := c.GetNodes(context.Background())
	if err != nil {
		t.Fatalf("GetNodes: %v", err)
	}
	if len(nodes) != 2 {
		t.Fatalf("got %d nodes, want 2", len(nodes))
	}
	if nodes[0].Node != "pve1" {
		t.Errorf("nodes[0].Node = %q, want %q", nodes[0].Node, "pve1")
	}
	if nodes[1].MaxCPU != 16 {
		t.Errorf("nodes[1].MaxCPU = %d, want 16", nodes[1].MaxCPU)
	}
}

// --- GetNodeStatus ---

// nodeStatusAnswer is GET /nodes/{node}/status as pve-manager PVE/API2/Nodes.pm
// builds it: cores is every socket's cores together (ProcFSTools.pm
// read_cpuinfo), there is no threads, and secureboot is 1 or 0.
const nodeStatusAnswer = `{"uptime":86400,"idle":1987654,"loadavg":["0.25","0.30","0.35"],
"kversion":"Linux 6.8.12-4-pve #1 SMP PREEMPT_DYNAMIC PMX 6.8.12-4 (2024-11-06T15:04Z)",
"current-kernel":{"sysname":"Linux","release":"6.8.12-4-pve",
"version":"#1 SMP PREEMPT_DYNAMIC PMX 6.8.12-4 (2024-11-06T15:04Z)","machine":"x86_64"},
"boot-info":{"mode":"efi","secureboot":1},
"cpuinfo":{"user_hz":100,"vendor":"GenuineIntel","family":"6","model":"Example CPU","mhz":"2400.000",
"cpus":48,"sockets":2,"cores":24,"flags":"fpu vmx","hvm":1},
"cpu":0.12,"wait":0.01,
"memory":{"free":12884901888,"total":17179869184,"available":13958643712,"used":3221225472},
"ksm":{"shared":1073741824},"swap":{"free":8589934592,"total":8589934592,"used":0},
"pveversion":"pve-manager/9.3.1/0123abcd",
"rootfs":{"total":107374182400,"avail":80530636800,"used":21474836480,"free":85899345920}}`

func TestGetNodeStatus(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes/pve1/status": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, json.RawMessage(nodeStatusAnswer))
		},
	})
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	status, err := c.GetNodeStatus(context.Background(), "pve1")
	if err != nil {
		t.Fatalf("GetNodeStatus: %v", err)
	}
	if status.CPUInfo.Cores != 24 || status.CPUInfo.CPUs != 48 || status.CPUInfo.ThreadsPerCore() != 2 {
		t.Errorf("cpuinfo = %+v, threads per core %d; want 24 cores, 48 cpus, 2", status.CPUInfo,
			status.CPUInfo.ThreadsPerCore())
	}
	if b := status.BootInfo; b == nil || b.Mode != "efi" || !bool(b.SecureBoot) {
		t.Errorf("boot-info = %+v, want efi with Secure Boot", b)
	}
	if k := status.CurrentKernel; k == nil || k.Release != "6.8.12-4-pve" || k.Machine != "x86_64" {
		t.Errorf("current-kernel = %+v", k)
	}
	if status.KSM == nil || status.KSM.Shared != 1073741824 || status.Memory.Available != 13958643712 ||
		status.Idle != 1987654 {
		t.Errorf("ksm = %+v, memory = %+v, idle = %d", status.KSM, status.Memory, status.Idle)
	}
}

// Proxmox sends no thread count: it is cpus ÷ cores where that is one.
func TestCPUInfoThreadsPerCore(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		cores, cpus int
		want        int
	}{
		{"two threads per core", 24, 48, 2},
		{"no SMT", 8, 8, 1},
		{"cores with different thread counts", 12, 20, 0},
		{"no cores in /proc/cpuinfo (arm64), which Proxmox answers as 1", 1, 80, 0},
		{"one core with two threads", 1, 2, 2},
	} {
		if got := (CPUInfo{Cores: tc.cores, CPUs: tc.cpus}).ThreadsPerCore(); got != tc.want {
			t.Errorf("%s: ThreadsPerCore() = %d, want %d", tc.name, got, tc.want)
		}
	}
}

// --- GetVMs ---

func TestGetVMs(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes/pve1/qemu": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []VirtualMachine{
				{VMID: 100, Name: "web-server", Status: "running", CPUs: 4, Mem: 2147483648, MaxMem: 4294967296},
				{VMID: 101, Name: "db-server", Status: "stopped", CPUs: 2, Mem: 0, MaxMem: 8589934592},
			})
		},
	})
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	vms, err := c.GetVMs(context.Background(), "pve1")
	if err != nil {
		t.Fatalf("GetVMs: %v", err)
	}
	if len(vms) != 2 {
		t.Fatalf("got %d VMs, want 2", len(vms))
	}
	if vms[0].Name != "web-server" {
		t.Errorf("vms[0].Name = %q, want %q", vms[0].Name, "web-server")
	}
	// Verify Node backfill
	for i, vm := range vms {
		if vm.Node != "pve1" {
			t.Errorf("vms[%d].Node = %q, want %q", i, vm.Node, "pve1")
		}
	}
}

// --- GetContainers ---

func TestGetContainers(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes/pve1/lxc": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []Container{
				{VMID: 200, Name: "dns-ct", Status: "running", CPUs: 1, Mem: 268435456, MaxMem: 536870912},
			})
		},
	})
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	cts, err := c.GetContainers(context.Background(), "pve1")
	if err != nil {
		t.Fatalf("GetContainers: %v", err)
	}
	if len(cts) != 1 {
		t.Fatalf("got %d containers, want 1", len(cts))
	}
	if cts[0].VMID != 200 {
		t.Errorf("cts[0].VMID = %d, want 200", cts[0].VMID)
	}
	if cts[0].Node != "pve1" {
		t.Errorf("cts[0].Node = %q, want %q", cts[0].Node, "pve1")
	}
}

// --- GetClusterResources ---

func TestGetClusterResources(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/cluster/resources": func(w http.ResponseWriter, r *http.Request) {
			resType := r.URL.Query().Get("type")
			resources := []ClusterResource{
				{ID: "node/pve1", Type: ResourceTypeNode, Node: "pve1", Status: "online"},
				{ID: "qemu/100", Type: ResourceTypeQEMU, Node: "pve1", VMID: 100, Name: "web-server", Status: "running"},
				{ID: "lxc/200", Type: ResourceTypeLXC, Node: "pve1", VMID: 200, Name: "dns-ct", Status: "running"},
			}
			if resType != "" {
				var filtered []ClusterResource
				for _, r := range resources {
					if r.Type == resType {
						filtered = append(filtered, r)
					}
				}
				resources = filtered
			}
			jsonResponse(w, resources)
		},
	})
	defer srv.Close()

	c := newTestClient(t, srv.URL)

	// All resources
	all, err := c.GetClusterResources(context.Background(), "")
	if err != nil {
		t.Fatalf("GetClusterResources (all): %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("got %d resources, want 3", len(all))
	}

	// Filtered
	qemuOnly, err := c.GetClusterResources(context.Background(), ResourceTypeQEMU)
	if err != nil {
		t.Fatalf("GetClusterResources (qemu): %v", err)
	}
	if len(qemuOnly) != 1 {
		t.Fatalf("got %d qemu resources, want 1", len(qemuOnly))
	}
	if qemuOnly[0].VMID != 100 {
		t.Errorf("qemuOnly[0].VMID = %d, want 100", qemuOnly[0].VMID)
	}
}

// --- GetStoragePools ---

func TestGetStoragePools(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes/pve1/storage": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []StoragePool{
				{Storage: "local", Type: "dir", Content: "images,rootdir", Active: 1, Enabled: 1, Total: 107374182400, Used: 21474836480, Avail: 85899345920},
				{Storage: "local-lvm", Type: "lvmthin", Content: "images,rootdir", Active: 1, Enabled: 1, Total: 214748364800, Used: 42949672960, Avail: 171798691840},
			})
		},
	})
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	pools, err := c.GetStoragePools(context.Background(), "pve1")
	if err != nil {
		t.Fatalf("GetStoragePools: %v", err)
	}
	if len(pools) != 2 {
		t.Fatalf("got %d pools, want 2", len(pools))
	}
	if pools[0].Storage != "local" {
		t.Errorf("pools[0].Storage = %q, want %q", pools[0].Storage, "local")
	}
}

// --- GetClusterStatus ---

func TestGetClusterStatus(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/cluster/status": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []ClusterStatusEntry{
				{Type: "cluster", ID: "cluster", Name: "proxmox-cluster", Version: 3, Quorate: 1, Nodes: 2},
				{Type: "node", ID: "node/pve1", Name: "pve1", IP: "10.0.0.1", Online: 1, NodeID: 1},
				{Type: "node", ID: "node/pve2", Name: "pve2", IP: "10.0.0.2", Online: 1, NodeID: 2},
			})
		},
	})
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	entries, err := c.GetClusterStatus(context.Background())
	if err != nil {
		t.Fatalf("GetClusterStatus: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("got %d entries, want 3", len(entries))
	}
	if entries[0].Type != "cluster" {
		t.Errorf("entries[0].Type = %q, want %q", entries[0].Type, "cluster")
	}
	if entries[1].IP != "10.0.0.1" {
		t.Errorf("entries[1].IP = %q, want %q", entries[1].IP, "10.0.0.1")
	}
}

// --- HTTP error mapping ---

func TestHTTPError_401_Forbidden(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("no ticket"))
		},
	})
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	_, err := c.GetNodes(context.Background())
	if !errors.Is(err, ErrForbidden) {
		t.Errorf("expected ErrForbidden, got %v", err)
	}
}

func TestHTTPError_403_Forbidden(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("permission denied"))
		},
	})
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	_, err := c.GetNodes(context.Background())
	if !errors.Is(err, ErrForbidden) {
		t.Errorf("expected ErrForbidden, got %v", err)
	}
}

func TestHTTPError_404_NotFound(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes/nonexistent/status": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		},
	})
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	_, err := c.GetNodeStatus(context.Background(), "nonexistent")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("expected ErrNotFound, got %v", err)
	}
}

func TestHTTPError_500_APIError(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("internal server error"))
		},
	})
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	_, err := c.GetNodes(context.Background())
	if err == nil {
		t.Fatal("expected error for 500")
	}

	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *APIError, got %T: %v", err, err)
	}
	if apiErr.StatusCode != 500 {
		t.Errorf("StatusCode = %d, want 500", apiErr.StatusCode)
	}
}

// --- Connection error ---

func TestConnectionError(t *testing.T) {
	c, err := NewClient(ClientConfig{
		BaseURL:     "http://127.0.0.1:1", // closed port
		TokenID:     "user@pam!test",
		TokenSecret: "secret",
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	_, err = c.GetNodes(context.Background())
	if !errors.Is(err, ErrConnectionFailed) {
		t.Errorf("expected ErrConnectionFailed, got %v", err)
	}
}

// --- Invalid JSON ---

func TestInvalidJSON(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("this is not json"))
		},
	})
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	_, err := c.GetNodes(context.Background())
	if !errors.Is(err, ErrInvalidResponse) {
		t.Errorf("expected ErrInvalidResponse, got %v", err)
	}
}

func TestInvalidDataJSON(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data": "not an array"}`))
		},
	})
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	_, err := c.GetNodes(context.Background())
	if !errors.Is(err, ErrInvalidResponse) {
		t.Errorf("expected ErrInvalidResponse, got %v", err)
	}
}

// --- TLS fingerprint ---

func TestTLSFingerprint_Match(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		jsonResponse(w, []NodeListEntry{{Node: "pve1", Status: "online"}})
	}))
	defer srv.Close()

	// Extract the server's certificate fingerprint.
	cert := srv.TLS.Certificates[0].Certificate[0]
	sum := sha256.Sum256(cert)
	fingerprint := hex.EncodeToString(sum[:])

	c, err := NewClient(ClientConfig{
		BaseURL:        srv.URL,
		TokenID:        "user@pam!test",
		TokenSecret:    "secret",
		TLSFingerprint: fingerprint,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	nodes, err := c.GetNodes(context.Background())
	if err != nil {
		t.Fatalf("GetNodes with matching fingerprint: %v", err)
	}
	if len(nodes) != 1 {
		t.Fatalf("got %d nodes, want 1", len(nodes))
	}
}

func TestTLSFingerprint_Mismatch(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		jsonResponse(w, []NodeListEntry{})
	}))
	defer srv.Close()

	wrongFingerprint := strings.Repeat("ab", 32) // 64 hex chars = 32 bytes

	c, err := NewClient(ClientConfig{
		BaseURL:        srv.URL,
		TokenID:        "user@pam!test",
		TokenSecret:    "secret",
		TLSFingerprint: wrongFingerprint,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	_, err = c.GetNodes(context.Background())
	if err == nil {
		t.Fatal("expected error for fingerprint mismatch")
	}
	if !errors.Is(err, ErrConnectionFailed) {
		t.Errorf("expected ErrConnectionFailed, got %v", err)
	}
}

func TestTLSFingerprint_ColonFormat(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		jsonResponse(w, []NodeListEntry{{Node: "pve1", Status: "online"}})
	}))
	defer srv.Close()

	cert := srv.TLS.Certificates[0].Certificate[0]
	sum := sha256.Sum256(cert)
	hexStr := hex.EncodeToString(sum[:])

	// Build colon-separated uppercase fingerprint (like Proxmox shows).
	var parts []string
	for i := 0; i < len(hexStr); i += 2 {
		parts = append(parts, strings.ToUpper(hexStr[i:i+2]))
	}
	colonFingerprint := strings.Join(parts, ":")

	c, err := NewClient(ClientConfig{
		BaseURL:        srv.URL,
		TokenID:        "user@pam!test",
		TokenSecret:    "secret",
		TLSFingerprint: colonFingerprint,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	nodes, err := c.GetNodes(context.Background())
	if err != nil {
		t.Fatalf("GetNodes with colon fingerprint: %v", err)
	}
	if len(nodes) != 1 {
		t.Fatalf("got %d nodes, want 1", len(nodes))
	}
}

// --- formatFingerprint ---

func TestFormatFingerprint(t *testing.T) {
	data := []byte("test certificate data")
	sum := sha256.Sum256(data)
	expected := hex.EncodeToString(sum[:])

	got := formatFingerprint(data)
	if got != expected {
		t.Errorf("formatFingerprint = %q, want %q", got, expected)
	}
}

// --- Context cancellation ---

func TestContextCancellation(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []NodeListEntry{})
		},
	})
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel immediately

	_, err := c.GetNodes(ctx)
	if err == nil {
		t.Fatal("expected error for cancelled context")
	}
}

// --- Verify TLS config is used in non-fingerprint mode ---

func TestNewClient_NoFingerprint_UsesSystemCA(t *testing.T) {
	c, err := NewClient(ClientConfig{
		BaseURL:     "https://pve.example.com:8006",
		TokenID:     "user@pam!test",
		TokenSecret: "secret",
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	transport, ok := c.httpClient.Transport.(*http.Transport)
	if !ok {
		t.Fatal("expected *http.Transport")
	}

	// Without a fingerprint, InsecureSkipVerify should be false (use system CAs).
	if transport.TLSClientConfig.InsecureSkipVerify {
		t.Error("InsecureSkipVerify should be false without TLSFingerprint")
	}
}

// --- Node name validation ---

func TestValidateNodeName_Empty(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{})
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	_, err := c.GetNodeStatus(context.Background(), "")
	if err == nil {
		t.Fatal("expected error for empty node name")
	}
}

func TestValidateNodeName_PathTraversal(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{})
	defer srv.Close()

	c := newTestClient(t, srv.URL)

	for _, name := range []string{"../etc", "pve1/../admin", "foo/bar"} {
		_, err := c.GetNodeStatus(context.Background(), name)
		if err == nil {
			t.Errorf("expected error for node name %q", name)
		}
	}
}

// --- Verify TLS min version ---

func TestNewClient_TLSMinVersion(t *testing.T) {
	c, err := NewClient(ClientConfig{
		BaseURL:     "https://pve.example.com:8006",
		TokenID:     "user@pam!test",
		TokenSecret: "secret",
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	transport, ok := c.httpClient.Transport.(*http.Transport)
	if !ok {
		t.Fatal("expected *http.Transport")
	}
	if transport.TLSClientConfig.MinVersion != tls.VersionTLS12 {
		t.Errorf("MinVersion = %d, want %d (TLS 1.2)", transport.TLSClientConfig.MinVersion, tls.VersionTLS12)
	}
}

// --- doPost ---

func TestDoPost_Success(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes/pve1/qemu/100/status/start": func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				t.Errorf("expected POST, got %s", r.Method)
			}
			jsonResponse(w, "UPID:pve1:00001234:0001ABCD:65000000:qmstart:100:user@pam:")
		},
	})
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	upid, err := c.StartVM(context.Background(), "pve1", 100)
	if err != nil {
		t.Fatalf("StartVM: %v", err)
	}
	if upid == "" {
		t.Error("expected non-empty UPID")
	}
	if !strings.HasPrefix(upid, "UPID:pve1:") {
		t.Errorf("unexpected UPID format: %q", upid)
	}
}

func TestDoPost_ErrorMapping(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		wantErr    error
	}{
		{"404", http.StatusNotFound, ErrNotFound},
		{"401", http.StatusUnauthorized, ErrForbidden},
		{"403", http.StatusForbidden, ErrForbidden},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newTestServer(t, map[string]http.HandlerFunc{
				"/api2/json/nodes/pve1/qemu/100/status/start": func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(tt.statusCode)
					_, _ = w.Write([]byte("error"))
				},
			})
			defer srv.Close()

			c := newTestClient(t, srv.URL)
			_, err := c.StartVM(context.Background(), "pve1", 100)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("expected %v, got %v", tt.wantErr, err)
			}
		})
	}
}

// --- VM lifecycle actions ---

func TestVMStatusActions(t *testing.T) {
	actions := []string{"start", "stop", "shutdown", "reboot", "reset", "suspend", "resume"}

	for _, action := range actions {
		t.Run(action, func(t *testing.T) {
			srv := newTestServer(t, map[string]http.HandlerFunc{
				"/api2/json/nodes/pve1/qemu/100/status/" + action: func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodPost {
						t.Errorf("expected POST, got %s", r.Method)
					}
					jsonResponse(w, "UPID:pve1:000012:00AB:65000000:qm"+action+":100:user@pam:")
				},
			})
			defer srv.Close()

			c := newTestClient(t, srv.URL)
			var upid string
			var err error

			switch action {
			case "start":
				upid, err = c.StartVM(context.Background(), "pve1", 100)
			case "stop":
				upid, err = c.StopVM(context.Background(), "pve1", 100)
			case "shutdown":
				upid, err = c.ShutdownVM(context.Background(), "pve1", 100)
			case "reboot":
				upid, err = c.RebootVM(context.Background(), "pve1", 100)
			case "reset":
				upid, err = c.ResetVM(context.Background(), "pve1", 100)
			case "suspend":
				upid, err = c.SuspendVM(context.Background(), "pve1", 100)
			case "resume":
				upid, err = c.ResumeVM(context.Background(), "pve1", 100)
			}

			if err != nil {
				t.Fatalf("%s: %v", action, err)
			}
			if upid == "" {
				t.Errorf("%s: expected non-empty UPID", action)
			}
		})
	}
}

func TestVMStatusAction_InvalidNode(t *testing.T) {
	c, _ := NewClient(ClientConfig{
		BaseURL:     "https://pve.example.com:8006",
		TokenID:     "user@pam!test",
		TokenSecret: "secret",
	})

	_, err := c.StartVM(context.Background(), "", 100)
	if err == nil {
		t.Fatal("expected error for empty node")
	}

	_, err = c.StartVM(context.Background(), "../etc", 100)
	if err == nil {
		t.Fatal("expected error for path traversal node")
	}
}

func TestVMStatusAction_InvalidVMID(t *testing.T) {
	c, _ := NewClient(ClientConfig{
		BaseURL:     "https://pve.example.com:8006",
		TokenID:     "user@pam!test",
		TokenSecret: "secret",
	})

	_, err := c.StartVM(context.Background(), "pve1", 0)
	if err == nil {
		t.Fatal("expected error for VMID 0")
	}

	_, err = c.StartVM(context.Background(), "pve1", -1)
	if err == nil {
		t.Fatal("expected error for negative VMID")
	}
}

// --- CloneVM ---

func TestCloneVM(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes/pve1/qemu/100/clone": func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				t.Errorf("expected POST, got %s", r.Method)
			}
			if ct := r.Header.Get("Content-Type"); ct != "application/x-www-form-urlencoded" {
				t.Errorf("expected form content type, got %q", ct)
			}
			if err := r.ParseForm(); err != nil {
				t.Fatalf("ParseForm: %v", err)
			}
			if r.FormValue("newid") != "200" {
				t.Errorf("newid = %q, want 200", r.FormValue("newid"))
			}
			if r.FormValue("name") != "clone-test" {
				t.Errorf("name = %q, want clone-test", r.FormValue("name"))
			}
			if r.FormValue("full") != "1" {
				t.Errorf("full = %q, want 1", r.FormValue("full"))
			}
			jsonResponse(w, "UPID:pve1:000012:00AB:65000000:qmclone:100:user@pam:")
		},
	})
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	upid, err := c.CloneVM(context.Background(), "pve1", 100, CloneParams{
		NewID: 200,
		Name:  "clone-test",
		Full:  true,
	})
	if err != nil {
		t.Fatalf("CloneVM: %v", err)
	}
	if upid == "" {
		t.Error("expected non-empty UPID")
	}
}

func TestCloneVM_MissingNewID(t *testing.T) {
	c, _ := NewClient(ClientConfig{
		BaseURL:     "https://pve.example.com:8006",
		TokenID:     "user@pam!test",
		TokenSecret: "secret",
	})

	_, err := c.CloneVM(context.Background(), "pve1", 100, CloneParams{})
	if err == nil {
		t.Fatal("expected error for missing newid")
	}
}

// --- DestroyVM ---

// Each flag is sent only when set, under Proxmox's own names; a plain destroy sends none.
func TestDestroyFlagsReachProxmox(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name   string
		params DestroyParams
		want   string
	}{
		{"none", DestroyParams{}, ""},
		{"purge", DestroyParams{Purge: true}, "purge=1"},
		{"both", DestroyParams{Purge: true, DestroyUnreferencedDisks: true}, "destroy-unreferenced-disks=1&purge=1"},
	} {
		for _, kind := range []string{"qemu", "lxc"} {
			t.Run(kind+"/"+tt.name, func(t *testing.T) {
				t.Parallel()
				var got string
				srv := newTestServer(t, map[string]http.HandlerFunc{
					"/api2/json/nodes/pve1/" + kind + "/100": func(w http.ResponseWriter, r *http.Request) {
						got = r.URL.RawQuery
						jsonResponse(w, "UPID:pve1:000012:00AB:65000000:destroy:100:user@pam:")
					},
				})
				defer srv.Close()
				c := newTestClient(t, srv.URL)
				destroy := c.DestroyVM
				if kind == "lxc" {
					destroy = c.DestroyCT
				}
				if _, err := destroy(context.Background(), "pve1", 100, tt.params); err != nil {
					t.Fatalf("destroy: %v", err)
				}
				if got != tt.want {
					t.Errorf("query = %q, want %q", got, tt.want)
				}
			})
		}
	}
}

// --- GetTaskStatus ---

func TestGetTaskStatus(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes/pve1/tasks/UPID%3Apve1%3A000012%3A00AB%3A65000000%3Aqmstart%3A100%3Auser%40pam%3A/status": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, TaskStatus{
				Status:     "stopped",
				ExitStatus: "OK",
				Type:       "qmstart",
				UPID:       "UPID:pve1:000012:00AB:65000000:qmstart:100:user@pam:",
				Node:       "pve1",
				PID:        18,
				StartTime:  1694649344,
			})
		},
	})
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	status, err := c.GetTaskStatus(context.Background(), "pve1", "UPID:pve1:000012:00AB:65000000:qmstart:100:user@pam:")
	if err != nil {
		t.Fatalf("GetTaskStatus: %v", err)
	}
	if status.Status != "stopped" {
		t.Errorf("Status = %q, want stopped", status.Status)
	}
	if status.ExitStatus != "OK" {
		t.Errorf("ExitStatus = %q, want OK", status.ExitStatus)
	}
}

func TestGetTaskStatus_EmptyUPID(t *testing.T) {
	c, _ := NewClient(ClientConfig{
		BaseURL:     "https://pve.example.com:8006",
		TokenID:     "user@pam!test",
		TokenSecret: "secret",
	})

	_, err := c.GetTaskStatus(context.Background(), "pve1", "")
	if err == nil {
		t.Fatal("expected error for empty UPID")
	}
}

// --- CT lifecycle actions ---

func TestCTStatusActions(t *testing.T) {
	actions := []string{"start", "stop", "shutdown", "reboot", "suspend", "resume"}

	for _, action := range actions {
		t.Run(action, func(t *testing.T) {
			srv := newTestServer(t, map[string]http.HandlerFunc{
				"/api2/json/nodes/pve1/lxc/200/status/" + action: func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodPost {
						t.Errorf("expected POST, got %s", r.Method)
					}
					jsonResponse(w, "UPID:pve1:000012:00AB:65000000:vz"+action+":200:user@pam:")
				},
			})
			defer srv.Close()

			c := newTestClient(t, srv.URL)
			var upid string
			var err error

			switch action {
			case "start":
				upid, err = c.StartCT(context.Background(), "pve1", 200)
			case "stop":
				upid, err = c.StopCT(context.Background(), "pve1", 200)
			case "shutdown":
				upid, err = c.ShutdownCT(context.Background(), "pve1", 200)
			case "reboot":
				upid, err = c.RebootCT(context.Background(), "pve1", 200)
			case "suspend":
				upid, err = c.SuspendCT(context.Background(), "pve1", 200)
			case "resume":
				upid, err = c.ResumeCT(context.Background(), "pve1", 200)
			}

			if err != nil {
				t.Fatalf("%s CT: %v", action, err)
			}
			if upid == "" {
				t.Errorf("%s CT: expected non-empty UPID", action)
			}
		})
	}
}

func TestCTStatusAction_InvalidNode(t *testing.T) {
	c, _ := NewClient(ClientConfig{
		BaseURL:     "https://pve.example.com:8006",
		TokenID:     "user@pam!test",
		TokenSecret: "secret",
	})

	_, err := c.StartCT(context.Background(), "", 200)
	if err == nil {
		t.Fatal("expected error for empty node")
	}

	_, err = c.StartCT(context.Background(), "../etc", 200)
	if err == nil {
		t.Fatal("expected error for path traversal node")
	}
}

func TestCTStatusAction_InvalidVMID(t *testing.T) {
	c, _ := NewClient(ClientConfig{
		BaseURL:     "https://pve.example.com:8006",
		TokenID:     "user@pam!test",
		TokenSecret: "secret",
	})

	_, err := c.StartCT(context.Background(), "pve1", 0)
	if err == nil {
		t.Fatal("expected error for VMID 0")
	}

	_, err = c.StartCT(context.Background(), "pve1", -1)
	if err == nil {
		t.Fatal("expected error for negative VMID")
	}
}

// --- CloneCT ---

func TestCloneCT(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes/pve1/lxc/200/clone": func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				t.Errorf("expected POST, got %s", r.Method)
			}
			if err := r.ParseForm(); err != nil {
				t.Fatalf("ParseForm: %v", err)
			}
			if r.FormValue("newid") != "300" {
				t.Errorf("newid = %q, want 300", r.FormValue("newid"))
			}
			if r.FormValue("hostname") != "clone-ct" {
				t.Errorf("hostname = %q, want clone-ct", r.FormValue("hostname"))
			}
			if r.FormValue("full") != "1" {
				t.Errorf("full = %q, want 1", r.FormValue("full"))
			}
			if r.FormValue("snapname") != "snap1" {
				t.Errorf("snapname = %q, want snap1", r.FormValue("snapname"))
			}
			jsonResponse(w, "UPID:pve1:000012:00AB:65000000:vzclone:200:user@pam:")
		},
	})
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	upid, err := c.CloneCT(context.Background(), "pve1", 200, CloneParams{
		NewID:    300,
		Name:     "clone-ct",
		Full:     true,
		SnapName: "snap1",
	})
	if err != nil {
		t.Fatalf("CloneCT: %v", err)
	}
	if upid == "" {
		t.Error("expected non-empty UPID")
	}
}

func TestCloneCT_MissingNewID(t *testing.T) {
	c, _ := NewClient(ClientConfig{
		BaseURL:     "https://pve.example.com:8006",
		TokenID:     "user@pam!test",
		TokenSecret: "secret",
	})

	_, err := c.CloneCT(context.Background(), "pve1", 200, CloneParams{})
	if err == nil {
		t.Fatal("expected error for missing newid")
	}
}

// --- MigrateCT ---

func TestMigrateCT(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes/pve1/lxc/200/migrate": func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				t.Errorf("expected POST, got %s", r.Method)
			}
			if err := r.ParseForm(); err != nil {
				t.Fatalf("ParseForm: %v", err)
			}
			if r.FormValue("target") != "pve2" {
				t.Errorf("target = %q, want pve2", r.FormValue("target"))
			}
			if r.FormValue("restart") != "1" {
				t.Errorf("restart = %q, want 1", r.FormValue("restart"))
			}
			jsonResponse(w, "UPID:pve1:000012:00AB:65000000:vzmigrate:200:user@pam:")
		},
	})
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	upid, err := c.MigrateCT(context.Background(), "pve1", 200, MigrateParams{
		Target: "pve2",
		Online: true,
	})
	if err != nil {
		t.Fatalf("MigrateCT: %v", err)
	}
	if upid == "" {
		t.Error("expected non-empty UPID")
	}
}

func TestMigrateCT_MissingTarget(t *testing.T) {
	c, _ := NewClient(ClientConfig{
		BaseURL:     "https://pve.example.com:8006",
		TokenID:     "user@pam!test",
		TokenSecret: "secret",
	})

	_, err := c.MigrateCT(context.Background(), "pve1", 200, MigrateParams{})
	if err == nil {
		t.Fatal("expected error for missing target")
	}
}

// --- HA Rule update / Manager status ---

func TestUpdateHARule_SendsTypeAndDisable(t *testing.T) {
	var (
		gotMethod string
		gotPath   string
		gotForm   url.Values
	)
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/cluster/ha/rules/myrule": func(w http.ResponseWriter, r *http.Request) {
			gotMethod = r.Method
			gotPath = r.URL.Path
			_ = r.ParseForm()
			gotForm = r.PostForm
			jsonResponse(w, map[string]string{})
		},
	})
	defer srv.Close()
	c := newTestClient(t, srv.URL)

	disable := 1
	strict := 1
	resources := "vm:100,vm:101"
	err := c.UpdateHARule(context.Background(), "myrule", "node-affinity", UpdateHARuleParams{
		Disable:   &disable,
		Strict:    &strict,
		Resources: &resources,
	})
	if err != nil {
		t.Fatalf("UpdateHARule: %v", err)
	}
	if gotMethod != http.MethodPut {
		t.Errorf("method: want PUT, got %s", gotMethod)
	}
	if gotPath != "/api2/json/cluster/ha/rules/myrule" {
		t.Errorf("path: %s", gotPath)
	}
	if gotForm.Get("type") != "node-affinity" {
		t.Errorf("type form param: %q", gotForm.Get("type"))
	}
	if gotForm.Get("disable") != "1" {
		t.Errorf("disable form param: %q", gotForm.Get("disable"))
	}
	if gotForm.Get("strict") != "1" {
		t.Errorf("strict form param: %q", gotForm.Get("strict"))
	}
	if gotForm.Get("resources") != "vm:100,vm:101" {
		t.Errorf("resources form param: %q", gotForm.Get("resources"))
	}
}

// TestUpdateHARule_DisableTranslation pins the asymmetry between switching an
// HA rule off and switching it back on.
//
// pve-ha-manager's update_rule drops a falsy `disable` from the parameters
// before it touches the config, so `disable=0` is a 200 that changes nothing —
// the failure mode is silent, which is why it survived in both the HA tab
// toggle and the rolling-update restore step. Unsetting the property with
// SectionConfig's `delete` list is the only way back, and the two must never
// travel together: delete_from_config dies with "cannot set and delete
// property" if they do.
func TestUpdateHARule_DisableTranslation(t *testing.T) {
	ptr := func(i int) *int { return &i }
	str := func(s string) *string { return &s }
	tests := []struct {
		name       string
		params     UpdateHARuleParams
		wantForm   map[string]string
		wantAbsent []string
	}{
		{
			name:       "disable=1 sets the flag",
			params:     UpdateHARuleParams{Disable: ptr(1)},
			wantForm:   map[string]string{"disable": "1"},
			wantAbsent: []string{"delete"},
		},
		{
			// The rest of the form has to survive the unset: a rule is often
			// re-enabled and edited in the same save.
			name:       "disable=0 unsets it without disturbing the other fields",
			params:     UpdateHARuleParams{Disable: ptr(0), Comment: str("edited while re-enabling")},
			wantForm:   map[string]string{"delete": "disable", "comment": "edited while re-enabling"},
			wantAbsent: []string{"disable"},
		},
		{
			// Otherwise editing a disabled rule's nodes would quietly switch
			// it back on.
			name:       "an update that never mentions disable unsets nothing",
			params:     UpdateHARuleParams{Nodes: str("pve-01,pve-02")},
			wantForm:   map[string]string{"nodes": "pve-01,pve-02"},
			wantAbsent: []string{"delete", "disable"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotForm url.Values
			srv := newTestServer(t, map[string]http.HandlerFunc{
				"/api2/json/cluster/ha/rules/myrule": func(w http.ResponseWriter, r *http.Request) {
					_ = r.ParseForm()
					gotForm = r.PostForm
					jsonResponse(w, map[string]string{})
				},
			})
			defer srv.Close()
			c := newTestClient(t, srv.URL)

			if err := c.UpdateHARule(context.Background(), "myrule", "node-affinity", tt.params); err != nil {
				t.Fatalf("UpdateHARule: %v", err)
			}
			if gotForm.Get("type") != "node-affinity" {
				t.Errorf("type form param: %q", gotForm.Get("type"))
			}
			for k, want := range tt.wantForm {
				if got := gotForm.Get(k); got != want {
					t.Errorf("%s form param: want %q, got %q", k, want, got)
				}
			}
			for _, k := range tt.wantAbsent {
				if _, ok := gotForm[k]; ok {
					t.Errorf("%s form param should be absent, got %q", k, gotForm.Get(k))
				}
			}
		})
	}
}

func TestSetHARuleDisabled_DelegatesToUpdate(t *testing.T) {
	tests := []struct {
		name       string
		disabled   bool
		wantForm   map[string]string
		wantAbsent []string
	}{
		{
			name:       "disable sets the flag",
			disabled:   true,
			wantForm:   map[string]string{"type": "resource-affinity", "disable": "1"},
			wantAbsent: []string{"delete"},
		},
		{
			// The rolling-update orchestrator's restore path. It reported
			// success off PVE's 200 while the rule stayed disabled, so every
			// rolling update left the rules it drained around switched off.
			name:       "enable unsets the flag",
			disabled:   false,
			wantForm:   map[string]string{"type": "resource-affinity", "delete": "disable"},
			wantAbsent: []string{"disable"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotForm url.Values
			srv := newTestServer(t, map[string]http.HandlerFunc{
				"/api2/json/cluster/ha/rules/r1": func(w http.ResponseWriter, r *http.Request) {
					_ = r.ParseForm()
					gotForm = r.PostForm
					jsonResponse(w, map[string]string{})
				},
			})
			defer srv.Close()
			c := newTestClient(t, srv.URL)

			if err := c.SetHARuleDisabled(context.Background(), "r1", "resource-affinity", tt.disabled); err != nil {
				t.Fatalf("SetHARuleDisabled: %v", err)
			}
			for k, want := range tt.wantForm {
				if got := gotForm.Get(k); got != want {
					t.Errorf("%s form param: want %q, got %q", k, want, got)
				}
			}
			for _, k := range tt.wantAbsent {
				if _, ok := gotForm[k]; ok {
					t.Errorf("%s form param should be absent, got %q", k, gotForm.Get(k))
				}
			}
		})
	}
}

func TestGetHAManagerStatus(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/cluster/ha/status/manager_status": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, map[string]any{
				"node_status": map[string]string{"node1": "online"},
				"timestamp":   123456,
			})
		},
	})
	defer srv.Close()
	c := newTestClient(t, srv.URL)

	status, err := c.GetHAManagerStatus(context.Background())
	if err != nil {
		t.Fatalf("GetHAManagerStatus: %v", err)
	}
	if _, ok := status["node_status"]; !ok {
		t.Errorf("expected node_status key in response, got keys %v", keysOf(status))
	}
}

func keysOf(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// --- validateVMID ---

func TestValidateVMID(t *testing.T) {
	tests := []struct {
		vmid    int
		wantErr bool
	}{
		{100, false},
		{1, false},
		{0, true},
		{-1, true},
	}
	for _, tt := range tests {
		err := validateVMID(tt.vmid)
		if (err != nil) != tt.wantErr {
			t.Errorf("validateVMID(%d): err=%v, wantErr=%v", tt.vmid, err, tt.wantErr)
		}
	}
}

// --- CheckRedirect guard ---

// TestRefuseRedirect_SameHostStops asserts that a Proxmox-API redirect to a
// same-host different-path endpoint is refused: this is the case where Go's
// stdlib WOULD have copied the Authorization bearer through to the new
// destination. We surface it as a caller error instead.
func TestRefuseRedirect_SameHostStops(t *testing.T) {
	target := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes/x/internal-only-endpoint": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []map[string]string{{"name": "secret-shouldnt-reach-here"}})
		},
		"/api2/json/nodes": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/api2/json/nodes/x/internal-only-endpoint", http.StatusFound)
		},
	})
	t.Cleanup(target.Close)

	c := newTestClient(t, target.URL)
	_, err := c.GetNodes(context.Background())
	if err == nil {
		t.Fatal("expected redirect to be refused, got nil error")
	}
	if !strings.Contains(err.Error(), "refusing redirect") {
		t.Errorf("expected refused-redirect error, got %v", err)
	}
}

// TestRefuseRedirect_CrossHostStops covers the cross-host redirect path, the
// classic credential-leak class. Even though net/http strips Authorization
// here automatically, surfacing the redirect as an error is still the
// correct posture: the Proxmox client is misconfigured if a host redirect
// is being attempted at all.
func TestRefuseRedirect_CrossHostStops(t *testing.T) {
	upstream := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
			t.Error("upstream (redirect target) should not have been called")
			w.WriteHeader(http.StatusOK)
		},
	})
	t.Cleanup(upstream.Close)

	src := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
			http.Redirect(w, &http.Request{Method: http.MethodGet}, upstream.URL+"/api2/json/nodes", http.StatusFound)
		},
	})
	t.Cleanup(src.Close)

	c := newTestClient(t, src.URL)
	_, err := c.GetNodes(context.Background())
	if err == nil {
		t.Fatal("expected redirect to be refused, got nil error")
	}
}

// TestRefuseRedirect_NoRedirectStillWorks is a sanity check: a normal 200
// response is unaffected by the refuseRedirect guard.
func TestRefuseRedirect_NoRedirectStillWorks(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []map[string]any{{"node": "pve1", "status": "online"}})
		},
	})
	t.Cleanup(srv.Close)

	c := newTestClient(t, srv.URL)
	nodes, err := c.GetNodes(context.Background())
	if err != nil {
		t.Fatalf("GetNodes: %v", err)
	}
	if len(nodes) != 1 || nodes[0].Node != "pve1" {
		t.Errorf("got %+v, want one node named pve1", nodes)
	}
}

func TestValidatePathSegment(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{"interface", "vmbr0", false},
		{"vlan interface", "vmbr0.100", false},
		{"cidr entry", "10.0.0.0-24", false},
		{"dotted name", "bond0.4094", false},

		{"empty", "", true},
		{"dot", ".", true},
		{"dotdot", "..", true},
		{"slash", "a/b", true},
		{"backslash", `a\b`, true},
		{"traversal", "../..", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validatePathSegment("thing", tt.value)
			if tt.wantErr && err == nil {
				t.Errorf("validatePathSegment(%q) = nil, want an error", tt.value)
			}
			if !tt.wantErr && err != nil {
				t.Errorf("validatePathSegment(%q) = %v, want nil", tt.value, err)
			}
		})
	}
}

func TestDeleteNetworkInterface_RejectsDotSegments(t *testing.T) {
	// url.PathEscape leaves "." and ".." intact. pveproxy reads either as an
	// interface name, which pve-iface refuses (see validatePathSegment), but
	// behind a normalising proxy DELETE /nodes/pve1/network/. collapses to
	// Proxmox's revert-pending-network-config endpoint — an action gated
	// behind a different permission than this delete — and ".." one level
	// further, onto the node itself. "." is the one that reaches the revert.
	srv, seen := newCaptureServer(t, `{"data":null}`)
	c := newTestClient(t, srv.URL)

	for _, iface := range []string{".", ".."} {
		if err := c.DeleteNetworkInterface(context.Background(), "pve1", iface); err == nil {
			t.Errorf("DeleteNetworkInterface(%q) succeeded, want rejection", iface)
		}
	}
	if len(*seen) != 0 {
		t.Errorf("issued %d request(s) %v, want none", len(*seen), *seen)
	}

	// The ordinary case must still go out untouched.
	if err := c.DeleteNetworkInterface(context.Background(), "pve1", "vmbr9"); err != nil {
		t.Fatalf("DeleteNetworkInterface(vmbr9): %v", err)
	}
	want := "/api2/json/nodes/pve1/network/vmbr9"
	if len(*seen) != 1 || (*seen)[0] != want {
		t.Errorf("request target = %v, want [%s]", *seen, want)
	}
}

func TestDeleteFirewallIPSetEntry_RejectsDotDot(t *testing.T) {
	// Behind a normalising proxy, cidr=".." would address the IP-set
	// collection above the set, and "." the set itself, where a DELETE removes
	// the whole set — Proxmox's delete_ipset refuses only while the set still
	// has entries, as this client never sends force. (pveproxy itself would
	// read either as a cidr and refuse it; see validatePathSegment.)
	// TestIPSetEntryRefusesTraversalThroughTheSlashItAllows drives both values
	// on both halves of the path.
	srv, seen := newCaptureServer(t, `{"data":null}`)
	c := newTestClient(t, srv.URL)

	if err := c.DeleteFirewallIPSetEntry(context.Background(), "blocklist", "..", ""); err == nil {
		t.Fatal("DeleteFirewallIPSetEntry(\"..\") succeeded, want rejection")
	}
	if len(*seen) != 0 {
		t.Errorf("issued %d request(s) %v, want none", len(*seen), *seen)
	}
}
