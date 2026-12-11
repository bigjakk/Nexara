package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// TestGuestConfigAuditRow drives the real guest config writes over blockJobsDB.
// Proxmox receives a secret as sent, and the audit row every Viewer can read
// keeps its key with "(set)", or "(cleared)" when sent empty, in its place (a
// cloud-init password was kept there in plain text). changed holds what the
// write moved, the config read before and after it as the observer reads it: a
// disk re-sent in the text qemu-server rewrites, a revert that leaves its value
// and a password the reading masks name nothing. When a read fails it holds
// every key sent (fields_unverified).
func TestGuestConfigAuditRow(t *testing.T) {
	t.Parallel()
	const probe = "PROBE-GUEST-SECRET-NOT-A-REAL-VALUE"
	vmConfig, ctConfig := clusterScope+"/vms/:vm_id/config", clusterScope+"/containers/:ct_id/config"
	qemu, lxc := "/api2/json/nodes/pve-01/qemu/101/config", "/api2/json/nodes/pve-01/lxc/101/config"
	disk := "local-lvm:vm-101-disk-0,size=32G"
	for _, tt := range []struct {
		name, route, fields, before, after, details string
		form                                        url.Values
	}{
		{"a cloud-init password", vmConfig, `{"cipassword":"` + probe + `","ciuser":"user01"}`,
			`{"data":{"ciuser":"user01","cipassword":"**********","digest":"d1"}}`,
			`{"data":{"ciuser":"user01","cipassword":"**********","digest":"d2"}}`,
			`{"changed":[],"fields":{"cipassword":"(set)","ciuser":"user01"}}`,
			url.Values{"cipassword": {probe}, "ciuser": {"user01"}}},
		{"a cloud-init password sent empty", vmConfig, `{"cipassword":""}`,
			`{"data":{"cipassword":"**********"}}`, `{"data":{}}`,
			`{"changed":["cipassword"],"fields":{"cipassword":"(cleared)"}}`, url.Values{"cipassword": {""}}},
		{"a container's password", ctConfig, `{"password":"` + probe + `","onboot":"1"}`,
			`{"data":{"onboot":1}}`, `{"data":{"onboot":1}}`, `{"changed":[],"fields":{"onboot":"1","password":"(set)"}}`,
			url.Values{"password": {probe}, "onboot": {"1"}}},
		{"a disk re-sent as qemu-server rewrites it", vmConfig, `{"scsi0":"file=` + disk + `","memory":"4096"}`,
			`{"data":{"scsi0":"` + disk + `","memory":2048}}`, `{"data":{"scsi0":"` + disk + `","memory":4096}}`,
			`{"changed":["memory"],"fields":{"memory":"4096","scsi0":"file=` + disk + `"}}`,
			url.Values{"scsi0": {"file=" + disk}, "memory": {"4096"}}},
		{"a revert that leaves its value", vmConfig, `{"revert":"memory"}`,
			`{"data":{"memory":2048}}`, `{"data":{"memory":2048}}`, `{"changed":[],"fields":{"revert":"memory"}}`,
			url.Values{"revert": {"memory"}}},
		{"a container revert, whose digest a Viewer must not read", ctConfig, `{"revert":"tty","digest":"d1"}`,
			`{"data":{"tty":2}}`, `{"data":{"tty":2}}`, `{"changed":[],"fields":{"revert":"tty"}}`,
			url.Values{"revert": {"tty"}, "digest": {"d1"}}},
		{"a config that cannot be read first", vmConfig, `{"memory":"2048","delete":"description"}`, ``, ``,
			`{"changed":["description","memory"],"fields":{"delete":"description","memory":"2048"},"fields_unverified":true}`,
			url.Values{"memory": {"2048"}, "delete": {"description"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &accessUpdatePVE{}
			read := qemu
			if tt.route == ctConfig {
				read = lxc
			}
			if tt.before == "" {
				pve.refuse(http.MethodGet+" "+read, http.StatusInternalServerError, `{"data":null}`)
			} else {
				pve.replyEach(http.MethodGet+" "+read, tt.before, tt.after)
			}
			store := newClusterStore(t, pve.serve(t), "", "")
			nodeID, guestID := uuid.New(), uuid.New()
			guestType, resourceType := "qemu", "vm"
			if tt.route == ctConfig {
				guestType, resourceType = "lxc", "container"
			}
			d := blockJobsDB{
				accessUpdateDB: store,
				vm:             db.Vm{ID: guestID, ClusterID: store.cluster.ID, NodeID: nodeID, Vmid: 101, Type: guestType},
				node:           db.Node{ID: nodeID, ClusterID: store.cluster.ID, Name: "pve-01"},
			}
			queries := db.New(d)
			handler := handlers.NewVMHandler(queries, accessUpdateEncKey, nil).SetVMConfig
			if tt.route == ctConfig {
				handler = handlers.NewContainerHandler(queries, accessUpdateEncKey, nil).SetContainerConfig
			}
			app := mountReal(t, stubAuth(grantsOf("manage:vm", "manage:container")),
				realRoute{fiber.MethodPut, tt.route, handler})

			target := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", guestID.String(),
				":ct_id", guestID.String()).Replace(tt.route)
			req := jsonRequest(http.MethodPut, target, `{"fields":`+tt.fields+`}`)
			req.Header.Set("X-Test-User", "yes")
			requireAudited(t, app, pve, store, req, auditWant{
				status: fiber.StatusOK, method: http.MethodPut, path: read, read: read, after: read, form: tt.form,
				audit: auditRow(resourceType, guestID.String(), "config_update", tt.details),
				never: []string{probe},
			})
		})
	}
}

// A VM's config read gives the digest, the hash of a file that can hold a
// cipassword, only to a caller who may save the config.
func TestVMConfigReadWithholdsTheDigestFromViewers(t *testing.T) {
	t.Parallel()
	route := clusterScope + "/vms/:vm_id/config"
	for _, tt := range []struct {
		name   string
		grants []string
		digest string // "" when withheld
	}{
		{"a viewer", []string{"view:vm"}, ""},
		{"whoever may change it", []string{"view:vm", "manage:vm"}, "d1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &accessUpdatePVE{}
			pve.replyEach(http.MethodGet+" /api2/json/nodes/pve-01/qemu/101/config",
				`{"data":{"name":"linux01","memory":2048,"digest":"d1"}}`)
			store := newClusterStore(t, pve.serve(t), "", "")
			nodeID, vmID := uuid.New(), uuid.New()
			queries := db.New(blockJobsDB{
				accessUpdateDB: store,
				vm:             db.Vm{ID: vmID, ClusterID: store.cluster.ID, NodeID: nodeID, Vmid: 101, Type: "qemu"},
				node:           db.Node{ID: nodeID, ClusterID: store.cluster.ID, Name: "pve-01"},
			})
			app := mountReal(t, stubAuth(grantsOf(tt.grants...)), realRoute{fiber.MethodGet, route,
				handlers.NewVMHandler(queries, accessUpdateEncKey, nil).GetVMConfig})

			target := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", vmID.String()).Replace(route)
			status, _, answer := sendFull(t, app, authedRequest(http.MethodGet, target))
			var got struct {
				Name   string `json:"name"`
				Digest string `json:"digest"`
			}
			if status != fiber.StatusOK || json.Unmarshal(answer, &got) != nil {
				t.Fatalf("status %d, answer %s", status, answer)
			}
			if got.Name != "linux01" || got.Digest != tt.digest {
				t.Errorf("answer %s, want the config with digest %q", answer, tt.digest)
			}
		})
	}
}

// A container's env (an OCI application container's environment, where its
// secrets go) reaches only a caller who may change its configuration, as
// Proxmox shows it only to VM.Config.Options: Nexara's token reads it either
// way, and the live read gave it to every view:container holder. Nor does the
// digest, a SHA1 over the whole file, env included, which would test a guess.
func TestContainerConfigReadMasksEnv(t *testing.T) {
	t.Parallel()
	const probe = "PROBE-ENV-SECRET-NOT-A-REAL-VALUE"
	route := clusterScope + "/containers/:ct_id/config"
	for _, tt := range []struct {
		name   string
		grants []string
		env    any
		raw    bool   // the env is a hand-written lxc.environment line, which Proxmox lists under "lxc"
		noEnv  bool   // the read has none (queued for removal, or only a snapshot holds it), the file may
		digest string // "" when withheld
	}{
		{"a viewer", []string{"view:container"}, "**********", false, false, ""},
		{"a viewer, the read showing no env", []string{"view:container"}, nil, false, true, ""},
		{"whoever may change it", []string{"view:container", "manage:container"}, "API_TOKEN=" + probe, false, false, "d1"},
		{"a viewer, of a plain lxc.environment line", []string{"view:container"}, "**********", true, false, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &accessUpdatePVE{}
			data := `"env":"API_TOKEN=` + probe + `"`
			if tt.raw {
				data = `"lxc":[["lxc.environment","API_TOKEN=` + probe + `"]]`
			}
			if tt.noEnv {
				data = `"memory":512`
			}
			pve.replyEach(http.MethodGet+" /api2/json/nodes/pve-01/lxc/101/config",
				`{"data":{"hostname":"linux01",`+data+`,"digest":"d1"}}`)
			store := newClusterStore(t, pve.serve(t), "", "")
			nodeID, ctID := uuid.New(), uuid.New()
			queries := db.New(blockJobsDB{
				accessUpdateDB: store,
				vm:             db.Vm{ID: ctID, ClusterID: store.cluster.ID, NodeID: nodeID, Vmid: 101, Type: "lxc"},
				node:           db.Node{ID: nodeID, ClusterID: store.cluster.ID, Name: "pve-01"},
			})
			app := mountReal(t, stubAuth(grantsOf(tt.grants...)), realRoute{fiber.MethodGet, route,
				handlers.NewContainerHandler(queries, accessUpdateEncKey, nil).GetContainerConfig})

			target := strings.NewReplacer(":cluster_id", testClusterID, ":ct_id", ctID.String()).Replace(route)
			status, _, answer := sendFull(t, app, authedRequest(http.MethodGet, target))
			var got struct {
				Env      any        `json:"env"`
				Hostname string     `json:"hostname"`
				LXC      [][]string `json:"lxc"`
				Digest   string     `json:"digest"`
			}
			if status != fiber.StatusOK || json.Unmarshal(answer, &got) != nil {
				t.Fatalf("status %d, answer %s", status, answer)
			}
			env := got.Env
			if tt.raw && len(got.LXC) == 1 && len(got.LXC[0]) == 2 {
				env = got.LXC[0][1]
			}
			if env != tt.env || got.Hostname != "linux01" || got.Digest != tt.digest {
				t.Errorf("answer %s, want env %q and digest %q beside the rest", answer, tt.env, tt.digest)
			}
		})
	}
}

// A config write may name a volume the guest has, not another guest's or an
// import source's, which the API token could attach as a disk or a CD, nor park
// one as an unused disk to attach later. The check reads the guest's config
// first; a read that fails refuses (502).
func TestGuestConfigWriteNamesOnlyItsOwnVolumes(t *testing.T) {
	t.Parallel()
	vmConfig, ctConfig := clusterScope+"/vms/:vm_id/config", clusterScope+"/containers/:ct_id/config"
	own := `{"data":{"scsi0":"store01:vm-101-disk-0,size=32G","unused0":"store01:vm-101-disk-1"}}`
	for _, tt := range []struct {
		name, route, fields, before string
		status                      int
	}{
		{"its unused disk, attached", vmConfig, `{"scsi1":"store01:vm-101-disk-1"}`, own, fiber.StatusOK},
		{"another guest's disk", vmConfig, `{"scsi1":"store01:vm-102-disk-0"}`, own, fiber.StatusBadRequest},
		{"another guest's volume as a mount point", ctConfig, `{"mp1":"store01:vm-102-disk-0,mp=/mnt"}`, own,
			fiber.StatusBadRequest},
		{"another guest's volume as a container's unused disk", ctConfig, `{"unused1":"store01:vm-102-disk-0"}`, own,
			fiber.StatusBadRequest},
		{"a volume when the config cannot be read", vmConfig, `{"scsi1":"store01:vm-101-disk-1"}`, "",
			fiber.StatusBadGateway},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &accessUpdatePVE{}
			guestType, read := "qemu", "/api2/json/nodes/pve-01/qemu/101/config"
			if tt.route == ctConfig {
				guestType, read = "lxc", "/api2/json/nodes/pve-01/lxc/101/config"
			}
			if tt.before == "" {
				pve.refuse(http.MethodGet+" "+read, http.StatusInternalServerError, `{"data":null}`)
			} else {
				pve.replyEach(http.MethodGet+" "+read, tt.before, tt.before)
			}
			store := newClusterStore(t, pve.serve(t), "", "")
			nodeID, guestID := uuid.New(), uuid.New()
			queries := db.New(blockJobsDB{
				accessUpdateDB: store,
				vm:             db.Vm{ID: guestID, ClusterID: store.cluster.ID, NodeID: nodeID, Vmid: 101, Type: guestType},
				node:           db.Node{ID: nodeID, ClusterID: store.cluster.ID, Name: "pve-01"},
			})
			handler := handlers.NewVMHandler(queries, accessUpdateEncKey, nil).SetVMConfig
			if tt.route == ctConfig {
				handler = handlers.NewContainerHandler(queries, accessUpdateEncKey, nil).SetContainerConfig
			}
			app := mountReal(t, stubAuth(grantsOf("manage:vm", "manage:container")),
				realRoute{fiber.MethodPut, tt.route, handler})
			target := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", guestID.String(),
				":ct_id", guestID.String()).Replace(tt.route)
			req := jsonRequest(http.MethodPut, target, `{"fields":`+tt.fields+`}`)
			req.Header.Set("X-Test-User", "yes")
			status, _ := send(t, app, req)
			wrote := slices.ContainsFunc(pve.lines(), func(l string) bool { return !strings.HasPrefix(l, "GET ") })
			if status != tt.status || wrote != (tt.status == fiber.StatusOK) {
				t.Errorf("answered %d and wrote %v (%v); want %d, a write only on 200", status, wrote, pve.lines(), tt.status)
			}
		})
	}
}

// Mount ISO with two CD drives and a cloud-init drive: the named drive is the
// one written, with its other options kept; ide2 (cloud-init) is not touched.
func TestChangeMediaWritesTheNamedDrive(t *testing.T) {
	t.Parallel()
	const read = "/api2/json/nodes/pve-01/qemu/101/config"
	pve := &accessUpdatePVE{}
	pve.reply("GET "+read, `{"data":{"ide2":"store01:vm-101-cloudinit,media=cdrom","ide3":"none,media=cdrom","sata0":"none,media=cdrom,size=100M"}}`)
	store := newClusterStore(t, pve.serve(t), "", "")
	nodeID, guestID := uuid.New(), uuid.New()
	queries := db.New(blockJobsDB{
		accessUpdateDB: store,
		vm:             db.Vm{ID: guestID, ClusterID: store.cluster.ID, NodeID: nodeID, Vmid: 101, Type: "qemu"},
		node:           db.Node{ID: nodeID, ClusterID: store.cluster.ID, Name: "pve-01"},
	})
	route := clusterScope + "/vms/:vm_id/media"
	app := mountReal(t, stubAuth(grantsOf("execute:vm")),
		realRoute{fiber.MethodPost, route, handlers.NewVMHandler(queries, accessUpdateEncKey, nil).ChangeMedia})
	target := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", guestID.String()).Replace(route)
	req := jsonRequest(http.MethodPost, target, `{"volid":"store01:iso/linux01.iso","device":"sata0"}`)
	req.Header.Set("X-Test-User", "yes")
	requireAudited(t, app, pve, store, req, auditWant{
		status: fiber.StatusOK, method: http.MethodPut, path: read, read: read,
		form:  url.Values{"sata0": {"store01:iso/linux01.iso,media=cdrom,size=100M"}},
		audit: auditRow("vm", guestID.String(), "media_mount", `{"device":"sata0","volid":"store01:iso/linux01.iso"}`),
	})
}

// A container's queued changes carry its env like the config read does, so a
// caller without manage:container gets it masked in the value, the queued value
// and the removal marker (which reads as a queued change); the rest is as sent.
func TestContainerPendingMasksEnv(t *testing.T) {
	t.Parallel()
	const probe = "PROBE-ENV-SECRET-NOT-A-REAL-VALUE"
	route := clusterScope + "/containers/:ct_id/pending"
	rows := `{"key":"digest","value":"d1"},{"key":"tty","value":"2","pending":"3"},` +
		`{"key":"env","value":"A=` + probe + `","pending":"A=` + probe + `-2"},` +
		`{"key":"lxc.environment.runtime","value":"B=` + probe + `","delete":1}`
	for _, tt := range []struct {
		name, grants, want string
	}{
		{"a viewer", "view:container", `{"items":[{"key":"tty","value":"2","pending":"3"},` +
			`{"key":"env","value":"**********","pending":"**********"},` +
			`{"key":"lxc.environment.runtime","value":"**********","pending":"**********"}],"total":3}`},
		{"whoever may change it", "manage:container", `{"items":[{"key":"tty","value":"2","pending":"3"},` +
			`{"key":"env","value":"A=` + probe + `","pending":"A=` + probe + `-2"},` +
			`{"key":"lxc.environment.runtime","value":"B=` + probe + `","delete":1}],"total":3}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &accessUpdatePVE{}
			pve.replyEach(http.MethodGet+" /api2/json/nodes/pve-01/lxc/101/pending", `{"data":[`+rows+`]}`)
			store := newClusterStore(t, pve.serve(t), "", "")
			nodeID, ctID := uuid.New(), uuid.New()
			queries := db.New(blockJobsDB{
				accessUpdateDB: store,
				vm:             db.Vm{ID: ctID, ClusterID: store.cluster.ID, NodeID: nodeID, Vmid: 101, Type: "lxc"},
				node:           db.Node{ID: nodeID, ClusterID: store.cluster.ID, Name: "pve-01"},
			})
			grants := []string{"view:container"}
			if tt.grants != "view:container" {
				grants = append(grants, tt.grants)
			}
			app := mountReal(t, stubAuth(grantsOf(grants...)), realRoute{fiber.MethodGet, route,
				handlers.NewContainerHandler(queries, accessUpdateEncKey, nil).GetCTPending})
			target := strings.NewReplacer(":cluster_id", testClusterID, ":ct_id", ctID.String()).Replace(route)
			status, _, answer := sendFull(t, app, authedRequest(http.MethodGet, target))
			if status != fiber.StatusOK || strings.TrimSpace(string(answer)) != tt.want {
				t.Errorf("answered %d %s, want %s", status, answer, tt.want)
			}
		})
	}
}
