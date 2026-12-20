package handlers

import (
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

const (
	s3Digest1 = "1111111111111111111111111111111111111111111111111111111111111111"
	s3Digest2 = "2222222222222222222222222222222222222222222222222222222222222222"
	// An endpoint as PBS answers it: the access key in the clear, no secret key.
	s3EndpointJSON = `{"id":"endpoint01","endpoint":"s3.example.com","port":9000,"region":"region-01","path-style":true,` +
		`"access-key":"AKIAEXAMPLEKEY01","provider-quirks":["skip-if-none-match-header"],"rate-in":"10 MiB"}`
)

func mountPBSS3Routes(t *testing.T, h *pbsUPIDHarness) {
	t.Helper()
	str := apischema.Property{Type: apischema.String, Optional: true}
	id := apischema.Property{Type: apischema.String}
	settings := apischema.Properties{
		"provider-quirks": {Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}},
	}
	for _, key := range pbsS3Text {
		settings[key] = str
	}
	for _, key := range pbsS3Counts {
		settings[key] = apischema.Property{Type: apischema.Integer, Optional: true}
	}
	for _, key := range pbsS3Flags {
		settings[key] = apischema.Property{Type: apischema.Boolean, Optional: true}
	}
	create := apischema.Properties{"endpoint_id": id}
	update := apischema.Properties{
		"endpoint_id": id, "save_token": str,
		"delete": {Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}},
	}
	for k, v := range settings {
		create[k], update[k] = v, v
	}
	h.mount(http.MethodGet, "/s3-endpoints", nil, h.handler.ListPBSS3Endpoints)
	h.mount(http.MethodGet, "/s3-endpoints/:endpoint_id", compiledMirror(t, apischema.Properties{"endpoint_id": id}), h.handler.GetPBSS3Endpoint)
	h.mount(http.MethodGet, "/s3-endpoints/:endpoint_id/buckets", compiledMirror(t, apischema.Properties{"endpoint_id": id}), h.handler.ListPBSS3Buckets)
	h.mount(http.MethodPost, "/s3-endpoints", compiledMirror(t, create), h.handler.CreatePBSS3Endpoint)
	h.mount(http.MethodPut, "/s3-endpoints/:endpoint_id", compiledMirror(t, update), h.handler.UpdatePBSS3Endpoint)
	h.mount(http.MethodDelete, "/s3-endpoints/:endpoint_id", compiledMirror(t, apischema.Properties{"endpoint_id": id, "save_token": str}), h.handler.DeletePBSS3Endpoint)
	op := apischema.Properties{"endpoint_id": id, "bucket": id, "store-prefix": str, "store": str}
	h.mount(http.MethodPost, "/s3-endpoints/:endpoint_id/check", compiledMirror(t, op), h.handler.CheckPBSS3Endpoint)
	h.mount(http.MethodPost, "/s3-endpoints/:endpoint_id/reset-counters", compiledMirror(t, op), h.handler.ResetPBSS3Counters)
}

// A read carries no key (only that one is set) and a save token in place of
// PBS's digest. An update names only the keys it was given (a region change needs the secret key), a stale token is
// 409 and sends nothing, and the audit row names the fields but no key value.
func TestPBSS3EndpointReadAndUpdate(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	mountPBSS3Routes(t, h)
	h.answer(http.MethodGet, "/config/s3/endpoint01", pbsData(s3EndpointJSON, s3Digest1))

	status, body := h.call(t, http.MethodGet, "/s3-endpoints/endpoint01", "")
	var read pbsS3EndpointView
	if err := json.Unmarshal([]byte(body), &read); err != nil || status != http.StatusOK ||
		strings.Contains(body, "AKIAEXAMPLEKEY01") || strings.Contains(body, s3Digest1) ||
		!read.AccessKeySet || !read.SecretKeySet || read.SaveToken == "" || read.Region != "region-01" {
		t.Fatalf("read = %d %s (%v), want no key, no raw digest, both keys set and a save token", status, body, err)
	}
	update := `{"save_token":"` + read.SaveToken + `","rate-in":"20 MiB","access-key":"AKIAEXAMPLEKEY03","secret-key":"secret-value-03","delete":["region"]}`

	h.answer(http.MethodGet, "/config/s3/endpoint01", pbsData(s3EndpointJSON, s3Digest2))
	if status, body := h.call(t, http.MethodPut, "/s3-endpoints/endpoint01", update); status != http.StatusConflict {
		t.Fatalf("a stale token = %d %s, want 409", status, body)
	}
	for _, call := range h.capture.received() {
		if call.Method == http.MethodPut {
			t.Fatalf("PBS was sent a write after a stale token: %v", call)
		}
	}

	h.answer(http.MethodGet, "/config/s3/endpoint01", pbsData(s3EndpointJSON, s3Digest1))
	h.answer(http.MethodPut, "/config/s3/endpoint01", pbsData("null"))
	h.capture.reset()
	if status, body := h.call(t, http.MethodPut, "/s3-endpoints/endpoint01", update); status != http.StatusOK {
		t.Fatalf("update = %d %s", status, body)
	}
	calls := h.capture.received()
	form := calls[len(calls)-1].Form
	want := url.Values{"rate-in": {"20 MiB"}, "access-key": {"AKIAEXAMPLEKEY03"}, "secret-key": {"secret-value-03"}, "delete": {"region"}, "digest": {s3Digest1}}
	if !reflect.DeepEqual(form, want) {
		t.Errorf("PBS was sent %v, want %v (no access-key, no save token)", form, want)
	}
	audits := h.dbtx.auditInserts(t)
	if len(audits) != 1 || audits[0].Action != "pbs_s3_endpoint_updated" ||
		strings.Contains(string(audits[0].Details), "AKIA") || strings.Contains(string(audits[0].Details), `"access-key"`) {
		t.Errorf("audit rows = %+v, want one update that names no key", audits)
	}
}

// Create sends both keys to PBS and neither to an audit row or a response; a
// key PBS's refusal echoes is scrubbed; delete of an endpoint a datastore uses
// is 409 in PBS's own words; buckets are PBS's list.
func TestPBSS3EndpointCreateDeleteAndBuckets(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	mountPBSS3Routes(t, h)
	h.answer(http.MethodPost, "/config/s3", pbsData("null"))
	create := `{"endpoint_id":"endpoint01","endpoint":"s3.example.com","access-key":"AKIAEXAMPLEKEY01","secret-key":"secret-value-01",` +
		`"provider-quirks":["skip-if-none-match-header"],"path-style":true,"port":9000}`
	status, body := h.call(t, http.MethodPost, "/s3-endpoints", create)
	if status != http.StatusOK || strings.Contains(body, "secret-value-01") {
		t.Fatalf("create = %d %s", status, body)
	}
	calls := h.capture.received()
	want := url.Values{"id": {"endpoint01"}, "endpoint": {"s3.example.com"}, "access-key": {"AKIAEXAMPLEKEY01"},
		"secret-key": {"secret-value-01"}, "provider-quirks": {"skip-if-none-match-header"}, "path-style": {"true"}, "port": {"9000"}}
	if got := calls[len(calls)-1].Form; !reflect.DeepEqual(got, want) {
		t.Errorf("PBS was sent %v, want %v", got, want)
	}
	for _, a := range h.dbtx.auditInserts(t) {
		if strings.Contains(string(a.Details), "secret-value-01") || strings.Contains(string(a.Details), "AKIA") {
			t.Errorf("audit details %s carry a key", a.Details)
		}
	}

	// A key change reaches PBS and names no key in the audit row's fields.
	h.answer(http.MethodPut, "/config/s3/endpoint01", pbsData("null"))
	if status, body := h.call(t, http.MethodPut, "/s3-endpoints/endpoint01", `{"access-key":"AKIAEXAMPLEKEY02","secret-key":"secret-value-02"}`); status != http.StatusOK {
		t.Fatalf("key change = %d %s", status, body)
	}
	if form := h.capture.received()[len(h.capture.received())-1].Form; form.Get("secret-key") != "secret-value-02" {
		t.Errorf("PBS was sent %v, want the new keys", form)
	}
	for _, a := range h.dbtx.auditInserts(t) {
		for _, secret := range []string{"secret-value-0", "AKIA", `"access-key"`, `"secret-key"`} {
			if strings.Contains(string(a.Details), secret) {
				t.Errorf("audit details %s carry %q", a.Details, secret)
			}
		}
	}

	h.answer(http.MethodDelete, "/config/s3/endpoint01", pbsRefusal(http.StatusBadRequest, "in-use by datastore datastore01"))
	status, body = h.call(t, http.MethodDelete, "/s3-endpoints/endpoint01", "")
	if status != http.StatusConflict || !strings.Contains(body, "in-use by datastore datastore01") {
		t.Errorf("delete of an endpoint in use = %d %s, want 409 with PBS's sentence", status, body)
	}

	h.answer(http.MethodGet, "/config/s3/endpoint01/list-buckets", pbsData(`[{"name":"bucket01"},{"name":"bucket02"}]`))
	status, body = h.call(t, http.MethodGet, "/s3-endpoints/endpoint01/buckets", "")
	if status != http.StatusOK || !jsonEqual(body, `{"items":[{"name":"bucket01"},{"name":"bucket02"}],"total":2}`) {
		t.Errorf("buckets = %d %s", status, body)
	}

	h.answer(http.MethodPut, "/admin/s3/endpoint01/check", pbsData("null"))
	h.capture.reset()
	if status, body := h.call(t, http.MethodPost, "/s3-endpoints/endpoint01/check", `{"bucket":"bucket01","store-prefix":"datastore01"}`); status != http.StatusOK {
		t.Fatalf("check = %d %s", status, body)
	}
	calls = h.capture.received()
	if last := calls[len(calls)-1]; last.Method != http.MethodPut || last.Target != "/api2/json/admin/s3/endpoint01/check" ||
		!reflect.DeepEqual(last.Form, url.Values{"bucket": {"bucket01"}, "store-prefix": {"datastore01"}}) {
		t.Errorf("PBS saw %v, want PUT admin/s3/endpoint01/check with the bucket and prefix", last)
	}
}

// Pointing an endpoint's stored keys somewhere new needs a new secret key, as
// every address change does: an address, port, region, path style, fingerprint
// or node proxy changed or cleared without one is refused and audited, and a
// setting both sent and in delete (which PBS clears first) is refused too.
func TestPBSS3EndpointRedirectNeedsTheSecretKey(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, body string
		want       int
	}{
		{"endpoint changed", `{"endpoint":"s3.example.net"}`, http.StatusBadRequest},
		{"port cleared", `{"delete":["port"]}`, http.StatusBadRequest},
		{"fingerprint cleared", `{"delete":["fingerprint"]}`, http.StatusBadRequest},
		{"sent and deleted", `{"access-key":"a","secret-key":"secret-value-04","endpoint":"s3.example.net","delete":["endpoint"]}`, http.StatusBadRequest},
		{"endpoint changed with the secret key alone", `{"endpoint":"s3.example.net","secret-key":"secret-value-04"}`, http.StatusBadRequest},
		{"endpoint changed with the access key alone", `{"endpoint":"s3.example.net","access-key":"AKIAEXAMPLEKEY04"}`, http.StatusBadRequest},
		{"endpoint changed with both keys", `{"endpoint":"s3.example.net","access-key":"AKIAEXAMPLEKEY04","secret-key":"secret-value-04"}`, http.StatusOK},
		{"a rate limit needs none", `{"rate-in":"20 MiB"}`, http.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			mountPBSS3Routes(t, h)
			h.answer(http.MethodPut, "/config/s3/endpoint01", pbsData("null"))
			status, body := h.call(t, http.MethodPut, "/s3-endpoints/endpoint01", tt.body)
			if status != tt.want {
				t.Fatalf("%s = %d %s, want %d", tt.name, status, body, tt.want)
			}
			if tt.want == http.StatusBadRequest {
				for _, call := range h.capture.received() {
					if call.Method == http.MethodPut {
						t.Errorf("PBS was sent %v after a refusal", call)
					}
				}
			}
		})
	}
	h := newPBSHarness(t)
	mountPBSS3Routes(t, h)
	if status, _ := h.call(t, http.MethodPut, "/s3-endpoints/endpoint01", `{"endpoint":"s3.example.net"}`); status != http.StatusBadRequest {
		t.Fatalf("status %d", status)
	}
	if audits := h.dbtx.auditInserts(t); len(audits) != 1 || audits[0].Action != "pbs_credential_redirect_refused" {
		t.Errorf("audit rows %+v, want one pbs_credential_redirect_refused", audits)
	}
}

// A retarget points the datastores on the endpoint at another store, so it needs
// delete:backup as well as manage:pbs, before PBS is asked to write; a rate limit does not.
func TestPBSS3EndpointRetargetNeedsDeleteBackup(t *testing.T) {
	t.Parallel()
	const retarget = `{"endpoint":"s3.example.net","access-key":"AKIAEXAMPLEKEY04","secret-key":"secret-value-04"}`
	for _, tt := range []struct {
		name, body string
		grants     []string
		want       int
	}{
		{"a retarget, manage:pbs alone", retarget, []string{"manage:pbs"}, http.StatusForbidden},
		{"a retarget, with delete:backup", retarget, []string{"manage:pbs", "delete:backup"}, http.StatusOK},
		{"a rate limit, manage:pbs alone", `{"rate-in":"20 MiB"}`, []string{"manage:pbs"}, http.StatusOK},
	} {
		h := newPBSHarness(t)
		h.engine = newGrantEngine(tt.grants...)
		mountPBSS3Routes(t, h)
		h.answer(http.MethodPut, "/config/s3/endpoint01", pbsData("null"))
		status, body := h.call(t, http.MethodPut, "/s3-endpoints/endpoint01", tt.body)
		wrote := slices.ContainsFunc(h.capture.received(), func(call pbsCall) bool { return call.Method == http.MethodPut })
		if status != tt.want || wrote != (tt.want == http.StatusOK) {
			t.Errorf("%s: %d %s, PBS written %v; want %d", tt.name, status, body, wrote, tt.want)
		}
	}
}

// A host PBS cannot connect to is one fixed sentence, whatever PBS says of the
// refusal, the silence or the TLS service it met: its text would let a caller
// scan the network PBS sits on. Any other PBS error keeps its words.
func TestPBSReachedHostErrorIsFixedForAConnectFailure(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, route, suffix, pbsBody, want string
	}{
		{"S3 refused", "/s3-endpoints/endpoint01/buckets", "/list-buckets",
			`{"message":"error sending request for url (https://192.0.2.9:6379/): client error (Connect): tcp connect error: Connection refused (os error 111)"}`,
			"PBS could not connect to the S3 endpoint."},
		{"remote timeout", "/remotes/remote01/datastores", "/scan",
			`{"message":"error trying to connect: operation timed out"}`, "PBS could not connect to the remote."},
		{"remote TLS", "/remotes/remote01/datastores/datastore02/namespaces", "/namespaces",
			`{"message":"error trying to connect: invalid peer certificate: UnknownIssuer"}`, "PBS could not connect to the remote."},
		{"remote other", "/remotes/remote01/datastores", "/scan",
			`{"message":"remote authentication failed"}`, "remote authentication failed"},
		// PBS puts the remote's name in its message: one named like a TLS term is not a connect failure.
		{"remote named pbs-tls", "/remotes/remote01/datastores", "/scan",
			`{"message":"remote 'pbs-tls': authentication failed"}`, "remote 'pbs-tls': authentication failed"},
	} {
		h := newPBSHarness(t)
		name := apischema.Property{Type: apischema.String}
		h.mount(http.MethodGet, "/s3-endpoints/:endpoint_id/buckets", compiledMirror(t, apischema.Properties{"endpoint_id": name}), h.handler.ListPBSS3Buckets)
		h.mount(http.MethodGet, "/remotes/:remote/datastores", compiledMirror(t, apischema.Properties{"remote": name}), h.handler.ScanRemoteDatastores)
		h.mount(http.MethodGet, "/remotes/:remote/datastores/:store/namespaces",
			compiledMirror(t, apischema.Properties{"remote": name, "store": name}), h.handler.ScanRemoteNamespaces)
		h.answer(http.MethodGet, tt.suffix, pbsAnswer{status: http.StatusBadRequest, body: tt.pbsBody})

		status, body := h.call(t, http.MethodGet, tt.route, "")
		fixed := strings.HasPrefix(tt.want, "PBS could not")
		if !strings.Contains(body, tt.want) || fixed && (status != http.StatusBadGateway || strings.Contains(body, "192.0.2.9") ||
			strings.Contains(body, "refused") || strings.Contains(body, "certificate")) {
			t.Errorf("%s: %d %s, want %q", tt.name, status, body, tt.want)
		}
	}
}
