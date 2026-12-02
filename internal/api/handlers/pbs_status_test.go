package handlers

import (
	"net/http"
	"strings"
	"testing"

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
