package migration

import (
	"cmp"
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
		VMTypeQEMU, TypeIntraCluster, ModeLive, nil, nil, 0, "", "")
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
		VMTypeQEMU, TypeCrossCluster, ModeLive, StorageMapping{"store01": "store03"}, nil, 0, "", "")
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
		{"a running container's local volume", "running", "0", ModeBoth, "dir", StorageMapping{"rootfs": "store03"}, SeverityPass, ""},
		// Its map sends a storage the target node has too, and the copy takes a
		// directory volume only to a Directory or BTRFS storage.
		{"a running container's directory volume to LVM", "running", "0", ModeBoth, "dir",
			StorageMapping{"rootfs": "store02"}, SeverityFail, "rootfs"},
		{"a running container's shared volume", "running", "0", ModeBoth, "dir", StorageMapping{"mp0": "store02"}, SeverityFail, "mp0"},
		{"a running container's ZFS volume to other storage", "running", "0", ModeBoth, "zfspool",
			StorageMapping{"rootfs": "store02"}, SeverityFail, "rootfs"},
		{"a running container HA manages", "running", "1", ModeBoth, "dir", StorageMapping{"rootfs": "store02"}, SeverityFail, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := intraClusterCheck(t, map[string]string{
				"/api2/json/nodes/pve-01/lxc/101/status/current": `{"data":{"status":"` + tt.status +
					`","ha":{"managed":` + tt.ha + `}}}`,
				"/api2/json/nodes/pve-01/lxc/101/config": `{"data":{"rootfs":"store01:subvol-101-disk-0,size=8G",` +
					`"mp0":"store05:vm-101-disk-1,mp=/srv,size=8G"}}`,
				"/api2/json/nodes/pve-01/storage": `{"data":[{"storage":"store01","type":"` + tt.rootfsType +
					`","shared":0},{"storage":"store02","type":"lvmthin","shared":0},{"storage":"store03","type":"dir"},` +
					`{"storage":"store05","shared":1}]}`,
				"/api2/json/nodes/pve-02/storage": `{"data":[{"storage":"store01","type":"` + tt.rootfsType +
					`","active":1,"enabled":1},{"storage":"store02","type":"lvmthin","active":1,"enabled":1},` +
					`{"storage":"store03","type":"dir","active":1,"enabled":1},{"storage":"store05","shared":1,"active":1,"enabled":1}]}`,
			}, VMTypeLXC, tt.mode, tt.perDisk, "", "container_volumes")
			other := map[string]string{"mp0": "rootfs", "rootfs": "mp0"}[tt.names]
			if c.Severity != tt.want || !strings.Contains(c.Message, tt.names) ||
				(other != "" && strings.Contains(c.Message, other)) {
				t.Errorf("container_volumes = %v %q, want %v naming %q", c.Severity, c.Message, tt.want, tt.names)
			}
		})
	}
}

// A guest's volume on a storage the target node lacks needs a storage map, which
// HA sends none of and a shared storage takes none of, and goes by an offline
// copy, which takes none between ZFS and another type, unless a running VM
// mirrors it: what Proxmox would refuse fails up front, naming the volumes.
func TestPreFlightChecksAGuestsDisks(t *testing.T) {
	t.Parallel()
	volumes := `"scsi0":"store01:vm-101-disk-0,size=8G","efidisk0":"store01:vm-101-disk-1,size=4M",` +
		`"tpmstate0":"store01:vm-101-disk-2,size=4M","ide2":"store01:vm-101-cloudinit,media=cdrom","unused0":"store01:vm-101-disk-3"`
	const zfsLacks, zfsHas, lvmLacks = `"type":"zfspool","active":0`, `"type":"zfspool","active":1,"enabled":1`, `"type":"lvmthin","active":0`
	const dirLacks, qcow2 = `"type":"dir","active":0`, `"scsi0":"store01:101/vm-101-disk-0.qcow2,size=8G"`
	for _, tt := range []struct {
		name, vmType, status string
		config               string // the guest's volumes, by default one disk on store01
		perDisk              StorageMapping
		diskFormat           string
		store01              string // as the target node lists it
		names                string // the volumes a failure names; "" passes
	}{
		{"a stopped VM's ZFS disk the target node lacks", VMTypeQEMU, `"stopped"`, "", nil, "", zfsLacks, "scsi0"},
		{"a stopped VM's ZFS disk on a storage the target node has", VMTypeQEMU, `"stopped"`, "", nil, "", zfsHas, ""},
		{"a stopped VM's LVM disk the target node lacks", VMTypeQEMU, `"stopped"`, "", nil, "", lvmLacks, ""},
		{"a paused VM", VMTypeQEMU, `"running","qmpstatus":"paused"`, "", nil, "", zfsLacks, ""},
		{"a running VM's volumes copied offline", VMTypeQEMU, `"running"`, volumes, nil, "", zfsLacks, "ide2, tpmstate0, unused0"},
		{"a stopped VM's disk kept on a storage the target node lacks", VMTypeQEMU, `"stopped"`, "",
			StorageMapping{"scsi0": ""}, "", lvmLacks, "scsi0"},
		{"a stopped VM HA manages", VMTypeQEMU, `"stopped","ha":{"managed":1}`, "", nil, "", lvmLacks, "scsi0"},
		{"a stopped VM's raw disk sent as qcow2", VMTypeQEMU, `"stopped"`, "", nil, "qcow2", lvmLacks, "scsi0"},
		{"a stopped VM on a shared storage the target node may not use", VMTypeQEMU, `"stopped"`, "", nil, "",
			`"type":"nfs","shared":1,"enabled":0`, "scsi0"},
		{"a stopped container's ZFS volume the target node lacks", VMTypeLXC, `"stopped"`, "", nil, "", zfsLacks, "rootfs"},
		{"a stopped container's ZFS volume on a storage the target node has", VMTypeLXC, `"stopped"`, "", nil, "", zfsHas, ""},
		{"a running container's volume kept on a storage the target node lacks", VMTypeLXC, `"running"`, "",
			StorageMapping{"rootfs": ""}, "", lvmLacks, "rootfs"},
		// Beyond ZFS: QemuMigrate sends a qcow2 whole, which only a file storage
		// takes and LVM never sends; a directory volume goes as a tar stream.
		{"a stopped VM's qcow2 disk sent to LVM", VMTypeQEMU, `"stopped"`, qcow2, nil, "", dirLacks, "scsi0"},
		{"a stopped VM's qcow2 disk sent to a Directory storage", VMTypeQEMU, `"stopped"`, qcow2,
			StorageMapping{"scsi0": "store03"}, "", dirLacks, ""},
		{"a stopped VM's qcow2 disk on an LVM storage the target node has", VMTypeQEMU, `"stopped"`,
			`"scsi0":"store01:vm-101-disk-0.qcow2,size=8G"`, nil, "", `"type":"lvm","active":1,"enabled":1`, "scsi0"},
		{"a stopped VM's qcow2 disk on LVM sent to a Directory storage", VMTypeQEMU, `"stopped"`,
			`"scsi0":"store01:vm-101-disk-0.qcow2,size=8G"`, StorageMapping{"scsi0": "store03"}, "", `"type":"lvm","active":0`, "scsi0"},
		{"a stopped VM's disk sent to an iSCSI storage", VMTypeQEMU, `"stopped"`, "", StorageMapping{"scsi0": "store04"}, "",
			lvmLacks, "scsi0"},
		{"a stopped container's directory volume sent to LVM", VMTypeLXC, `"stopped"`,
			`"rootfs":"store01:101/subvol-101-disk-0.subvol,size=0"`, nil, "", dirLacks, "rootfs"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			disk, check := "scsi0", "local_disks"
			if tt.vmType == VMTypeLXC {
				disk, check = "rootfs", "container_volumes"
			}
			config := cmp.Or(tt.config, `"`+disk+`":"store01:vm-101-disk-0,size=8G"`)
			guest := "/api2/json/nodes/pve-01/" + tt.vmType + "/101/"
			c := intraClusterCheck(t, map[string]string{
				guest + "status/current": `{"data":{"status":` + tt.status + `}}`,
				guest + "config":         `{"data":{` + config + `}}`,
				"/api2/json/nodes/pve-02/storage": `{"data":[{"storage":"store01",` + tt.store01 +
					`},{"storage":"store02","type":"lvmthin","active":1,"enabled":1},` +
					`{"storage":"store03","type":"dir","active":1,"enabled":1},{"storage":"store04","type":"iscsi","active":1,"enabled":1}]}`,
			}, tt.vmType, ModeBoth, tt.perDisk, tt.diskFormat, check)
			if (tt.names == "") != (c.Severity == SeverityPass) ||
				(tt.names != "" && (c.Severity != SeverityFail || !strings.Contains(c.Message, "cannot take "+tt.names+":"))) {
				t.Errorf("%s = %v %q, want it to name %q", check, c.Severity, c.Message, tt.names)
			}
		})
	}
}

// intraClusterCheck runs the pre-flight of guest 101 moving from pve-01 to
// pve-02, target storage store02 in diskFormat, against a Proxmox that answers
// routes, and returns its check named name.
func intraClusterCheck(t *testing.T, routes map[string]string, vmType, mode string, perDisk StorageMapping, diskFormat, name string) CheckResult {
	t.Helper()
	nodes := `{"data":[{"node":"pve-01","status":"online"},{"node":"pve-02","status":"online"}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if body, ok := routes[r.URL.Path]; ok || r.URL.Path == "/api2/json/nodes" {
			_, _ = w.Write([]byte(cmp.Or(body, nodes)))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	client, err := proxmox.NewClient(proxmox.ClientConfig{BaseURL: srv.URL, TokenID: "user@pam!test", TokenSecret: "x"})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	report, err := RunPreFlightChecks(context.Background(), client, client, "pve-01", "pve-02", 101,
		vmType, TypeIntraCluster, mode, perDisk, nil, 0, "store02", diskFormat)
	if err != nil {
		t.Fatalf("RunPreFlightChecks: %v", err)
	}
	for _, c := range report.Checks {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no %s check in the report", name)
	return CheckResult{}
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
				tt.vmType, TypeCrossCluster, ModeLive, nil, nil, 0, "", "")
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
