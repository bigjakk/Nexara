package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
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

// A budget that runs out on page 2 ends the summary there, truncated, instead of
// failing it; one that runs out on page 1 is the 502 of any unreachable server.
func TestGetPBSTaskSummaryTimeout(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	h.handler.SetReadTimeout(2 * time.Second)
	h.mount(http.MethodGet, "/task-summary", pbsSummaryMirror(t), h.handler.GetPBSTaskSummary)
	page := make([]string, pbsSummaryPage)
	for i := range page {
		page[i] = summaryTask(fmt.Sprintf("u%d", i), "backup", "OK", 100, 101)
	}
	full := pbsAnswer{status: http.StatusOK, body: `{"data":[` + strings.Join(page, ",") + `]}`}
	h.answer(http.MethodGet, "/nodes/localhost/tasks", full, pbsAnswer{hold: true})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/pbs-servers/"+h.pbsID.String()+"/task-summary", nil)
	resp, err := h.app.Test(req, fiber.TestConfig{Timeout: time.Minute})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var got pbsTaskSummary
	if err := json.NewDecoder(resp.Body).Decode(&got); resp.StatusCode != http.StatusOK || err != nil {
		t.Fatalf("%d (%v), want the partial summary", resp.StatusCode, err)
	}
	if !got.Truncated || got.Counts["backup"].OK != pbsSummaryPage {
		t.Errorf("truncated = %v, backup ok = %d, want true and the first page's %d", got.Truncated,
			got.Counts["backup"].OK, pbsSummaryPage)
	}

	first := newPBSHarness(t)
	first.handler.SetReadTimeout(100 * time.Millisecond)
	first.mount(http.MethodGet, "/task-summary", pbsSummaryMirror(t), first.handler.GetPBSTaskSummary)
	first.answer(http.MethodGet, "/nodes/localhost/tasks", pbsAnswer{hold: true})
	if status, body := first.call(t, http.MethodGet, "/task-summary", ""); status != http.StatusBadGateway {
		t.Errorf("a first page that times out = %d %s, want 502", status, body)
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

func pbsSubscriptionMirror(t *testing.T) apischema.Properties {
	t.Helper()
	return compiledMirror(t, apischema.Properties{
		"key": {Type: apischema.String, Pattern: `^pbs[cbsp]-(arm-)?[0-9a-f]{10}$`, MaxLength: apischema.Ptr(32)},
	})
}

const pbsSubscriptionKey = "pbsc-0123456789"

// The subscription key is write-only: PUT sends it to PBS in its body and the
// audit row holds none of it; GET answers without the key, server id and
// signature even when PBS sends them; an error text that quotes the key is
// scrubbed before it reaches the caller.
func TestPBSSubscriptionKeyIsNeverReturnedOrAudited(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	h.mount(http.MethodGet, "/subscription", nil, h.handler.GetPBSSubscription)
	h.mount(http.MethodPut, "/subscription", pbsSubscriptionMirror(t), h.handler.SetPBSSubscriptionKey)
	h.mount(http.MethodPost, "/subscription/check", nil, h.handler.CheckPBSSubscription)
	h.mount(http.MethodDelete, "/subscription", nil, h.handler.DeletePBSSubscription)
	h.answer(http.MethodGet, "/nodes/localhost/subscription", pbsData(
		`{"status":"active","level":"c","productname":"Proxmox Backup Server Community","checktime":1700000000,`+
			`"nextduedate":"2027-01-01","regdate":"2026-01-01","url":"https://example.com/pricing",`+
			`"key":"`+pbsSubscriptionKey+`","serverid":"0123456789ABCDEF0123456789ABCDEF","signature":"c2lnbmVk"}`))
	h.answer(http.MethodPut, "/nodes/localhost/subscription", pbsData("null"),
		pbsRefusal(http.StatusBadRequest, "invalid subscription key "+pbsSubscriptionKey))
	h.answer(http.MethodPost, "/nodes/localhost/subscription", pbsData("null"))
	h.answer(http.MethodDelete, "/nodes/localhost/subscription", pbsData("null"))

	status, body := h.call(t, http.MethodGet, "/subscription", "")
	if status != http.StatusOK || !strings.Contains(body, `"status":"active"`) || !strings.Contains(body, `"signed":true`) {
		t.Fatalf("GET = %d %s", status, body)
	}
	for _, secret := range []string{pbsSubscriptionKey, "0123456789ABCDEF", "c2lnbmVk"} {
		if strings.Contains(body, secret) {
			t.Errorf("GET answered %q: %s", secret, body)
		}
	}

	h.capture.reset()
	status, body = h.call(t, http.MethodPut, "/subscription", `{"key":"`+pbsSubscriptionKey+`"}`)
	if status != http.StatusOK {
		t.Fatalf("PUT = %d %s", status, body)
	}
	if calls := h.capture.received(); len(calls) != 1 || calls[0].Form.Get("key") != pbsSubscriptionKey {
		t.Errorf("PBS got %+v, want one PUT with the key in its body", calls)
	}
	status, body = h.call(t, http.MethodPut, "/subscription", `{"key":"`+pbsSubscriptionKey+`"}`)
	if strings.Contains(body, pbsSubscriptionKey) {
		t.Errorf("PBS's refusal reached the caller with the key: %d %s", status, body)
	}
	if status, _ = h.call(t, http.MethodPut, "/subscription", `{"key":"not-a-key"}`); status != http.StatusBadRequest {
		t.Errorf("a malformed key = %d, want the schema's 400", status)
	}

	h.capture.reset()
	if status, body = h.call(t, http.MethodPost, "/subscription/check", ""); status != http.StatusOK {
		t.Fatalf("check = %d %s", status, body)
	}
	if calls := h.capture.received(); len(calls) != 1 || calls[0].Form.Get("force") != "1" {
		t.Errorf("PBS got %+v, want one POST with force=1", calls)
	}
	if status, body = h.call(t, http.MethodDelete, "/subscription", ""); status != http.StatusOK {
		t.Fatalf("delete = %d %s", status, body)
	}

	audits := h.dbtx.auditInserts(t)
	actions := make([]string, 0, len(audits))
	for _, row := range audits {
		actions = append(actions, row.Action)
		if strings.Contains(string(row.Details), pbsSubscriptionKey) || strings.Contains(string(row.Details), "key") {
			t.Errorf("audit %s holds the key: %s", row.Action, row.Details)
		}
	}
	if want := "pbs_subscription_set pbs_subscription_checked pbs_subscription_removed"; strings.Join(actions, " ") != want {
		t.Errorf("audit actions = %v, want %s", actions, want)
	}
}

// The report is PBS's text as an attachment named from the server's name with
// the unsafe runes folded, audited without its content, and PBS's refusal is a
// 403 naming Sys.Audit.
func TestGetPBSReport(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	h.dbtx.row.Name = "pbs\"01\r\nX"
	h.mount(http.MethodGet, "/report", nil, h.handler.GetPBSReport)
	h.answer(http.MethodGet, "/nodes/localhost/report",
		pbsData(`"first line\nsecond line"`),
		pbsRefusal(http.StatusForbidden, "permission check failed."))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/pbs-servers/"+h.pbsID.String()+"/report", nil)
	resp, err := h.app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	disposition := resp.Header.Get("Content-Disposition")
	if resp.StatusCode != http.StatusOK || string(body) != "first line\nsecond line" ||
		!strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") ||
		!regexp.MustCompile(`^attachment; filename="nexara-pbs-report-pbs-01--X-\d{8}-\d{6}\.txt"$`).MatchString(disposition) {
		t.Fatalf("%d %q, Content-Disposition %q", resp.StatusCode, body, disposition)
	}
	audits := h.dbtx.auditInserts(t)
	if len(audits) != 1 || audits[0].Action != "pbs_report_downloaded" || strings.Contains(string(audits[0].Details), "line") {
		t.Errorf("audit = %+v, want one pbs_report_downloaded row without the text", audits)
	}

	status, text := h.call(t, http.MethodGet, "/report", "")
	if status != http.StatusForbidden || !strings.Contains(text, "Sys.Audit on /system/status") {
		t.Errorf("a refusal = %d %s, want 403 naming the status need", status, text)
	}
}

// PBS prints each remote's password and the subscription's key, server id and
// signature in clear; the download must carry none of them, and must keep the
// rest of those sections.
func TestGetPBSReportRedactsSecrets(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	h.mount(http.MethodGet, "/report", nil, h.handler.GetPBSReport)
	report := "## FILES\n\n### Remotes\n\n`$ cat '/etc/proxmox-backup/remote.cfg'`\n```\nremote: remote01\n" +
		"\thost 192.0.2.30\n\tpassword remote-secret-01\n\tauth-id alice@pbs\n### a stray comment\n" +
		"remote: remote02\n    password remote-secret-02\n```\n### Others\n\nhttp-proxy: http://proxyuser:proxy-secret@192.0.2.9:3128\n" +
		"http-proxy: proxyuser2:proxy-secret2@192.0.2.9:3128\nsee https://bob:url-secret@example.com/x\nkey stays\n" +
		"## COMMANDS\n\n$ `proxmox-backup-manager subscription get`\n```\nkey: pbsc-0123456789\n" +
		"serverid: SERVERID0123\nsignature: c2lnbmVk\nstatus: active\n```\n$ `uptime`\n```\nkey stays\n```"
	enc, _ := json.Marshal(report)
	h.answer(http.MethodGet, "/nodes/localhost/report", pbsData(string(enc)))

	status, body := h.call(t, http.MethodGet, "/report", "")
	if status != http.StatusOK {
		t.Fatalf("%d %s", status, body)
	}
	for _, secret := range []string{"remote-secret-01", "remote-secret-02", "proxy-secret", "proxy-secret2", "url-secret", "pbsc-0123456789", "SERVERID0123", "c2lnbmVk"} {
		if strings.Contains(body, secret) {
			t.Errorf("the report still carries %q", secret)
		}
	}
	for _, kept := range []string{"host 192.0.2.30", "auth-id alice@pbs", "192.0.2.9:3128", "status: active", "password <redacted>"} {
		if !strings.Contains(body, kept) {
			t.Errorf("the report lost %q", kept)
		}
	}
	if strings.Count(body, "key stays") != 2 {
		t.Errorf("a line outside the two sections was changed")
	}
}
