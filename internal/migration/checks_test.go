package migration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/proxmox"
)

func TestParseFlags(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  map[string]bool
	}{
		{
			name:  "empty",
			input: "",
			want:  map[string]bool{},
		},
		{
			name:  "single flag",
			input: "vmx",
			want:  map[string]bool{"vmx": true},
		},
		{
			name:  "multiple flags",
			input: "fpu vme de pse tsc msr pae mce cx8 apic vmx",
			want: map[string]bool{
				"fpu": true, "vme": true, "de": true, "pse": true,
				"tsc": true, "msr": true, "pae": true, "mce": true,
				"cx8": true, "apic": true, "vmx": true,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parseFlags(tc.input)
			if len(got) != len(tc.want) {
				t.Errorf("parseFlags(%q) returned %d flags, want %d", tc.input, len(got), len(tc.want))
			}
			for k, v := range tc.want {
				if got[k] != v {
					t.Errorf("parseFlags(%q)[%q] = %v, want %v", tc.input, k, got[k], v)
				}
			}
		})
	}
}

func TestFormatMapping(t *testing.T) {
	tests := []struct {
		name  string
		input map[string]string
		want  int // number of pairs
	}{
		{
			name:  "empty",
			input: map[string]string{},
			want:  0,
		},
		{
			name:  "single mapping",
			input: map[string]string{"local": "ceph"},
			want:  1,
		},
		{
			name:  "multiple mappings",
			input: map[string]string{"local": "ceph", "local-lvm": "ceph-pool"},
			want:  2,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := formatMapping(tc.input)
			if tc.want == 0 {
				if got != "" {
					t.Errorf("formatMapping(%v) = %q, want empty", tc.input, got)
				}
				return
			}
			// Count colons to verify pairs.
			pairs := 0
			for _, c := range got {
				if c == ':' {
					pairs++
				}
			}
			if pairs != tc.want {
				t.Errorf("formatMapping(%v) = %q, has %d pairs, want %d", tc.input, got, pairs, tc.want)
			}
		})
	}
}

func TestPreFlightReportAddCheck(t *testing.T) {
	report := &PreFlightReport{
		Checks: make([]CheckResult, 0),
		Passed: true,
	}

	// Add passing check.
	report.addCheck(CheckResult{
		Name:     "test1",
		Severity: SeverityPass,
		Message:  "OK",
	})

	if !report.Passed {
		t.Error("report should still be passed after adding a pass check")
	}
	if len(report.Checks) != 1 {
		t.Errorf("expected 1 check, got %d", len(report.Checks))
	}

	// Add warning check — should NOT fail the report.
	report.addCheck(CheckResult{
		Name:     "test2",
		Severity: SeverityWarn,
		Message:  "Warning",
	})

	if !report.Passed {
		t.Error("report should still be passed after adding a warn check")
	}

	// Add failing check — should fail the report.
	report.addCheck(CheckResult{
		Name:     "test3",
		Severity: SeverityFail,
		Message:  "Failed",
	})

	if report.Passed {
		t.Error("report should be failed after adding a fail check")
	}
	if len(report.Checks) != 3 {
		t.Errorf("expected 3 checks, got %d", len(report.Checks))
	}
}

// A move within one cluster keeps its VMID, so the report names no VMID check:
// it read "No target VMID specified; Proxmox will auto-assign" on every one.
func TestPreFlightChecksWithinAClusterCheckNoTargetVMID(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("/api2/json/nodes", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"node":"pve-02","status":"online"}]}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	client, err := proxmox.NewClient(proxmox.ClientConfig{BaseURL: srv.URL, TokenID: "user@pam!test", TokenSecret: "x"})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	report, err := RunPreFlightChecks(context.Background(), client, client, "pve-01", "pve-02", 100,
		VMTypeQEMU, TypeIntraCluster, ModeLive, nil, nil, 0, "")
	if err != nil {
		t.Fatalf("RunPreFlightChecks: %v", err)
	}
	names := make([]string, 0, len(report.Checks))
	for _, c := range report.Checks {
		names = append(names, c.Name)
	}
	if !reflect.DeepEqual(names, []string{"target_node_online"}) || !report.Passed {
		t.Errorf("checks %v (passed %v), want only target_node_online, passing", names, report.Passed)
	}
}

// A remote move sends each storage the map leaves out as itself, so the
// pre-check must find those active on the target as it does the mapped ones.
func TestPreFlightChecksVerifyUnmappedStorages(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("/api2/json/nodes/pve-01/qemu/100/config", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"scsi0":"store01:vm-100-disk-0,size=8G","scsi1":"store02:vm-100-disk-1,size=8G"}}`))
	})
	mux.HandleFunc("/api2/json/nodes/pve-02/storage", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"storage":"store01","active":1,"enabled":1},{"storage":"store02","active":0,"enabled":1},{"storage":"store03","active":1,"enabled":1}]}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	client, err := proxmox.NewClient(proxmox.ClientConfig{BaseURL: srv.URL, TokenID: "user@pam!test", TokenSecret: "x"})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	report, err := RunPreFlightChecks(context.Background(), client, client, "pve-01", "pve-02", 100,
		VMTypeQEMU, TypeCrossCluster, ModeLive, StorageMapping{"store01": "store03"}, nil, 0, "")
	if err != nil {
		t.Fatalf("RunPreFlightChecks: %v", err)
	}
	for _, c := range report.Checks {
		if c.Name == "storage_mappings" {
			if c.Severity != SeverityFail || !strings.Contains(c.Message, "store02") || strings.Contains(c.Message, "store03") {
				t.Errorf("storage_mappings = %v %q, want a failure naming only store02", c.Severity, c.Message)
			}
			return
		}
	}
	t.Fatal("no storage_mappings check in the report")
}

// Proxmox moves no volume of a running container on its node, and its restart
// migration takes one only from local storage and outside HA: what it would
// refuse after the container moved fails the check up front.
func TestPreFlightChecksAContainersVolumes(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, status, ha, mode string
		rootfsType             string // the type of store01, which holds rootfs
		perDisk                StorageMapping
		want                   CheckSeverity
		names                  string // the volumes a failure names
	}{
		{"a stopped container", "stopped", "0", ModeStorage, "dir", nil, SeverityPass, ""},
		{"a running container on its node", "running", "0", ModeStorage, "dir", nil, SeverityFail, ""},
		{"a running container's local volume", "running", "0", ModeBoth, "dir", StorageMapping{"rootfs": "store02"}, SeverityPass, ""},
		{"a running container's shared volume", "running", "0", ModeBoth, "dir", StorageMapping{"mp0": "store02"}, SeverityFail, "mp0"},
		{"a running container's ZFS volume to other storage", "running", "0", ModeBoth, "zfspool",
			StorageMapping{"rootfs": "store02"}, SeverityFail, "rootfs"},
		{"a running container HA manages", "running", "1", ModeBoth, "dir", StorageMapping{"rootfs": "store02"}, SeverityFail, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			routes := map[string]string{
				"/api2/json/nodes": `{"data":[{"node":"pve-01","status":"online"},{"node":"pve-02","status":"online"}]}`,
				"/api2/json/nodes/pve-01/lxc/101/status/current": `{"data":{"status":"` + tt.status +
					`","ha":{"managed":` + tt.ha + `}}}`,
				"/api2/json/nodes/pve-01/lxc/101/config": `{"data":{"rootfs":"store01:subvol-101-disk-0,size=8G",` +
					`"mp0":"store05:vm-101-disk-1,mp=/srv,size=8G"}}`,
				"/api2/json/nodes/pve-01/storage": `{"data":[{"storage":"store01","type":"` + tt.rootfsType +
					`","shared":0},{"storage":"store02","type":"lvmthin","shared":0},{"storage":"store05","shared":1}]}`,
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, ok := routes[r.URL.Path]
				if !ok {
					http.NotFound(w, r)
					return
				}
				_, _ = w.Write([]byte(body))
			}))
			t.Cleanup(srv.Close)
			client, err := proxmox.NewClient(proxmox.ClientConfig{BaseURL: srv.URL, TokenID: "user@pam!test", TokenSecret: "x"})
			if err != nil {
				t.Fatalf("NewClient: %v", err)
			}

			report, err := RunPreFlightChecks(context.Background(), client, client, "pve-01", "pve-02", 101,
				VMTypeLXC, TypeIntraCluster, tt.mode, tt.perDisk, nil, 0, "store02")
			if err != nil {
				t.Fatalf("RunPreFlightChecks: %v", err)
			}
			for _, c := range report.Checks {
				if c.Name == "container_volumes" {
					other := map[string]string{"mp0": "rootfs", "rootfs": "mp0"}[tt.names]
					if c.Severity != tt.want || !strings.Contains(c.Message, tt.names) ||
						(other != "" && strings.Contains(c.Message, other)) {
						t.Errorf("container_volumes = %v %q, want %v naming %q", c.Severity, c.Message, tt.want, tt.names)
					}
					return
				}
			}
			t.Fatal("no container_volumes check in the report")
		})
	}
}

// Proxmox refuses to migrate an HA resource to another cluster, in any state
// (service_is_configured): the check fails one before anything is sent.
func TestPreFlightChecksRefuseAnHAResourceAcrossClusters(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, vmType, resources string
		want                    CheckSeverity
	}{
		{"an HA resource", VMTypeQEMU, `[{"sid":"vm:100","state":"started"}]`, SeverityFail},
		{"an ignored one", VMTypeQEMU, `[{"sid":"vm:100","state":"ignored"}]`, SeverityFail},
		{"an HA container", VMTypeLXC, `[{"sid":"ct:100","state":"started"}]`, SeverityFail},
		{"other guests'", VMTypeQEMU, `[{"sid":"ct:100","state":"started"},{"sid":"vm:101","state":"started"}]`, SeverityPass},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mux := http.NewServeMux()
			mux.HandleFunc("/api2/json/cluster/ha/resources", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"data":` + tt.resources + `}`))
			})
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)
			client, err := proxmox.NewClient(proxmox.ClientConfig{BaseURL: srv.URL, TokenID: "user@pam!test", TokenSecret: "x"})
			if err != nil {
				t.Fatalf("NewClient: %v", err)
			}

			report, err := RunPreFlightChecks(context.Background(), client, client, "pve-01", "pve-02", 100,
				tt.vmType, TypeCrossCluster, ModeLive, nil, nil, 0, "")
			if err != nil {
				t.Fatalf("RunPreFlightChecks: %v", err)
			}
			for _, c := range report.Checks {
				if c.Name == "ha_resource" {
					if c.Severity != tt.want {
						t.Errorf("ha_resource = %v %q, want %v", c.Severity, c.Message, tt.want)
					}
					return
				}
			}
			t.Fatal("no ha_resource check in the report")
		})
	}
}
