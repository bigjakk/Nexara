package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

func pbsRRDMirror(t *testing.T) apischema.Properties {
	t.Helper()
	return compiledMirror(t, apischema.Properties{
		"timeframe": {Type: apischema.String, Enum: []string{"hour", "day", "week", "month", "year", "decade"}},
		"cf":        {Type: apischema.String, Enum: []string{"MAX", "AVERAGE"}},
	})
}

// The RRD route sends timeframe and cf as given and answers PBS's points, a
// value PBS lacks staying absent; PBS's refusal names the Sys.Audit need.
func TestGetPBSNodeRRD(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	h.mount(http.MethodGet, "/rrd", pbsRRDMirror(t), h.handler.GetPBSNodeRRD)
	h.answer(http.MethodGet, "/nodes/localhost/rrd",
		pbsData(`[{"time":1700000000,"cpu":0.25,"io_ticks":3},{"time":1700000060,"cpu":0.5}]`),
		pbsRefusal(http.StatusForbidden, "permission check failed."),
	)

	status, body := h.call(t, http.MethodGet, "/rrd?timeframe=week&cf=MAX", "")
	if status != http.StatusOK || !strings.Contains(body, `"io_ticks":3`) || strings.Contains(body, `"memused"`) {
		t.Fatalf("%d %s", status, body)
	}
	if target := h.capture.only(t); target != "/api2/json/nodes/localhost/rrd?cf=MAX&timeframe=week" {
		t.Errorf("PBS was asked %q, want timeframe and cf as given", target)
	}

	status, body = h.call(t, http.MethodGet, "/rrd?timeframe=hour&cf=AVERAGE", "")
	if status != http.StatusForbidden || !strings.Contains(body, "Sys.Audit on /system/status") {
		t.Errorf("a refusal = %d %s, want 403 naming the status need", status, body)
	}
	if status, _ = h.call(t, http.MethodGet, "/rrd?timeframe=hour&cf=MIN", ""); status != http.StatusBadRequest {
		t.Errorf("cf=MIN = %d, want the schema's 400", status)
	}
}

// task builds one PBS task row for the summary tests: a status "" is a running
// task, which has no end.
func summaryTask(upid, typ, status string, start, end int64) string {
	row := fmt.Sprintf(`{"upid":%q,"node":"localhost","pid":1,"starttime":%d,"worker_type":%q,"user":"alice@pbs"`,
		upid, start, typ)
	if end > 0 {
		row += fmt.Sprintf(`,"endtime":%d`, end)
	}
	if status != "" {
		row += fmt.Sprintf(`,"status":%q`, status)
	}
	return row + "}"
}

func pbsSummaryMirror(t *testing.T) apischema.Properties {
	t.Helper()
	return compiledMirror(t, apischema.Properties{
		"days": {Type: apischema.Integer, Optional: true, Default: 30,
			Minimum: apischema.Ptr(1.0), Maximum: apischema.Ptr(60.0)},
	})
}

// The summary counts as PBS's Dashboard does: syncjob is sync, verificationjob
// verify, prunejob prune; a status other than OK or WARNINGS: is an error; a
// running task and an unknown one are not counted; the longest list is by
// duration, ties by upid.
func TestGetPBSTaskSummary(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	h.mount(http.MethodGet, "/task-summary", pbsSummaryMirror(t), h.handler.GetPBSTaskSummary)
	rows := []string{
		summaryTask("u1", "backup", "OK", 100, 160),
		summaryTask("u2", "syncjob", "WARNINGS: 2", 100, 400),
		summaryTask("u3", "verificationjob", "verification failed - 1 errors", 100, 110),
		summaryTask("u4", "prunejob", "OK", 100, 105),
		summaryTask("u5", "garbage_collection", "unknown", 100, 120),
		summaryTask("u6", "backup", "", 100, 0),
		summaryTask("u7", "logrotate", "OK", 100, 101),
	}
	h.answer(http.MethodGet, "/nodes/localhost/tasks",
		pbsAnswer{status: http.StatusOK, body: `{"data":[` + strings.Join(rows, ",") + `]}`})

	status, body := h.call(t, http.MethodGet, "/task-summary?days=7", "")
	if status != http.StatusOK {
		t.Fatalf("%d %s", status, body)
	}
	var got pbsTaskSummary
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("summary: %v (%s)", err, body)
	}
	want := map[string]pbsSummaryCount{
		"backup": {OK: 1}, "sync": {Warning: 1}, "verify": {Error: 1}, "prune": {OK: 1},
		"garbage_collection": {}, "tape-backup": {}, "tape-restore": {},
	}
	if !reflect.DeepEqual(got.Counts, want) {
		t.Errorf("counts = %+v, want %+v", got.Counts, want)
	}
	order := make([]string, 0, len(got.Longest))
	for _, task := range got.Longest {
		order = append(order, task.UPID)
	}
	if want := "u2 u1 u5 u3 u4 u7 u6"; strings.Join(order, " ") != want {
		t.Errorf("longest = %v, want %s", order, want)
	}
	if want := time.Now().Add(-7 * 24 * time.Hour).Unix(); got.Since < want-60 || got.Since > want+60 {
		t.Errorf("since = %d, want about %d (seven days back)", got.Since, want)
	}
	if got.Days != 7 || got.Truncated {
		t.Errorf("days = %d, truncated = %v, want 7, false", got.Days, got.Truncated)
	}
	if target := h.capture.only(t); !strings.Contains(target, "limit=5000") || !strings.Contains(target, "since=") {
		t.Errorf("PBS was asked %q, want a since and a page of 5000", target)
	}
}

// Twenty full pages are all the summary reads, and it says so.
func TestGetPBSTaskSummaryTruncates(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	h.mount(http.MethodGet, "/task-summary", pbsSummaryMirror(t), h.handler.GetPBSTaskSummary)
	page := make([]string, pbsSummaryPage)
	for i := range page {
		page[i] = summaryTask(fmt.Sprintf("u%d", i), "backup", "OK", 100, 101)
	}
	h.answer(http.MethodGet, "/nodes/localhost/tasks",
		pbsAnswer{status: http.StatusOK, body: `{"data":[` + strings.Join(page, ",") + `]}`})

	// 20 pages of 5,000 rows: far over app.Test's one-second default on a loaded box.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/pbs-servers/"+h.pbsID.String()+"/task-summary", nil)
	resp, err := h.app.Test(req, fiber.TestConfig{Timeout: time.Minute})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var got pbsTaskSummary
	if err := json.NewDecoder(resp.Body).Decode(&got); resp.StatusCode != http.StatusOK || err != nil {
		t.Fatalf("%d (%v)", resp.StatusCode, err)
	}
	if !got.Truncated || got.Counts["backup"].OK != pbsSummaryPage*pbsSummaryMaxPages {
		t.Errorf("truncated = %v, backup ok = %d, want true and %d", got.Truncated,
			got.Counts["backup"].OK, pbsSummaryPage*pbsSummaryMaxPages)
	}
	if n := len(h.capture.received()); n != pbsSummaryMaxPages {
		t.Errorf("PBS was read %d times, want %d", n, pbsSummaryMaxPages)
	}
}

// Reboot and shutdown post their command to PBS's status route and audit
// pbs_rebooted and pbs_shut_down under the server; a refusal is a 403 naming
// the Sys.PowerManagement need, and audits nothing.
func TestPowerPBSServer(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ path, command, action string }{
		{"/reboot", "reboot", "pbs_rebooted"},
		{"/shutdown", "shutdown", "pbs_shut_down"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			h.mount(http.MethodPost, "/reboot", nil, h.handler.RebootPBSServer)
			h.mount(http.MethodPost, "/shutdown", nil, h.handler.ShutdownPBSServer)
			h.answer(http.MethodPost, "/nodes/localhost/status", pbsData("null"),
				pbsRefusal(http.StatusForbidden, "permission check failed."))

			status, body := h.call(t, http.MethodPost, tc.path, "")
			if status != http.StatusOK {
				t.Fatalf("%d %s", status, body)
			}
			calls := h.capture.received()
			if len(calls) != 1 || calls[0].Target != "/api2/json/nodes/localhost/status" ||
				calls[0].Form.Get("command") != tc.command {
				t.Fatalf("PBS got %+v, want one POST of command=%s to /nodes/localhost/status", calls, tc.command)
			}
			audits := h.dbtx.auditInserts(t)
			if len(audits) != 1 || audits[0].Action != tc.action {
				t.Fatalf("audit = %+v, want one %s row", audits, tc.action)
			}

			status, body = h.call(t, http.MethodPost, tc.path, "")
			if status != http.StatusForbidden || !strings.Contains(body, "Sys.PowerManagement") {
				t.Errorf("a refusal = %d %s, want 403 naming Sys.PowerManagement", status, body)
			}
			if n := len(h.dbtx.auditInserts(t)); n != 1 {
				t.Errorf("%d audit rows after a refusal, want still 1", n)
			}
		})
	}
}
