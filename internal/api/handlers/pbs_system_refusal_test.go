package handlers

import (
	"net/http"
	"strings"
	"testing"
)

// A refused read names the need the screen registers, not just PBS's sentence.
func TestPBSNodeOptionsRefusalNamesTheNeed(t *testing.T) {
	t.Parallel()
	h := newPBSSystemHarness(t)
	h.answer(http.MethodGet, "/nodes/localhost/config", pbsRefusal(http.StatusForbidden, "permission check failed."))
	status, body := h.call(t, http.MethodGet, "/node/options", "")
	if status != http.StatusForbidden || !strings.Contains(body, "Sys.Audit on /system") {
		t.Errorf("= %d %s, want 403 naming Sys.Audit on /system", status, body)
	}
}
