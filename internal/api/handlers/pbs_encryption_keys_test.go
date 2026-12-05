package handlers

import (
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

const (
	keyDigest = "3333333333333333333333333333333333333333333333333333333333333333"
	// A key file as PBS answers a create; its data is the secret.
	keyFileJSON = `{"kdf":null,"created":1700000000,"modified":1700000000,"data":"c2VjcmV0LWtleS1tYXRlcmlhbA==","fingerprint":"aa:bb:cc:dd:ee:ff:00:11"}`
	keyData     = "c2VjcmV0LWtleS1tYXRlcmlhbA=="
)

func mountPBSEncryptionKeyRoutes(t *testing.T, h *pbsUPIDHarness) {
	t.Helper()
	id := apischema.Property{Type: apischema.String}
	str := apischema.Property{Type: apischema.String, Optional: true}
	h.mount(http.MethodGet, "/encryption-keys", compiledMirror(t, apischema.Properties{
		"include_archived": {Type: apischema.Boolean, Optional: true}}), h.handler.ListPBSEncryptionKeys)
	h.mount(http.MethodPost, "/encryption-keys", compiledMirror(t, apischema.Properties{"key_id": id, "key": str}),
		h.handler.CreatePBSEncryptionKey)
	h.mount(http.MethodPut, "/encryption-keys/:key_id", compiledMirror(t, apischema.Properties{
		"key_id": id, "archived": {Type: apischema.Boolean}, "digest": str}), h.handler.UpdatePBSEncryptionKey)
	h.mount(http.MethodDelete, "/encryption-keys/:key_id", compiledMirror(t, apischema.Properties{"key_id": id, "digest": str}),
		h.handler.DeletePBSEncryptionKey)
}

// The key is the create's answer, unchanged, and in no audit row; an import's
// refusal repeats none of it; archiving a key already archived sends PBS
// nothing; delete needs delete:backup; a key in use is 409; a server before the
// route answers 501 with the version.
func TestPBSEncryptionKeys(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	mountPBSEncryptionKeyRoutes(t, h)

	h.answer(http.MethodPost, "/config/encryption-keys", pbsData(keyFileJSON))
	status, body := h.call(t, http.MethodPost, "/encryption-keys", `{"key_id":"hzkey01"}`)
	if status != http.StatusOK || !strings.Contains(body, `"key":`+keyFileJSON) {
		t.Fatalf("create = %d %s, want PBS's key file unchanged", status, body)
	}
	audits := h.dbtx.auditInserts(t)
	if len(audits) != 1 || strings.Contains(string(audits[0].Details), keyData) ||
		!strings.Contains(string(audits[0].Details), "aa:bb:cc:dd:ee:ff:00:11") {
		t.Errorf("audit rows %+v, want the fingerprint and none of the key", audits)
	}

	imported := `{"kdf":null,"data":"` + keyData + `","fingerprint":"aa:bb"}`
	h.answer(http.MethodPost, "/config/encryption-keys",
		pbsRefusal(http.StatusBadRequest, `failed to load provided key: bad value "`+keyData+`"`))
	status, body = h.call(t, http.MethodPost, "/encryption-keys",
		`{"key_id":"hzkey02","key":`+jsonString(imported)+`}`)
	if status != http.StatusBadRequest || strings.Contains(body, keyData) || strings.Contains(body, "secret-key") ||
		!strings.Contains(body, "could not load") {
		t.Errorf("a refused import = %d %s, want 400 without the key", status, body)
	}
	if status, _ := h.call(t, http.MethodPost, "/encryption-keys", `{"key_id":"hzkey02","key":"not json"}`); status != http.StatusBadRequest {
		t.Errorf("a key file that is no JSON = %d, want 400 before PBS", status)
	}

	archived := `[{"id":"hzkey01","created":1,"modified":1,"archived-at":5},{"id":"hzkey02","created":1,"modified":1}]`
	h.answer(http.MethodGet, "/config/encryption-keys", pbsData(archived, keyDigest))
	h.answer(http.MethodPost, "/config/encryption-keys/hzkey02", pbsData("null"))
	h.capture.reset()
	if status, body := h.call(t, http.MethodPut, "/encryption-keys/hzkey01", `{"archived":true}`); status != http.StatusOK ||
		!strings.Contains(body, "unchanged") {
		t.Fatalf("archiving an archived key = %d %s, want unchanged", status, body)
	}
	for _, call := range h.capture.received() {
		if call.Method == http.MethodPost {
			t.Fatalf("PBS was sent a toggle for a key already archived: %v", call)
		}
	}
	if status, body := h.call(t, http.MethodPut, "/encryption-keys/hzkey02", `{"archived":true}`); status != http.StatusOK {
		t.Fatalf("archive = %d %s", status, body)
	}
	calls := h.capture.received()
	if got := calls[len(calls)-1].Form; !reflect.DeepEqual(got, url.Values{"digest": {keyDigest}}) {
		t.Errorf("PBS was sent %v, want the digest it was read at", got)
	}

	h.answer(http.MethodDelete, "/config/encryption-keys/hzkey01", pbsRefusal(http.StatusBadRequest,
		"encryption key in use by sync job: 's-0000000a-0001'"))
	h.engine = newGrantEngine("delete:pbs")
	h.capture.reset()
	if status, _ := h.call(t, http.MethodDelete, "/encryption-keys/hzkey01", ""); status != http.StatusForbidden {
		t.Errorf("delete without delete:backup = %d, want 403", status)
	}
	if len(h.capture.received()) != 0 {
		t.Errorf("PBS was asked %v after the refusal", h.capture.received())
	}
	h.engine = newGrantEngine("delete:pbs", "delete:backup")
	if status, body := h.call(t, http.MethodDelete, "/encryption-keys/hzkey01", ""); status != http.StatusConflict ||
		!strings.Contains(body, "in use by sync job") {
		t.Errorf("delete of a key in use = %d %s, want 409 with PBS's sentence", status, body)
	}

	old := newPBSHarness(t)
	mountPBSEncryptionKeyRoutes(t, old)
	old.answer(http.MethodGet, "/config/encryption-keys", pbsRefusal(http.StatusNotFound, "no such resource"))
	if status, body := old.call(t, http.MethodGet, "/encryption-keys", ""); status != http.StatusNotImplemented ||
		!strings.Contains(body, "4.1.9") {
		t.Errorf("a server without the route = %d %s, want 501 naming 4.1.9", status, body)
	}
}
