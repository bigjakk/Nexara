package handlers

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/events"
)

// The fake answers in the shape of proxmox-backup's DiskUsageInfo: kebab-case
// keys, null for what PBS could not read, partitions only when asked for.
const (
	pbsDiskSDA = `{"name":"sda","used":"partitions","disk-type":"ssd","status":"passed","wearout":98.0,` +
		`"vendor":"ATA","model":"disk01","wwn":null,"size":107374182400,"serial":"SN0001","gpt":true,` +
		`"devpath":"/dev/sda","rpm":null,"partitions":[` +
		`{"name":"sda1","used":"filesystem","mounted":true,"filesystem":"ext4","devpath":"/dev/sda1",` +
		`"size":1073741824,"gpt":true,"uuid":"00000000-0000-0000-0000-000000000001"}]}`
	pbsDiskSDB = `{"name":"sdb","used":"unused","disk-type":"hdd","status":"unknown","wearout":null,` +
		`"vendor":null,"model":null,"wwn":null,"size":1073741824,"serial":null,"gpt":false,` +
		`"devpath":"/dev/sdb","rpm":7200,"partitions":[]}`
)

// DatastoreMountInfo and ZpoolListItem as PBS serializes them; the zpool detail is
// zpool_details' tree (the pool's `zpool status` fields, then its vdevs).
const (
	pbsDirectoryList = `[{"unitfile":"/etc/systemd/system/mnt-datastore-store01.mount","name":"store01",` +
		`"path":"/mnt/datastore/store01","device":"/dev/disk/by-uuid/00000000-0000-0000-0000-000000000002",` +
		`"removable":false,"filesystem":"ext4","options":"defaults"},` +
		`{"unitfile":"datastore config","name":"store02","path":"/mnt/datastore/store02",` +
		`"device":"/dev/disk/by-uuid/00000000-0000-0000-0000-000000000003","removable":true,"filesystem":null,"options":null}]`
	pbsZpoolList   = `[{"name":"pool01","health":"ONLINE","size":10737418240,"alloc":1048576,"free":10736369664,"frag":0,"dedup":1.0}]`
	pbsZpoolDetail = `{"name":"pool01","state":"ONLINE","scan":"none requested","errors":"No known data errors","lvl":0,` +
		`"leaf":false,"children":[{"name":"mirror-0","lvl":1,"state":"ONLINE","read":0,"write":0,"cksum":0,"leaf":false,` +
		`"children":[{"name":"sdb","lvl":2,"state":"ONLINE","read":0,"write":0,"cksum":0,"leaf":true}]}]}`
	pbsZpoolDetailOut = `{"name":"pool01","state":"ONLINE","scan":"none requested","status":null,"action":null,` +
		`"errors":"No known data errors","children":[{"name":"mirror-0","state":"ONLINE","read":0,"write":0,"cksum":0,` +
		`"msg":null,"leaf":false,"children":[{"name":"sdb","state":"ONLINE","read":0,"write":0,"cksum":0,"msg":null,` +
		`"leaf":true,"children":null}]}]}`
)

func pbsDisksMirror(t *testing.T) map[string]apischema.Properties {
	t.Helper()
	disk := apischema.Property{Type: apischema.String}
	flag := apischema.Property{Type: apischema.Boolean, Optional: true}
	return map[string]apischema.Properties{
		"list": compiledMirror(t, apischema.Properties{
			"include_partitions": flag, "skip_smart": flag,
			"usage_type": {Type: apischema.String, Optional: true, Enum: []string{"unused", "mounted"}},
		}),
		"smart": compiledMirror(t, apischema.Properties{"disk": disk, "healthonly": flag}),
		"gpt": compiledMirror(t, apischema.Properties{
			"disk": disk, "uuid": {Type: apischema.String, Optional: true},
		}),
		"wipe": compiledMirror(t, apischema.Properties{"disk": disk}),
		"dir": compiledMirror(t, apischema.Properties{
			"name": disk, "disk": disk, "filesystem": {Type: apischema.String, Optional: true},
			"add_datastore": flag, "removable_datastore": flag,
		}),
		"dirDelete": compiledMirror(t, apischema.Properties{"name": disk}),
		"zfs": compiledMirror(t, apischema.Properties{
			"name": disk, "devices": {Type: apischema.Array, Items: &disk}, "raidlevel": disk,
			"ashift": {Type: apischema.Integer, Optional: true}, "compression": {Type: apischema.String, Optional: true},
			"recordsize": {Type: apischema.String, Optional: true}, "add_datastore": flag,
		}),
		"zfsGet": compiledMirror(t, apischema.Properties{"name": disk}),
	}
}

func mountPBSDisks(t *testing.T, h *pbsUPIDHarness) {
	t.Helper()
	m := pbsDisksMirror(t)
	h.mount(http.MethodGet, "/node/disks", m["list"], h.handler.ListPBSDisks)
	h.mount(http.MethodGet, "/node/disks/smart", m["smart"], h.handler.GetPBSDiskSMART)
	h.mount(http.MethodPost, "/node/disks/initgpt", m["gpt"], h.handler.InitPBSDiskGPT)
	h.mount(http.MethodPut, "/node/disks/wipedisk", m["wipe"], h.handler.WipePBSDisk)
	h.mount(http.MethodGet, "/node/disks/directory", nil, h.handler.ListPBSDirectories)
	h.mount(http.MethodPost, "/node/disks/directory", m["dir"], h.handler.CreatePBSDirectory)
	h.mount(http.MethodDelete, "/node/disks/directory/:name", m["dirDelete"], h.handler.DeletePBSDirectory)
	h.mount(http.MethodGet, "/node/disks/zfs", nil, h.handler.ListPBSZpools)
	h.mount(http.MethodGet, "/node/disks/zfs/:name", m["zfsGet"], h.handler.GetPBSZpool)
	h.mount(http.MethodPost, "/node/disks/zfs", m["zfs"], h.handler.CreatePBSZpool)
}

// Each route reaches PBS's own call with only what the caller named, answers in
// PBS's names, and the two that start a task track it.
func TestPBSDiskRoutesReachPBS(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, method, path, body, answer string
		suffix                           string
		audit                            string
		wantTarget                       string
		wantForm                         url.Values
		wantBody                         string
		tracked                          bool
	}{
		{name: "list", suffix: "/disks/list", method: http.MethodGet, path: "/node/disks?include_partitions=true&usage_type=unused",
			answer: `[` + pbsDiskSDB + `]`, wantTarget: "/api2/json/nodes/localhost/disks/list?include-partitions=true&usage-type=unused",
			wantBody: `{"items":[` + pbsDiskSDB + `],"total":1}`},
		{name: "smart", suffix: "/disks/smart", method: http.MethodGet, path: "/node/disks/smart?disk=sda&healthonly=true",
			answer:     `{"status":"passed","wearout":null,"attributes":[]}`,
			wantTarget: "/api2/json/nodes/localhost/disks/smart?disk=sda&healthonly=true",
			wantBody:   `{"status":"passed","wearout":null,"attributes":[]}`},
		{name: "initgpt", audit: "pbs_disk_gpt_initialized", suffix: "/disks/initgpt", method: http.MethodPost, path: "/node/disks/initgpt", body: `{"disk":"sdb"}`,
			answer: `"` + pbsUPIDSample + `"`, wantTarget: "/api2/json/nodes/localhost/disks/initgpt",
			wantForm: url.Values{"disk": {"sdb"}}, wantBody: `{"upid":"` + pbsUPIDSample + `"}`, tracked: true},
		{name: "wipe", audit: "pbs_disk_wiped", suffix: "/disks/wipedisk", method: http.MethodPut, path: "/node/disks/wipedisk", body: `{"disk":"sdb"}`,
			answer: `"` + pbsUPIDSample + `"`, wantTarget: "/api2/json/nodes/localhost/disks/wipedisk",
			wantForm: url.Values{"disk": {"sdb"}}, wantBody: `{"upid":"` + pbsUPIDSample + `"}`, tracked: true},
		{name: "directory list", suffix: "/disks/directory", method: http.MethodGet, path: "/node/disks/directory",
			answer: pbsDirectoryList, wantTarget: "/api2/json/nodes/localhost/disks/directory",
			wantBody: `{"items":` + pbsDirectoryList + `,"total":2}`},
		{name: "directory create", audit: "pbs_directory_created", suffix: "/disks/directory", method: http.MethodPost, path: "/node/disks/directory",
			body:   `{"name":"store01","disk":"sdb","filesystem":"xfs","add_datastore":true,"removable_datastore":true}`,
			answer: `"` + pbsUPIDSample + `"`, wantTarget: "/api2/json/nodes/localhost/disks/directory",
			wantForm: url.Values{"name": {"store01"}, "disk": {"sdb"}, "filesystem": {"xfs"},
				"add-datastore": {"true"}, "removable-datastore": {"true"}},
			wantBody: `{"upid":"` + pbsUPIDSample + `"}`, tracked: true},
		{name: "directory remove", audit: "pbs_directory_removed", suffix: "/disks/directory/store01", method: http.MethodDelete, path: "/node/disks/directory/store01",
			answer: `null`, wantTarget: "/api2/json/nodes/localhost/disks/directory/store01", wantBody: `{"status":"removed"}`},
		{name: "zfs list", suffix: "/disks/zfs", method: http.MethodGet, path: "/node/disks/zfs",
			answer: pbsZpoolList, wantTarget: "/api2/json/nodes/localhost/disks/zfs",
			wantBody: `{"items":` + pbsZpoolList + `,"total":1}`},
		{name: "zfs detail", suffix: "/disks/zfs/pool01", method: http.MethodGet, path: "/node/disks/zfs/pool01",
			answer: pbsZpoolDetail, wantTarget: "/api2/json/nodes/localhost/disks/zfs/pool01", wantBody: pbsZpoolDetailOut},
		{name: "zfs create", audit: "pbs_zpool_created", suffix: "/disks/zfs", method: http.MethodPost, path: "/node/disks/zfs",
			body: `{"name":"pool01","devices":["sdb","sdc"],"raidlevel":"mirror","ashift":13,"compression":"lz4",` +
				`"recordsize":"128k","add_datastore":true}`,
			answer: `"` + pbsUPIDSample + `"`, wantTarget: "/api2/json/nodes/localhost/disks/zfs",
			wantForm: url.Values{"name": {"pool01"}, "devices": {"sdb,sdc"}, "raidlevel": {"mirror"}, "ashift": {"13"},
				"compression": {"lz4"}, "recordsize": {"128k"}, "add-datastore": {"true"}},
			wantBody: `{"upid":"` + pbsUPIDSample + `"}`, tracked: true},
		{name: "zfs create names only what is set", audit: "pbs_zpool_created", suffix: "/disks/zfs", method: http.MethodPost, path: "/node/disks/zfs",
			body:   `{"name":"pool01","devices":["sdb"],"raidlevel":"single"}`,
			answer: `"` + pbsUPIDSample + `"`, wantTarget: "/api2/json/nodes/localhost/disks/zfs",
			wantForm: url.Values{"name": {"pool01"}, "devices": {"sdb"}, "raidlevel": {"single"}},
			wantBody: `{"upid":"` + pbsUPIDSample + `"}`, tracked: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			mountPBSDisks(t, h)
			// The wipe asks the list first; sdb is unused there.
			h.answer(http.MethodGet, "/disks/list", pbsData(`[`+pbsDiskSDB+`]`))
			h.answer(tt.method, tt.suffix, pbsData(tt.answer))
			status, body := h.call(t, tt.method, tt.path, tt.body)
			if status != http.StatusOK || !jsonEqual(body, tt.wantBody) {
				t.Fatalf("%d %s, want 200 %s", status, body, tt.wantBody)
			}
			calls := h.capture.received()
			last := calls[len(calls)-1]
			if last.Method != tt.method || last.Target != tt.wantTarget {
				t.Fatalf("PBS saw %v, want %s %s last", calls, tt.method, tt.wantTarget)
			}
			if tt.wantForm != nil && !reflect.DeepEqual(last.Form, tt.wantForm) {
				t.Errorf("PBS was sent %v, want %v", last.Form, tt.wantForm)
			}
			audits := h.dbtx.auditInserts(t)
			if (tt.audit == "") != (len(audits) == 0) || (tt.audit != "" && audits[0].Action != tt.audit) {
				t.Errorf("audit rows %+v, want one %q", audits, tt.audit)
			}
			if got := len(h.dbtx.queried("InsertPBSTaskHistory")); (got == 1) != tt.tracked {
				t.Errorf("tracked task rows = %d, want tracked=%v", got, tt.tracked)
			}
		})
	}
}

// Wipe Disk asks delete:backup beyond delete:pbs unless a fresh read says the
// disk is unused; a read that fails counts as in use (PLAN-C Decision 9).
func TestWipePBSDiskNeedsDeleteBackupWhenInUse(t *testing.T) {
	t.Parallel()
	listUnused := pbsData(`[` + pbsDiskSDB + `]`)
	listUsed := pbsData(`[` + pbsDiskSDA + `,` + pbsDiskSDB + `]`)
	listFails := pbsRefusal(http.StatusForbidden, "permission check failed.")
	for _, tt := range []struct {
		name   string
		disk   string
		list   pbsAnswer
		grants []string
		want   int
	}{
		{"unused disk: delete:pbs is enough", "sdb", listUnused, []string{"delete:pbs"}, http.StatusOK},
		{"disk with partitions", "sda", listUsed, []string{"delete:pbs"}, http.StatusForbidden},
		{"disk with partitions, delete:backup held", "sda", listUsed, []string{"delete:pbs", "delete:backup"}, http.StatusOK},
		{"a mounted partition", "sda1", listUsed, []string{"delete:pbs"}, http.StatusForbidden},
		{"a disk the list lacks", "sdc", listUnused, []string{"delete:pbs"}, http.StatusForbidden},
		{"the list cannot be read", "sdb", listFails, []string{"delete:pbs"}, http.StatusForbidden},
		{"the list cannot be read, delete:backup held", "sdb", listFails, []string{"delete:pbs", "delete:backup"}, http.StatusOK},
		{"no delete:pbs", "sdb", listUnused, []string{"delete:backup"}, http.StatusForbidden},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			h.engine = newGrantEngine(tt.grants...)
			mountPBSDisks(t, h)
			h.answer(http.MethodGet, "/disks/list", tt.list)
			h.answer(http.MethodPut, "/disks/wipedisk", pbsData(`"`+pbsUPIDSample+`"`))

			status, body := h.call(t, http.MethodPut, "/node/disks/wipedisk", `{"disk":"`+tt.disk+`"}`)
			if status != tt.want {
				t.Fatalf("status %d (%s), want %d", status, body, tt.want)
			}
			wiped := 0
			for _, call := range h.capture.received() {
				if call.Method == http.MethodPut {
					wiped++
				}
			}
			if (tt.want == http.StatusOK) != (wiped == 1) {
				t.Errorf("PBS saw %d wipes on a %d answer", wiped, status)
			}
		})
	}
}

// The reads that run smartctl get the long bound, the others the short one:
// PBS has no timeout of its own, and a spun-down disk stalls it.
func TestPBSDiskReadsRunningSMARTGetTheLongBound(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	app := fiber.New()
	app.Get("/", func(c fiber.Ctx) error {
		for _, tt := range []struct {
			withSMART bool
			longer    bool
		}{{true, true}, {false, false}} {
			ctx, cancel := h.handler.diskReadContext(c, tt.withSMART)
			deadline, _ := ctx.Deadline()
			cancel()
			if got := time.Until(deadline) > 30*time.Second; got != tt.longer {
				t.Errorf("withSMART=%v: bound over 30s = %v, want %v", tt.withSMART, got, tt.longer)
			}
		}
		return nil
	})
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/", nil))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
}

// PBS removes the mount unit before it unmounts, so a busy mount is a removal
// PBS then refuses: it is audited as partial and announced, and the refusal is
// answered. A refusal before anything went (a datastore uses the path) is not.
func TestDeletePBSDirectoryAuditsAPartialRemoval(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, refusal string
		wantAudit     bool
	}{
		{"busy mount", "Could not umount '/mnt/datastore/store01' since it is busy. It will stay mounted " +
			"until the next reboot or until unmounted manually!", true},
		{"in use by a datastore", "Can't remove '/mnt/datastore/store01' since it's required by datastore 'datastore01'", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			mountPBSDisks(t, h)
			h.answer(http.MethodDelete, "/disks/directory/store01", pbsRefusal(http.StatusBadRequest, tt.refusal))

			status, body := h.call(t, http.MethodDelete, "/node/disks/directory/store01", "")
			if status < 400 {
				t.Fatalf("status %d (%s), want PBS's refusal answered", status, body)
			}
			audits := h.dbtx.auditInserts(t)
			if !tt.wantAudit {
				if len(audits) != 0 {
					t.Errorf("audit rows %+v, want none", audits)
				}
				return
			}
			if len(audits) != 1 || audits[0].Action != "pbs_directory_removed" ||
				!strings.Contains(string(audits[0].Details), `"partial":true`) {
				t.Fatalf("audit rows %+v, want one partial pbs_directory_removed", audits)
			}
			if !slices.ContainsFunc(h.published(t), func(ev events.Event) bool {
				return ev.Kind == events.KindPBSChange && ev.Action == "pbs_directory_removed"
			}) {
				t.Error("no pbs change event was published")
			}
		})
	}
}
