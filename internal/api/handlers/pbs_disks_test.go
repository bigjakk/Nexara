package handlers

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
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
	}
}

func mountPBSDisks(t *testing.T, h *pbsUPIDHarness) {
	t.Helper()
	m := pbsDisksMirror(t)
	h.mount(http.MethodGet, "/node/disks", m["list"], h.handler.ListPBSDisks)
	h.mount(http.MethodGet, "/node/disks/smart", m["smart"], h.handler.GetPBSDiskSMART)
	h.mount(http.MethodPost, "/node/disks/initgpt", m["gpt"], h.handler.InitPBSDiskGPT)
	h.mount(http.MethodPut, "/node/disks/wipedisk", m["wipe"], h.handler.WipePBSDisk)
}

// Each route reaches PBS's own call with only what the caller named, answers in
// PBS's names, and the two that start a task track it.
func TestPBSDiskRoutesReachPBS(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, method, path, body, answer string
		suffix                           string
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
		{name: "initgpt", suffix: "/disks/initgpt", method: http.MethodPost, path: "/node/disks/initgpt", body: `{"disk":"sdb"}`,
			answer: `"` + pbsUPIDSample + `"`, wantTarget: "/api2/json/nodes/localhost/disks/initgpt",
			wantForm: url.Values{"disk": {"sdb"}}, wantBody: `{"upid":"` + pbsUPIDSample + `"}`, tracked: true},
		{name: "wipe", suffix: "/disks/wipedisk", method: http.MethodPut, path: "/node/disks/wipedisk", body: `{"disk":"sdb"}`,
			answer: `"` + pbsUPIDSample + `"`, wantTarget: "/api2/json/nodes/localhost/disks/wipedisk",
			wantForm: url.Values{"disk": {"sdb"}}, wantBody: `{"upid":"` + pbsUPIDSample + `"}`, tracked: true},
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
