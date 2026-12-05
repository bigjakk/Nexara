package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

const (
	metricDigest1 = "3333333333333333333333333333333333333333333333333333333333333333"
	metricDigest2 = "4444444444444444444444444444444444444444444444444444444444444444"
	metricToken   = "influx-token-value-0123456789"
	// An HTTP server as PBS answers it: no token (it strips it), enable absent
	// for an enabled one.
	metricHTTPJSON = `{"name":"metrics01","url":"https://192.0.2.10:8086","organization":"org01","verify-tls":false}`
)

func mountPBSMetricRoutes(t *testing.T, h *pbsUPIDHarness) {
	t.Helper()
	str := apischema.Property{Type: apischema.String, Optional: true}
	flag := apischema.Property{Type: apischema.Boolean, Optional: true}
	num := apischema.Property{Type: apischema.Integer, Optional: true}
	name := apischema.Property{Type: apischema.String}
	del := apischema.Property{Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}}
	httpProps := apischema.Properties{
		"name": name, "url": str, "enable": flag, "organization": str, "bucket": str, "token": str,
		"max-body-size": num, "verify-tls": flag, "comment": str,
	}
	update := apischema.Properties{"save_token": str, "delete": del}
	for k, v := range httpProps {
		update[k] = v
	}
	h.mount(http.MethodGet, "/metric-servers", nil, h.handler.ListPBSMetricServers)
	h.mount(http.MethodGet, "/metric-servers/influxdb-http/:name", compiledMirror(t, apischema.Properties{"name": name}),
		h.handler.GetPBSInfluxHTTP)
	h.mount(http.MethodPost, "/metric-servers/influxdb-http", compiledMirror(t, httpProps), h.handler.CreatePBSInfluxHTTP)
	h.mount(http.MethodPut, "/metric-servers/influxdb-http/:name", compiledMirror(t, update), h.handler.UpdatePBSInfluxHTTP)
	h.mount(http.MethodDelete, "/metric-servers/influxdb-http/:name",
		compiledMirror(t, apischema.Properties{"name": name, "save_token": str}), h.handler.DeletePBSInfluxHTTP)
	h.mount(http.MethodPost, "/metric-servers/influxdb-udp", compiledMirror(t, apischema.Properties{
		"name": name, "host": name, "enable": flag, "mtu": num, "comment": str}), h.handler.CreatePBSInfluxUDP)
}

// The list drops PBS's digest of the file that holds the tokens and reads a
// missing enable as enabled; a read answers a save token in place of the
// digest, and a write checks it: a stale one is 409 and sends PBS nothing, a
// current one sends PBS's fresh digest. A token is forwarded, never audited.
func TestPBSMetricServers(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	mountPBSMetricRoutes(t, h)
	h.answer(http.MethodGet, "/admin/metrics", pbsData(`[`+
		`{"name":"metrics01","type":"influxdb-http","server":"https://192.0.2.10:8086"},`+
		`{"name":"metrics02","type":"influxdb-udp","enable":false,"server":"192.0.2.10:8089"}]`, metricDigest1))
	status, body := h.call(t, http.MethodGet, "/metric-servers", "")
	var list struct {
		Items []struct {
			Name   string `json:"name"`
			Enable bool   `json:"enable"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &list); status != http.StatusOK || err != nil || len(list.Items) != 2 ||
		!list.Items[0].Enable || list.Items[1].Enable || strings.Contains(body, metricDigest1) {
		t.Fatalf("list = %d %s (%v), want both servers, enable defaulting to true, and no digest", status, body, err)
	}

	h.answer(http.MethodGet, "/config/metrics/influxdb-http/metrics01", pbsData(metricHTTPJSON, metricDigest1))
	status, body = h.call(t, http.MethodGet, "/metric-servers/influxdb-http/metrics01", "")
	var read pbsMetricView[struct {
		Enable bool `json:"enable"`
	}]
	if err := json.Unmarshal([]byte(body), &read); status != http.StatusOK || err != nil || !read.Server.Enable ||
		read.SaveToken == "" || strings.Contains(body, metricDigest1) {
		t.Fatalf("read = %d %s (%v), want an enabled server and a save token, no digest", status, body, err)
	}
	change := `{"save_token":"` + read.SaveToken + `","token":"` + metricToken + `","comment":"c","delete":["bucket"]}`

	// metricserver.cfg changed since the read.
	h.answer(http.MethodGet, "/config/metrics/influxdb-http/metrics01", pbsData(metricHTTPJSON, metricDigest2))
	h.capture.reset()
	if status, body := h.call(t, http.MethodPut, "/metric-servers/influxdb-http/metrics01", change); status != http.StatusConflict {
		t.Fatalf("a stale token = %d %s, want 409", status, body)
	}
	for _, call := range h.capture.received() {
		if call.Method == http.MethodPut {
			t.Fatalf("PBS was sent a write after a stale token: %v", call)
		}
	}

	h.answer(http.MethodGet, "/config/metrics/influxdb-http/metrics01", pbsData(metricHTTPJSON, metricDigest1))
	h.answer(http.MethodPut, "/config/metrics/influxdb-http/metrics01", pbsData("null"))
	h.capture.reset()
	if status, body := h.call(t, http.MethodPut, "/metric-servers/influxdb-http/metrics01", change); status != http.StatusOK {
		t.Fatalf("update = %d %s", status, body)
	}
	calls := h.capture.received()
	form := calls[len(calls)-1].Form
	if form.Get("digest") != metricDigest1 || form.Get("token") != metricToken || form.Get("comment") != "c" ||
		strings.Join(form["delete"], ",") != "bucket" || form.Has("save_token") || form.Has("enable") {
		t.Errorf("PBS was sent %v, want its fresh digest, the token, the comment and delete, nothing else", form)
	}
	audits := h.dbtx.auditInserts(t)
	if len(audits) != 1 || audits[0].Action != "pbs_metric_server_updated" ||
		strings.Contains(string(audits[0].Details), metricToken) || !strings.Contains(string(audits[0].Details), `"token_changed":true`) {
		t.Errorf("audit rows = %+v, want one update that records a token change and no token", audits)
	}
}

// A create always sends enable (false stays false: PBS would test the
// connection otherwise), the token goes to PBS and into no audit row, and PBS
// echoing it in a refusal does not reach the caller.
func TestPBSMetricServerCreate(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	mountPBSMetricRoutes(t, h)
	h.answer(http.MethodPost, "/config/metrics/influxdb-http", pbsData("null"))
	h.answer(http.MethodPost, "/config/metrics/influxdb-udp", pbsData("null"))

	for _, c := range []struct {
		path, body, enable string
	}{
		{"/metric-servers/influxdb-http", `{"name":"metrics01","url":"https://192.0.2.10:8086","token":"` + metricToken + `","enable":false}`, "false"},
		{"/metric-servers/influxdb-udp", `{"name":"metrics02","host":"192.0.2.10:8089"}`, "true"},
	} {
		h.capture.reset()
		if status, body := h.call(t, http.MethodPost, c.path, c.body); status != http.StatusOK {
			t.Fatalf("create %s = %d %s", c.path, status, body)
		}
		calls := h.capture.received()
		if form := calls[len(calls)-1].Form; form.Get("enable") != c.enable || form.Get("name") == "" {
			t.Errorf("create %s sent %v, want enable=%s", c.path, form, c.enable)
		}
	}
	for _, audit := range h.dbtx.auditInserts(t) {
		if strings.Contains(string(audit.Details), metricToken) || strings.Contains(string(audit.Details), `"token"`) {
			t.Errorf("audit details %s carry the token", audit.Details)
		}
	}

	h.answer(http.MethodPost, "/config/metrics/influxdb-http", pbsRefusal(http.StatusBadRequest, "bad token "+metricToken))
	if status, body := h.call(t, http.MethodPost, "/metric-servers/influxdb-http",
		`{"name":"metrics03","url":"https://192.0.2.10:8086","token":"`+metricToken+`"}`); status < 400 || strings.Contains(body, metricToken) {
		t.Errorf("a refusal = %d %s, want an error without the token", status, body)
	}
}

// A write PBS got and did not answer in time answers 504 with the sentence that
// says it may have been saved; an unreachable server, a dial timeout, or a
// server whose name says timeout is not that, and keeps its own answer.
func TestMapPBSMetricWriteError(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		err  error
		want int
	}{
		{"no answer in time", fmt.Errorf("%w: %w: read tcp: i/o timeout", proxmox.ErrConnectionFailed, proxmox.ErrNoAnswerInTime), http.StatusGatewayTimeout},
		{"a server named timeout01", fmt.Errorf("%w: dial tcp timeout01.example.com: i/o timeout", proxmox.ErrConnectionFailed), http.StatusBadGateway},
	} {
		var fe *fiber.Error
		err := mapPBSMetricWriteError(tt.err)
		if !errors.As(err, &fe) || fe.Code != tt.want || (tt.want == http.StatusGatewayTimeout && fe.Message != pbsMetricTimeoutMessage) {
			t.Errorf("%s = %v, want %d", tt.name, err, tt.want)
		}
	}
}

// A change that moves the URL, or turns certificate checking off, without a new
// token would deliver the stored one (which PBS never shows) somewhere new: it is
// refused and audited. Entering the token, or clearing it, lets it through; when
// the check ran, the write is pinned to the digest it read.
func TestPBSMetricCredentialRedirect(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	mountPBSMetricRoutes(t, h)
	h.answer(http.MethodGet, "/config/metrics/influxdb-http/metrics01", pbsData(metricHTTPJSON, metricDigest1))
	h.answer(http.MethodPut, "/config/metrics/influxdb-http/metrics01", pbsData("null"))
	for _, tt := range []struct {
		name, body string
		want       int
	}{
		{"a new URL, no token", `{"url":"https://192.0.2.99:8086"}`, http.StatusBadRequest},
		{"the same URL with a trailing slash", `{"url":"https://192.0.2.10:8086/"}`, http.StatusBadRequest},
		{"a new URL with the token entered", `{"url":"https://192.0.2.99:8086","token":"` + metricToken + `"}`, http.StatusOK},
		{"a new URL with the token cleared", `{"url":"https://192.0.2.99:8086","delete":["token"]}`, http.StatusOK},
		{"the same URL", `{"url":"https://192.0.2.10:8086","comment":"c"}`, http.StatusOK},
		{"a comment alone", `{"comment":"c"}`, http.StatusOK},
	} {
		h.capture.reset()
		if status, body := h.call(t, http.MethodPut, "/metric-servers/influxdb-http/metrics01", tt.body); status != tt.want {
			t.Errorf("%s = %d %s, want %d", tt.name, status, body, tt.want)
		}
		if tt.want == http.StatusOK {
			calls := h.capture.received()
			if got := calls[len(calls)-1].Form.Get("digest"); tt.name == "the same URL" && got != metricDigest1 {
				t.Errorf("%s: PBS was sent digest %q, want the one the check read", tt.name, got)
			}
		}
	}
	// verify-tls is stored false here, so turning it off again moves nothing; from
	// unset or true it does.
	h.answer(http.MethodGet, "/config/metrics/influxdb-http/metrics01",
		pbsData(`{"name":"metrics01","url":"https://192.0.2.10:8086"}`, metricDigest1))
	if status, body := h.call(t, http.MethodPut, "/metric-servers/influxdb-http/metrics01", `{"verify-tls":false}`); status != http.StatusBadRequest {
		t.Errorf("verify-tls off = %d %s, want 400", status, body)
	}
	refused := 0
	for _, a := range h.dbtx.auditInserts(t) {
		if a.Action == "pbs_metric_credential_redirect_refused" {
			refused++
			if strings.Contains(string(a.Details), "192.0.2.99") {
				t.Errorf("audit details %s carry the address", a.Details)
			}
		}
	}
	if refused != 3 {
		t.Errorf("%d refusals audited, want 3", refused)
	}
}
