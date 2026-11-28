package proxmox

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"
)

// WipeDisk spent its whole life PUTting to /disks/smart — the SMART reader's
// path, copied from the method twenty lines above it. PVE registers smart as
// GET only, so every wipe came back "not implemented" and the disk was never
// touched. Nothing caught it because nothing asserted where the request went:
// a copied URL still marshals, still authenticates, and still returns an error
// that looks like any other.
//
// So this pins the path and verb of every /disks call that mutates. There was
// no test file for client_nodes.go at all before it.
func TestDiskEndpointRequestPaths(t *testing.T) {
	const node = "pve-01"
	base := "/api2/json/nodes/" + node + "/disks/"

	tests := []struct {
		name       string
		wantMethod string
		wantPath   string
		call       func(*Client) (string, error)
	}{
		{"WipeDisk", http.MethodPut, base + "wipedisk", func(c *Client) (string, error) {
			return c.WipeDisk(context.Background(), node, "/dev/sdz")
		}},
		{"InitializeGPT", http.MethodPost, base + "initgpt", func(c *Client) (string, error) {
			return c.InitializeGPT(context.Background(), node, "/dev/sdz", "")
		}},
		{"CreateNodeZFSPool", http.MethodPost, base + "zfs", func(c *Client) (string, error) {
			return c.CreateNodeZFSPool(context.Background(), node, CreateZFSPoolParams{Name: "tank", RaidLevel: "single", Devices: "/dev/sdz"})
		}},
		{"DeleteNodeZFSPool", http.MethodDelete, base + "zfs/tank", func(c *Client) (string, error) {
			return c.DeleteNodeZFSPool(context.Background(), node, "tank", false, false)
		}},
		{"CreateNodeLVM", http.MethodPost, base + "lvm", func(c *Client) (string, error) {
			return c.CreateNodeLVM(context.Background(), node, CreateLVMParams{Name: "vg0", Device: "/dev/sdz"})
		}},
		{"DeleteNodeLVM", http.MethodDelete, base + "lvm/vg0", func(c *Client) (string, error) {
			return c.DeleteNodeLVM(context.Background(), node, "vg0", false, false)
		}},
		{"CreateNodeLVMThin", http.MethodPost, base + "lvmthin", func(c *Client) (string, error) {
			return c.CreateNodeLVMThin(context.Background(), node, CreateLVMThinParams{Name: "thin0", Device: "/dev/sdz"})
		}},
		{"DeleteNodeLVMThin", http.MethodDelete, base + "lvmthin/thin0", func(c *Client) (string, error) {
			return c.DeleteNodeLVMThin(context.Background(), node, "thin0", "vg0", false, false)
		}},
		{"CreateNodeDirectory", http.MethodPost, base + "directory", func(c *Client) (string, error) {
			return c.CreateNodeDirectory(context.Background(), node, CreateDirectoryParams{Name: "backups", Device: "/dev/sdz", Filesystem: "ext4"})
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotMethod, gotPath string
			srv := newTestServer(t, map[string]http.HandlerFunc{
				"/": func(w http.ResponseWriter, r *http.Request) {
					gotMethod, gotPath = r.Method, r.URL.Path
					jsonResponse(w, "UPID:"+node+":00001234:00000000:68000000:wipedisk:sdz:root@pam:")
				},
			})
			defer srv.Close()

			if _, err := tt.call(newTestClient(t, srv.URL)); err != nil {
				t.Fatalf("call: %v", err)
			}
			if gotMethod != tt.wantMethod {
				t.Errorf("method = %s, want %s", gotMethod, tt.wantMethod)
			}
			if gotPath != tt.wantPath {
				t.Errorf("path = %s, want %s", gotPath, tt.wantPath)
			}
		})
	}
}

// WipeDisk sends the disk in the form body, so the path being right is only
// half of it — PVE names the parameter `disk` and rejects anything else.
func TestWipeDiskSendsTheDiskInTheBody(t *testing.T) {
	const node = "pve-01"
	var gotDisk string

	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/": func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			gotDisk = r.PostFormValue("disk")
			jsonResponse(w, "UPID:"+node+":00001234:00000000:68000000:wipedisk:sdz:root@pam:")
		},
	})
	defer srv.Close()

	if _, err := newTestClient(t, srv.URL).WipeDisk(context.Background(), node, "/dev/sdz"); err != nil {
		t.Fatalf("WipeDisk: %v", err)
	}
	if gotDisk != "/dev/sdz" {
		t.Errorf("disk = %q, want the disk it was asked to wipe", gotDisk)
	}
}

// The path WipeDisk was mistakenly using. It reads SMART data over GET with the
// disk as a query parameter, and is pinned here so the difference from the wipe
// endpoint stays on the record rather than in one line of git history.
func TestGetDiskSMARTUsesTheSmartPath(t *testing.T) {
	const node = "pve-01"
	var gotMethod, gotPath, gotQuery string

	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/": func(w http.ResponseWriter, r *http.Request) {
			gotMethod, gotPath, gotQuery = r.Method, r.URL.Path, r.URL.Query().Get("disk")
			jsonResponse(w, map[string]any{"health": "PASSED"})
		},
	})
	defer srv.Close()

	if _, err := newTestClient(t, srv.URL).GetDiskSMART(context.Background(), node, "/dev/sdz", false); err != nil {
		t.Fatalf("GetDiskSMART: %v", err)
	}
	if gotMethod != http.MethodGet {
		t.Errorf("method = %s, want GET", gotMethod)
	}
	if want := "/api2/json/nodes/" + node + "/disks/smart"; gotPath != want {
		t.Errorf("path = %s, want %s", gotPath, want)
	}
	if gotQuery != "/dev/sdz" {
		t.Errorf("disk query = %q, want the requested disk", gotQuery)
	}
}

// TestDiskPoolNamesRejectPathTraversal: a pool, VG or thin-pool name is its own path segment,
// and PathEscape leaves ".." alone. pveproxy reads it literally, but behind a normalising
// proxy DELETE /nodes/{node}/disks/zfs/.. lands on /nodes/{node}/disks. PVE has no DELETE
// there (501), but that is PVE's routing table, not this code: the guard refuses before
// anything is sent.
func TestDiskPoolNamesRejectPathTraversal(t *testing.T) {
	const node = "pve-01"

	tests := []struct {
		name string
		call func(*Client, string) (string, error)
	}{
		{"DeleteNodeZFSPool", func(c *Client, seg string) (string, error) {
			return c.DeleteNodeZFSPool(context.Background(), node, seg, false, false)
		}},
		{"DeleteNodeLVM", func(c *Client, seg string) (string, error) {
			return c.DeleteNodeLVM(context.Background(), node, seg, false, false)
		}},
		{"DeleteNodeLVMThin", func(c *Client, seg string) (string, error) {
			return c.DeleteNodeLVMThin(context.Background(), node, seg, "vg0", false, false)
		}},
	}

	for _, tt := range tests {
		for _, seg := range []string{"", "..", ".", "../..", "tank/../other"} {
			t.Run(tt.name+"/"+segLabel(seg), func(t *testing.T) {
				var reached bool
				srv := newTestServer(t, map[string]http.HandlerFunc{
					"/": func(w http.ResponseWriter, r *http.Request) {
						reached = true
						jsonResponse(w, "UPID:"+node+":00001234:00000000:68000000:zfsdestroy:tank:root@pam:")
					},
				})
				defer srv.Close()

				_, err := tt.call(newTestClient(t, srv.URL), seg)
				if !errors.Is(err, ErrInvalidInput) {
					t.Errorf("err = %v, want ErrInvalidInput", err)
				}
				if reached {
					t.Error("the request was sent; a rejected segment must never reach the node")
				}
			})
		}
	}
}

// segLabel names an empty segment so the subtest does not end in a bare slash.
func segLabel(seg string) string {
	if seg == "" {
		return "empty"
	}
	return seg
}

// A volume group's physical volumes are its children in Proxmox's answer
// (pve-storage API2/Disks/LVM.pm index, from vgs' pv_name, pv_size and
// pv_free); they were kept only as a count.
func TestGetNodeLVMKeepsThePhysicalVolumes(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes/pve-01/disks/lvm": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, map[string]any{"leaf": 0, "children": []any{map[string]any{
				"name": "store02", "size": 1000, "free": 400, "lvcount": 2, "leaf": 0,
				"children": []any{
					map[string]any{"name": "/dev/sdb", "size": 600, "free": 0, "leaf": 1},
					map[string]any{"name": "/dev/sdc1", "size": 400, "free": 400, "leaf": 1},
				},
			}}})
		},
	})
	defer srv.Close()

	got, err := newTestClient(t, srv.URL).GetNodeLVM(context.Background(), "pve-01")
	want := []LVMVolumeGroup{{Name: "store02", Size: 1000, Free: 400, PVCount: 2, LVCount: 2,
		PVs: []LVMPhysicalVolume{{Name: "/dev/sdb", Size: 600}, {Name: "/dev/sdc1", Size: 400, Free: 400}}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("GetNodeLVM = %+v, %v; want %+v", got, err, want)
	}
}
