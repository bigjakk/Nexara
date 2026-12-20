package handlers

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// pbsNotifyHarness mounts the notification writes, with the parameters of
// registry_pbs_notify.go mirrored loosely.
func pbsNotifyHarness(t *testing.T) *pbsUPIDHarness {
	t.Helper()
	h := newPBSHarness(t)
	text := apischema.Property{Type: apischema.String, Optional: true}
	list := apischema.Property{Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}}
	flag := apischema.Property{Type: apischema.Boolean, Optional: true}
	props := apischema.Properties{
		"name": text, "type": text, "digest": text, "comment": text, "disable": flag, "invert-match": flag,
		"url": text, "method": text, "body": text, "server": text, "token": text, "mode": text, "expression": text,
		"port": {Type: apischema.Integer, Optional: true}, "username": text, "password": text,
		"from-address": text, "author": text, "migrate_to_expression": flag,
		"header": list, "secret": list, "mailto": list, "mailto-user": list, "delete": list, "match-field": list,
		"match-severity": list, "match-calendar": list, "target": list,
	}
	h.answer(http.MethodPost, "", pbsData("null"))
	h.answer(http.MethodPut, "", pbsData("null"))
	h.mount(http.MethodPost, "/notifications/endpoints/webhook", props, h.handler.CreatePBSNotifyWebhook)
	h.mount(http.MethodPut, "/notifications/endpoints/gotify/:name", props, h.handler.UpdatePBSNotifyGotify)
	h.mount(http.MethodPut, "/notifications/endpoints/webhook/:name", props, h.handler.UpdatePBSNotifyWebhook)
	h.mount(http.MethodPost, "/notifications/matchers", props, h.handler.CreatePBSNotifyMatcher)
	h.mount(http.MethodGet, "/notifications/matchers/:name", props, h.handler.GetPBSNotifyMatcher)
	h.mount(http.MethodPost, "/notifications/targets/:name/test", props, h.handler.TestPBSNotifyTarget)
	return h
}

// A webhook is created on PBS's own /config/notifications with each header and
// secret its own key; the audit row names the fields and carries no value. A
// server before 3.2.13, which has no such route, answers 501 naming it.
func TestPBSNotifyWebhookCreate(t *testing.T) {
	t.Parallel()
	const body = `{"name":"hzwh01","url":"https://hook.example.com/s3cret","method":"post",` +
		`"header":["name=X-A,value=Zm9v","name=X-B,value=YmFy"],"secret":["name=tok,value=c2VjcmV0"]}`
	t.Run("sent as PBS takes it, audited without values", func(t *testing.T) {
		t.Parallel()
		h := pbsNotifyHarness(t)
		if status, out := h.call(t, http.MethodPost, "/notifications/endpoints/webhook", body); status != http.StatusCreated {
			t.Fatalf("status %d: %s", status, out)
		}
		calls := h.capture.received()
		if len(calls) != 1 || calls[0].Method != http.MethodPost ||
			calls[0].Target != "/api2/json/config/notifications/endpoints/webhook" {
			t.Fatalf("PBS received %v, want one POST to the webhook endpoints", calls)
		}
		if got := calls[0].Form["header"]; !reflect.DeepEqual(got, []string{"name=X-A,value=Zm9v", "name=X-B,value=YmFy"}) {
			t.Errorf("headers sent as %v, want one key each", got)
		}
		audits := h.dbtx.auditInserts(t)
		if len(audits) != 1 || audits[0].Action != "pbs_notification_target_created" {
			t.Fatalf("audit rows = %v, want one pbs_notification_target_created", audits)
		}
		for _, secret := range []string{"c2VjcmV0", "s3cret", "Zm9v"} {
			if strings.Contains(string(audits[0].Details), secret) {
				t.Errorf("the audit details %s repeat %q", audits[0].Details, secret)
			}
		}
	})
	t.Run("a server without the route answers 501 naming 3.2.13", func(t *testing.T) {
		t.Parallel()
		h := pbsNotifyHarness(t)
		h.answer(http.MethodPost, "/notifications/endpoints/webhook",
			pbsRefusal(http.StatusNotFound, "Path '/api2/json/config/notifications/endpoints/webhook' not found."))
		status, out := h.call(t, http.MethodPost, "/notifications/endpoints/webhook", body)
		if status != http.StatusNotImplemented || !strings.Contains(out, "3.2.13") {
			t.Errorf("answered %d %s, want 501 naming 3.2.13", status, out)
		}
	})
}

// What PBS would refuse, or what the gate holds back, never reaches PBS as a
// write: a stale digest is 409, an expression to a server known to be older
// than 4.2.10 is refused naming it, and a Gotify server moved without the token
// is refused.
func TestPBSNotifyRefusals(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, method, path, body string
		setup                    func(h *pbsUPIDHarness)
		wantStatus               int
		wantText                 string
		wantCalls                []string
	}{
		{
			name: "stale digest", method: http.MethodPut, path: "/notifications/endpoints/webhook/hzwh01",
			body: `{"comment":"x","digest":"abc"}`,
			setup: func(h *pbsUPIDHarness) {
				h.answer(http.MethodPut, "/notifications/endpoints/webhook/hzwh01", pbsRefusal(http.StatusBadRequest,
					"detected modified configuration - file changed by other user? Try again."))
			},
			wantStatus: http.StatusConflict, wantText: "changed since",
			wantCalls: []string{"PUT /api2/json/config/notifications/endpoints/webhook/hzwh01"},
		},
		{
			name: "expression on a 4.1 server", method: http.MethodPost, path: "/notifications/matchers",
			body: `{"name":"hzm01","expression":"{\"constant\":true}"}`,
			setup: func(h *pbsUPIDHarness) {
				h.answer(http.MethodGet, "/version", pbsData(`{"version":"4.1","release":"3","repoid":"x"}`))
			},
			wantStatus: http.StatusBadRequest, wantText: "4.2.10",
			wantCalls: []string{"GET /api2/json/version"},
		},
		{
			name: "migrate on a 4.1 server", method: http.MethodGet, path: "/notifications/matchers/hzm01?migrate_to_expression=true",
			setup: func(h *pbsUPIDHarness) {
				h.answer(http.MethodGet, "/version", pbsData(`{"version":"4.1","release":"3","repoid":"x"}`))
			},
			wantStatus: http.StatusBadRequest, wantText: "4.2.10",
			wantCalls: []string{"GET /api2/json/version"},
		},
		{
			name: "an empty secret value does not replace the stored secret", method: http.MethodPut,
			path: "/notifications/endpoints/webhook/hzwh01",
			body: `{"url":"https://other.example.com/?t={{ secrets.tok }}","secret":["name=tok,value="]}`,
			setup: func(h *pbsUPIDHarness) {
				h.answer(http.MethodGet, "/notifications/endpoints/webhook/hzwh01",
					pbsData(`{"name":"hzwh01","url":"https://hook.example.com","method":"post","secret":["tok"]}`, "d1"))
			},
			wantStatus: http.StatusBadRequest, wantText: "re-entering",
			wantCalls: []string{"GET /api2/json/config/notifications/endpoints/webhook/hzwh01"},
		},
		{
			name: "a key sent and deleted in one update", method: http.MethodPut,
			path: "/notifications/endpoints/webhook/hzwh01", body: `{"comment":"x","delete":["comment"]}`,
			setup:      func(*pbsUPIDHarness) {},
			wantStatus: http.StatusBadRequest, wantText: "cannot be set and deleted",
			wantCalls: []string{},
		},
		{
			name: "gotify server moved without the token", method: http.MethodPut, path: "/notifications/endpoints/gotify/hzg01",
			body: `{"server":"https://other.example.com"}`,
			setup: func(h *pbsUPIDHarness) {
				h.answer(http.MethodGet, "/notifications/endpoints/gotify/hzg01",
					pbsData(`{"name":"hzg01","server":"https://gotify.example.com"}`, "d1"))
			},
			wantStatus: http.StatusBadRequest, wantText: "re-entering the token",
			wantCalls: []string{"GET /api2/json/config/notifications/endpoints/gotify/hzg01"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := pbsNotifyHarness(t)
			tt.setup(h)
			status, out := h.call(t, tt.method, tt.path, tt.body)
			if status != tt.wantStatus || !strings.Contains(out, tt.wantText) {
				t.Errorf("answered %d %s, want %d containing %q", status, out, tt.wantStatus, tt.wantText)
			}
			received := h.capture.received()
			calls := make([]string, 0, len(received))
			for _, c := range received {
				calls = append(calls, c.Method+" "+strings.SplitN(c.Target, "?", 2)[0])
			}
			if !reflect.DeepEqual(calls, tt.wantCalls) {
				t.Errorf("PBS received %v, want %v", calls, tt.wantCalls)
			}
		})
	}
}

// Test posts to the target's own path and is audited by name.
func TestPBSNotifyTestTarget(t *testing.T) {
	t.Parallel()
	h := pbsNotifyHarness(t)
	if status, out := h.call(t, http.MethodPost, "/notifications/targets/hzwh01/test", ""); status != http.StatusOK {
		t.Fatalf("status %d: %s", status, out)
	}
	calls := h.capture.received()
	if len(calls) != 1 || calls[0].Target != "/api2/json/config/notifications/targets/hzwh01/test" || len(calls[0].Form) != 0 {
		t.Errorf("PBS received %v, want one bare POST to the target's test", calls)
	}
	if audits := h.dbtx.auditInserts(t); len(audits) != 1 || audits[0].Action != "pbs_notification_target_tested" {
		t.Errorf("audit rows = %v, want one pbs_notification_target_tested", audits)
	}
}

// An update the gate read for is pinned to that read's digest, and a failed Test
// of a webhook never repeats PBS's error text, which can render a secret.
func TestPBSNotifyPinnedAndTestFailure(t *testing.T) {
	t.Parallel()
	t.Run("the write carries the digest of the gate's read", func(t *testing.T) {
		t.Parallel()
		h := pbsNotifyHarness(t)
		h.answer(http.MethodGet, "/notifications/endpoints/webhook/hzwh01",
			pbsData(`{"name":"hzwh01","url":"https://hook.example.com","method":"post","secret":["tok"]}`, "d1"))
		if status, out := h.call(t, http.MethodPut, "/notifications/endpoints/webhook/hzwh01",
			`{"url":"https://hook.example.com"}`); status != http.StatusOK {
			t.Fatalf("status %d: %s", status, out)
		}
		calls := h.capture.received()
		if len(calls) != 2 || calls[1].Method != http.MethodPut || calls[1].Form.Get("digest") != "d1" {
			t.Errorf("PBS received %v, want the PUT to carry digest d1", calls)
		}
	})
	t.Run("a failed webhook test whose targets cannot be read still answers the fixed sentence", func(t *testing.T) {
		t.Parallel()
		h := pbsNotifyHarness(t)
		h.answer(http.MethodPost, "/targets/hzwh01/test", pbsRefusal(http.StatusInternalServerError, "request failed: token=c2VjcmV0 rendered"))
		status, out := h.call(t, http.MethodPost, "/notifications/targets/hzwh01/test", "")
		if status < 400 || strings.Contains(out, "c2VjcmV0") {
			t.Errorf("answered %d %s, want the fixed sentence", status, out)
		}
	})
	t.Run("an SMTP or Gotify test keeps its server's reply and withholds a failure to reach it", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			kind, pbsSays string
			answer        string // in the answer in place of pbsSays; "": pbsSays is kept
		}{
			{"smtp", "SMTP request failed: Connection error: Connection refused (os error 111)", "could not connect"},
			{"smtp", "could not notify via endpoint(s): smtp: Connection error: Connection refused (os error 111)", "could not connect"}, // proxmox-notify 2
			{"smtp", "SMTP request failed: permanent error (535): 5.7.8 Authentication credentials invalid", ""},
			{"smtp", "invalid configuration: could not build email message: missing To", ""},
			{"gotify", "HTTP request failed: timeout: global", "could not connect"},
			{"gotify", "HTTP request failed: http status: 401", ""},
			{"gotify", "could not notify via endpoint(s): gotify: https://gotify.example.com/message: status code 401", ""}, // ureq 2
			{"sendmail", "could not notify via endpoint(s): sendmail: sendmail exited with status 1", ""},
			{"matrix", "HTTP request failed: http status: 401", "The test notification failed"}, // a kind added later
			{"unlisted", "HTTP request failed: http status: 401", "The test notification failed"},
		} {
			h := pbsNotifyHarness(t)
			listed := `[{"name":"` + tc.kind + `","type":"` + tc.kind + `"}]`
			if tc.kind == "unlisted" {
				listed = `[]`
			}
			h.answer(http.MethodGet, "/config/notifications/targets", pbsData(listed))
			h.answer(http.MethodPost, "/targets/"+tc.kind+"/test", pbsRefusal(http.StatusInternalServerError, tc.pbsSays))
			status, out := h.call(t, http.MethodPost, "/notifications/targets/"+tc.kind+"/test", "")
			kept := strings.Contains(out, tc.pbsSays)
			if status < 400 || kept != (tc.answer == "") || tc.answer != "" && !strings.Contains(out, tc.answer) {
				t.Errorf("PBS said %q of a %s target: answered %d %s, want %q in its place", tc.pbsSays, tc.kind, status, out, tc.answer)
			}
		}
	})
	t.Run("a failure that is not PBS's answer keeps Nexara's words", func(t *testing.T) {
		t.Parallel()
		mapped := fiber.NewError(fiber.StatusBadGateway, "Failed to connect to PBS")
		if got := notifyTestError(context.Background(), nil, "smtp01", proxmox.ErrConnectionFailed, mapped); got != mapped {
			t.Errorf("answered %v, want %v: nothing was heard from the target's server", got, mapped)
		}
	})
	t.Run("a failed webhook test answers a fixed sentence", func(t *testing.T) {
		t.Parallel()
		h := pbsNotifyHarness(t)
		h.answer(http.MethodGet, "/config/notifications/targets", pbsData(`[{"name":"hzwh01","type":"webhook"}]`))
		h.answer(http.MethodPost, "/targets/hzwh01/test", pbsRefusal(http.StatusInternalServerError, "request failed: token=c2VjcmV0 rendered"))
		status, out := h.call(t, http.MethodPost, "/notifications/targets/hzwh01/test", "")
		if status < 400 || strings.Contains(out, "c2VjcmV0") || !strings.Contains(out, "system log") {
			t.Errorf("answered %d %s, want a fixed sentence naming the system log", status, out)
		}
	})
}
