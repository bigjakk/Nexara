package handlers

import (
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// oneOffMirror mirrors a one-off route's parameters (registerPBSOneOffSyncEndpoints).
func oneOffMirror(t *testing.T) apischema.Properties {
	text := apischema.Property{Type: apischema.String, Optional: true}
	list := apischema.Property{Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}}
	props := apischema.Properties{"store": {Type: apischema.String}, "ns": text, "remote-ns": text,
		"group-filter": list, "decryption-keys": list, "encryption-key": text, "resync-corrupt": {Type: apischema.Boolean, Optional: true}}
	for _, key := range oneOffTextOptions {
		props[key] = text
	}
	for _, key := range oneOffCountOptions {
		props[key] = apischema.Property{Type: apischema.Integer, Optional: true}
	}
	for _, key := range oneOffFlagOptions {
		props[key] = apischema.Property{Type: apischema.Boolean, Optional: true}
	}
	return compiledMirror(t, props)
}

// A one-off pull or push sends PBS what the caller named under PBS's names (a
// list as repeated keys, the root namespace not at all), answers and tracks the
// task, and needs what the matching job does: delete:backup with
// remove-vanished, manage:pbs with a key; a push to a PBS known to be older than
// 3.3 is 501 without asking it.
func TestOneOffSync(t *testing.T) {
	t.Parallel()
	const path = "/datastores/datastore01/"
	base := `"remote":"remote01","remote-store":"datastore02"`
	for _, tt := range []struct {
		name, route, body, version string
		grants                     []string
		status                     int
		form                       url.Values // nil: PBS must not be asked
	}{
		{"a pull", "pull", `{` + base + `,"ns":"","remote-ns":"ns01","group-filter":["type:vm","exclude:group:vm/101"],` +
			`"transfer-last":2,"resync-corrupt":false}`, "", []string{"manage:backup"}, http.StatusOK,
			url.Values{"store": {"datastore01"}, "remote": {"remote01"}, "remote-store": {"datastore02"},
				"remote-ns": {"ns01"}, "group-filter": {"type:vm", "exclude:group:vm/101"}, "transfer-last": {"2"},
				"resync-corrupt": {"false"}}},
		{"a push with a key", "push", `{` + base + `,"encryption-key":"hzkey01","remove-vanished":true}`, "",
			[]string{"manage:backup", "delete:backup", "manage:pbs"}, http.StatusOK,
			url.Values{"store": {"datastore01"}, "remote": {"remote01"}, "remote-store": {"datastore02"},
				"encryption-key": {"hzkey01"}, "remove-vanished": {"true"}}},
		{"remove-vanished without delete:backup", "pull", `{` + base + `,"remove-vanished":true}`, "",
			[]string{"manage:backup"}, http.StatusForbidden, nil},
		{"a key without manage:pbs", "pull", `{` + base + `,"decryption-keys":["hzkey01"]}`, "",
			[]string{"manage:backup"}, http.StatusForbidden, nil},
		{"PBS's own refusal", "pull", `{"remote-store":"datastore01"}`, "", []string{"manage:backup"}, http.StatusBadRequest, nil},
		{"a push to a PBS before 3.3", "push", `{` + base + `}`, `{"version":"3.2","release":"10","repoid":"0123abcd"}`,
			[]string{"manage:backup"}, http.StatusNotImplemented, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			h.engine = newGrantEngine(tt.grants...)
			push := tt.route == "push"
			h.mount(http.MethodPost, "/datastores/:store/"+tt.route, oneOffMirror(t), map[bool]func(fiber.Ctx, *apischema.Params) error{
				false: h.handler.PullDatastore, true: h.handler.PushDatastore}[push])
			h.answer(http.MethodPost, "/"+tt.route, pbsData(`"`+pbsUPIDSample+`"`))
			if tt.status == http.StatusBadRequest {
				h.answer(http.MethodPost, "/"+tt.route, pbsRefusal(http.StatusBadRequest, "can't sync to same datastore"))
			}
			if tt.version != "" {
				h.answer(http.MethodGet, "/version", pbsData(tt.version))
			}
			status, body := h.call(t, http.MethodPost, path+tt.route, tt.body)
			if status != tt.status {
				t.Fatalf("status %d (%s), want %d", status, body, tt.status)
			}
			var posts []url.Values
			for _, call := range h.capture.received() {
				if call.Method == http.MethodPost {
					posts = append(posts, call.Form)
				}
			}
			if tt.status == http.StatusBadRequest {
				return // PBS's own refusal, passed on as 400
			}
			if tt.form == nil {
				if len(posts) != 0 {
					t.Errorf("PBS was asked %v, want nothing", posts)
				}
				return
			}
			if !reflect.DeepEqual(posts, []url.Values{tt.form}) || !strings.Contains(body, pbsUPIDSample) {
				t.Errorf("PBS was sent %v and the answer was %s, want %v and the task", posts, body, tt.form)
			}
		})
	}
}

// Pull metrics are PBS's points as items, the history window sent only with
// history, and a role without view:backup is refused before PBS is asked.
func TestPBSPullMetrics(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	h.mount(http.MethodGet, "/pull-metrics", apischema.Properties{
		"history":    {Type: apischema.Boolean, Optional: true},
		"start-time": {Type: apischema.Integer, Optional: true}}, h.handler.GetPBSPullMetrics)
	h.answer(http.MethodGet, "/status/metrics", pbsData(`{"data":[{"id":"host","metric":"cpu_current",`+
		`"timestamp":1700000000,"type":"gauge","value":0.5}]}`))
	h.engine = newGrantEngine("view:pbs")
	if status, _ := h.call(t, http.MethodGet, "/pull-metrics", ""); status != http.StatusForbidden || len(h.capture.received()) != 0 {
		t.Fatalf("without view:backup: status %d, PBS asked %v", status, h.capture.received())
	}
	h.engine = newGrantEngine("view:pbs", "view:backup")
	status, body := h.call(t, http.MethodGet, "/pull-metrics?history=true&start-time=1700000000", "")
	if status != http.StatusOK || !jsonEqual(body, `{"items":[{"id":"host","metric":"cpu_current","timestamp":1700000000,"type":"gauge","value":0.5}],"total":1}`) {
		t.Fatalf("pull metrics = %d %s", status, body)
	}
	calls := h.capture.received()
	if got := calls[len(calls)-1].Target; got != "/api2/json/status/metrics?history=true&start-time=1700000000" {
		t.Errorf("PBS was asked %s", got)
	}
}
