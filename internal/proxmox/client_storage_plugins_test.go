package proxmox

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
)

// The answer in the shape of API2/Plugins/Storage/Plugin.pm: flags as 0/1, a
// default as string, number or boolean, the display name under "display-name".
const storagePluginsAnswer = `{"data":[{"type":"custom01","origin":"custom","display-name":"Custom 01",` +
	`"content":{"supported":["images","none"],"default":["images"]},"schema":{` +
	`"endpoint":{"type":"string","title":"Endpoint","optional":0,"fixed":1,"sensitive":0,"x-advanced":0,"x-hidden":0,"maxLength":64},` +
	`"apisecret":{"type":"string","optional":0,"sensitive":1,"x-advanced":0,"x-hidden":0},` +
	`"timeout":{"type":"integer","optional":1,"minimum":1,"default":120,"x-advanced":1,"x-hidden":0},` +
	`"thin":{"type":"boolean","optional":1,"default":true,"enum":["a","b"],"x-advanced":0,"x-hidden":1}}}]}`

func TestListStoragePlugins_Decode(t *testing.T) {
	t.Parallel()
	var query url.Values
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/plugins/storage/plugin": func(w http.ResponseWriter, r *http.Request) {
			query = r.URL.Query()
			_, _ = w.Write([]byte(storagePluginsAnswer))
		},
	})
	defer srv.Close()
	plugins, err := newTestClient(t, srv.URL).ListStoragePlugins(context.Background(), "custom")
	if err != nil {
		t.Fatalf("ListStoragePlugins: %v", err)
	}
	if query.Get("origin") != "custom" {
		t.Errorf("origin = %q, want custom", query.Get("origin"))
	}
	if len(plugins) != 1 || plugins[0].DisplayName != "Custom 01" || !slices.Equal(plugins[0].Content.Default, []string{"images"}) {
		t.Fatalf("plugin = %+v", plugins)
	}
	got := plugins[0].Schema
	if !got["endpoint"].Fixed || got["endpoint"].Optional || got["apisecret"].Sensitive != true ||
		got["timeout"].Default != "120" || !got["timeout"].Advanced || got["thin"].Default != "1" || !got["thin"].Hidden {
		t.Errorf("schema = %+v", got)
	}
	if want := []string{"apisecret"}; !slices.Equal(plugins[0].SensitiveProperties(), want) {
		t.Errorf("sensitive = %v, want %v", plugins[0].SensitiveProperties(), want)
	}
}

func TestListStoragePlugins_UnavailableNodes(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusNotImplemented, http.StatusNotFound} {
		srv := newTestServer(t, map[string]http.HandlerFunc{
			"/api2/json/plugins/storage/plugin": func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"data":null,"message":"no such method"}`))
			},
		})
		_, err := newTestClient(t, srv.URL).ListStoragePlugins(context.Background(), "")
		srv.Close()
		if !IsStoragePluginsUnavailable(err) {
			t.Errorf("status %d: err = %v, want unavailable", status, err)
		}
	}
}

// A plugin's sensitive setting has a name no fixed list knows: WithSecretKeys is
// how a refusal that repeats its value is scrubbed.
func TestWithSecretKeys_ScrubsAPluginsSensitiveSetting(t *testing.T) {
	t.Parallel()
	const canary = "CANARY-plugin-secret-value"
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/storage": func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"data":null,"message":"value '` + r.Form.Get("apisecret") + `' refused"}`))
		},
	})
	defer srv.Close()
	form := url.Values{"storage": {"store01"}, "type": {"custom01"}, "apisecret": {canary}}
	plain := newTestClient(t, srv.URL)
	_, err := plain.CreateStorage(context.Background(), form)
	if err == nil || !strings.Contains(err.Error(), canary) {
		t.Fatalf("precondition: an unmarked setting should be echoed, got %v", err)
	}
	_, err = plain.WithSecretKeys([]string{"apisecret"}).CreateStorage(context.Background(), form)
	if err == nil || strings.Contains(err.Error(), canary) || !strings.Contains(err.Error(), "refused") {
		t.Errorf("a marked setting should be scrubbed from %v", err)
	}
}

// A plugin without content or schema is sent as empty lists and objects, never null.
func TestListStoragePlugins_NoNulls(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/plugins/storage/plugin": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":[{"type":"custom01","origin":"custom"}]}`))
		},
	})
	defer srv.Close()
	plugins, err := newTestClient(t, srv.URL).ListStoragePlugins(context.Background(), "")
	if err != nil {
		t.Fatalf("ListStoragePlugins: %v", err)
	}
	raw, _ := json.Marshal(plugins)
	if strings.Contains(string(raw), "null") {
		t.Errorf("a null in %s", raw)
	}
}

// A key marked secret for a request wins over the target-endpoint rule, which
// scrubs only the token half: the whole value is scrubbed.
func TestWithSecretKeys_BeatsTargetEndpoint(t *testing.T) {
	t.Parallel()
	a := &apiClient{extraSecretKeys: map[string]bool{"target-endpoint": true}}
	value := "apitoken=PVEAPIToken=u@pam!t=TOKENHALF,host=CANARY-host"
	form := url.Values{"target-endpoint": {value}}
	if got := a.requestSecrets(form).scrub("refused " + value); strings.Contains(got, "CANARY-host") {
		t.Errorf("host half left in %q", got)
	}
}
