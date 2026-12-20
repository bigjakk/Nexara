package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The SPA shows a VM hibernated to disk from its lock (lib/guest-state.ts).
func TestVMResponseCarriesTheLock(t *testing.T) {
	t.Parallel()
	raw, err := json.Marshal(toVMResponse(db.Vm{Status: "stopped", LockState: "suspended"}))
	if err != nil || !strings.Contains(string(raw), `"lock_state":"suspended"`) {
		t.Fatalf("toVMResponse = %s, %v; want lock_state suspended", raw, err)
	}
}

// The card's Hostname is get-host-name's answer, not get-osinfo's name (the
// OS), and an agent that refuses get-host-name still gets the rest of the card.
func TestReadGuestAgentHostname(t *testing.T) {
	t.Parallel()
	const agent = "/api2/json/nodes/pve-01/qemu/100/agent/"
	tests := []struct {
		name string
		code int
		body string
		want string
	}{
		{"answered", http.StatusOK, `{"data":{"result":{"host-name":"linux01"}}}`, "linux01"},
		{"refused", http.StatusInternalServerError, `{"data":null,"message":"The command guest-get-host-name has been disabled for this instance"}`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case agent + "get-osinfo":
					_, _ = w.Write([]byte(`{"data":{"result":{"name":"Ubuntu","pretty-name":"Ubuntu 24.04 LTS"}}}`))
				case agent + "network-get-interfaces":
					_, _ = w.Write([]byte(`{"data":{"result":[{"name":"eth0","hardware-address":"02:00:00:00:00:01"}]}}`))
				case agent + "get-host-name":
					w.WriteHeader(tt.code)
					_, _ = w.Write([]byte(tt.body))
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(srv.Close)
			client, err := proxmox.NewClient(proxmox.ClientConfig{BaseURL: srv.URL, TokenID: "user@pam!test", TokenSecret: "secret"})
			if err != nil {
				t.Fatalf("NewClient: %v", err)
			}
			got, err := readGuestAgent(context.Background(), client, "pve-01", 100)
			if err != nil {
				t.Fatalf("readGuestAgent: %v", err)
			}
			if !got.Running || got.Hostname != tt.want || len(got.NetworkInterfaces) != 1 {
				t.Errorf("running=%v hostname=%q interfaces=%d, want running, %q, 1",
					got.Running, got.Hostname, len(got.NetworkInterfaces), tt.want)
			}
		})
	}
}

// get-osinfo is what says the agent is there. A frozen agent refuses it (200 with
// result.error): present, so the card can say Frozen; a missing agent is 500.
func TestReadGuestAgentRefusedOSInfoIsStillRunning(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, body string
		code       int
		want       bool
	}{
		{"frozen agent refuses", `{"data":{"result":{"error":{"class":"GenericError","desc":"command is disabled"}}}}`, http.StatusOK, true},
		{"no agent", `{"data":null,"message":"QEMU guest agent is not running"}`, http.StatusInternalServerError, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.code)
				_, _ = w.Write([]byte(tt.body))
			}))
			t.Cleanup(srv.Close)
			client, err := proxmox.NewClient(proxmox.ClientConfig{BaseURL: srv.URL, TokenID: "user@pam!test", TokenSecret: "secret"})
			if err != nil {
				t.Fatalf("NewClient: %v", err)
			}
			got, err := readGuestAgent(context.Background(), client, "pve-01", 100)
			if err != nil || got.Running != tt.want {
				t.Errorf("running=%v err=%v, want running=%v", got.Running, err, tt.want)
			}
		})
	}
}

func TestExtractNodeFromUPID(t *testing.T) {
	tests := []struct {
		upid string
		want string
	}{
		{"UPID:pve1:000012:00AB:65000000:qmstart:100:user@pam:", "pve1"},
		{"UPID:node-02:000012:00AB:65000000:qmstop:101:admin@pve:", "node-02"},
		{"UPID:my-node:00FF:0A0B:65123456:qmshutdown:200:user@pam:", "my-node"},
		{"invalid", ""},
		{"", ""},
		{"UPID:", ""},
		// Not a UPID: no prefix, or a node no Proxmox node could be named.
		{"pve1:000012:00AB:65000000:qmstart:100:user@pam:", ""},
		{"UPID:pve1/..:000012:00AB:65000000:qmstart:100:user@pam:", ""},
	}

	for _, tt := range tests {
		got := extractNodeFromUPID(tt.upid)
		if got != tt.want {
			t.Errorf("extractNodeFromUPID(%q) = %q, want %q", tt.upid, got, tt.want)
		}
	}
}

// TestSnapshotNameErrorAttributesTheFailure pins WHO each refusal blames.
//
// A bad name is the caller's mistake and earns a 400 that names it. An
// unregistered guest kind is Nexara's mistake, and billing it to the
// caller as a 400 would tell them their snapshot name was wrong when no
// name of theirs could have worked — and would echo an internal enum value
// back at them while doing it.
func TestSnapshotNameErrorAttributesTheFailure(t *testing.T) {
	tests := []struct {
		name       string
		kind       snapshotGuestKind
		snap       string
		wantStatus int
		why        string
	}{
		{"a valid name passes", qemuSnapshot, "snap01", 0, ""},
		{"a reserved name is the caller's mistake", qemuSnapshot, "current", fiber.StatusBadRequest,
			"the caller can fix this by choosing another name"},
		{"an over-long name is the caller's mistake", lxcSnapshot, strings.Repeat("a", SnapshotMaxNameLen+1),
			fiber.StatusBadRequest, "the caller can fix this by choosing a shorter name"},
		{"an unregistered kind is ours", "not-a-guest-kind", "snap01", fiber.StatusInternalServerError,
			"no request the caller could send would make this succeed"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := snapshotNameError(tt.kind, tt.snap)
			if tt.wantStatus == 0 {
				if err != nil {
					t.Fatalf("snapshotNameError(%s, %q) = %v, want nil", tt.kind, tt.snap, err)
				}
				return
			}
			var fe *fiber.Error
			if !errors.As(err, &fe) {
				t.Fatalf("snapshotNameError(%s, %q) = %v, want a *fiber.Error", tt.kind, tt.snap, err)
			}
			if fe.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d — %s", fe.Code, tt.wantStatus, tt.why)
			}
			// The internal enum value must not travel to the caller.
			if tt.wantStatus == fiber.StatusInternalServerError && strings.Contains(fe.Message, string(tt.kind)) {
				t.Errorf("message = %q, want it not to echo the internal guest kind %q", fe.Message, tt.kind)
			}
		})
	}
}

// captureSlog swaps the default logger for the test and returns what was written (it
// mirrors the helper in internal/api). Its callers must stay sequential: the buffer is
// unguarded and a second capture would swap the logger from under the first. Parallel
// top-level tests start only after the sequential ones, and none here log through slog.
func captureSlog(t *testing.T) func() string {
	t.Helper()
	var buf bytes.Buffer
	saved := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(saved) })
	return buf.String
}

// TestSnapshotNameErrorLogsTheUnknownKind is the other half of keeping the
// guest kind out of the response.
//
// Withholding it from the caller is only correct if it goes somewhere.
// errorHandler (internal/api/errors.go) renders the envelope without
// logging, so if snapshotNameError dropped the cause the operator would
// get a bare 500 whose reason exists nowhere at all — which is worse than
// the 400 this replaced, not better. That is the moved-swallow shape:
// attribution moves up a layer, the payload gets dropped, and a comment
// says it is fixed.
func TestSnapshotNameErrorLogsTheUnknownKind(t *testing.T) {
	logged := captureSlog(t)

	if err := snapshotNameError("not-a-guest-kind", "snap01"); err == nil {
		t.Fatal("snapshotNameError returned nil for an unknown guest kind")
	}

	out := logged()
	for _, want := range []string{"not-a-guest-kind", "reserved set"} {
		if !strings.Contains(out, want) {
			t.Errorf("server log = %q, want it to record %q — the caller is deliberately not "+
				"told which kind, so the log is the only place it exists", out, want)
		}
	}

	// A refusal the caller CAN act on must not be logged as a server fault.
	quiet := captureSlog(t)
	if err := snapshotNameError(qemuSnapshot, "current"); err == nil {
		t.Fatal(`snapshotNameError returned nil for the reserved name "current"`)
	}
	if out := quiet(); strings.Contains(out, "reserved set") {
		t.Errorf("server log = %q; a caller's bad name is a 400 and must not be logged as "+
			"Nexara's own misconfiguration", out)
	}
}

func TestSnapshotBlockingVolumes(t *testing.T) {
	storageTypes := map[string]string{
		"nas":       "nfs",
		"store01":   "nfs",
		"local":     "dir",
		"test":      "rbd",
		"local-lvm": "lvmthin",
	}

	tests := []struct {
		name   string
		config proxmox.VMConfig
		want   []string
	}{
		{
			name: "win11: qcow2 disk fine, raw tpm state on nfs flagged",
			config: proxmox.VMConfig{
				"scsi0":     "store01:102/vm-102-disk-0.qcow2,discard=on,size=125G",
				"tpmstate0": "store01:102/vm-102-disk-1.raw,size=4M,version=v2.0",
				"ide2":      "none,media=cdrom",
				"bios":      "ovmf",
			},
			want: []string{"tpmstate0 on store01"},
		},
		{
			name: "raw disk on nfs flagged",
			config: proxmox.VMConfig{
				"scsi0": "nas:121/vm-121-disk-0.raw,discard=on,size=81G",
			},
			want: []string{"scsi0 on nas"},
		},
		{
			name: "rbd and lvmthin volumes are fine",
			config: proxmox.VMConfig{
				"scsi0":   "test:vm-101-disk-0,size=32G",
				"virtio1": "local-lvm:vm-101-disk-1,size=8G",
			},
			want: []string{},
		},
		{
			name: "cdrom iso on file storage is ignored",
			config: proxmox.VMConfig{
				"ide2":  "nas:iso/WinXPSP3.iso,media=cdrom,size=637568K",
				"scsi0": "test:vm-101-disk-0,size=32G",
			},
			want: []string{},
		},
		{
			name: "passthrough device flagged",
			config: proxmox.VMConfig{
				"scsi1": "/dev/disk/by-id/ata-Foo123,size=500G",
			},
			want: []string{"scsi1 (passthrough device)"},
		},
		{
			name: "container rootfs and mount point raw on nfs flagged",
			config: proxmox.VMConfig{
				"rootfs": "store01:105/vm-105-disk-0.raw,size=8G",
				"mp0":    "test:vm-105-disk-1,mp=/data,size=10G",
			},
			want: []string{"rootfs on store01"},
		},
		{
			name: "unknown storage is not accused",
			config: proxmox.VMConfig{
				"scsi0": "mystery:vm-1-disk-0.raw,size=1G",
			},
			want: []string{},
		},
		{
			name: "non-string and non-volume keys are ignored",
			config: proxmox.VMConfig{
				"cores":  float64(4),
				"name":   "linux01",
				"scsihw": "virtio-scsi-pci",
			},
			want: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := snapshotBlockingVolumes(tt.config, storageTypes)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("snapshotBlockingVolumes() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestVMStatusActions pins the list POST .../vms/:vm_id/status accepts.
// It is now the endpoint's declared enum as well as the set PerformAction
// switches on, so an entry added here without a matching switch case
// would dispatch nothing and track a task with no UPID.
func TestVMStatusActions(t *testing.T) {
	valid := map[string]bool{}
	for _, action := range VMStatusActions {
		valid[action] = true
	}

	for _, action := range []string{"start", "stop", "shutdown", "reboot", "reset", "suspend", "hibernate", "resume"} {
		if !valid[action] {
			t.Errorf("expected %q to be a valid status action", action)
		}
	}
	for _, action := range []string{"delete", "migrate", "snapshot", ""} {
		if valid[action] {
			t.Errorf("expected %q not to be a valid status action", action)
		}
	}
	if len(VMStatusActions) != 8 {
		t.Errorf("VMStatusActions has %d entries, want 8", len(VMStatusActions))
	}
}
