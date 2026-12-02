package proxmox

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A webhook's headers, body and secrets can carry a credential, and are sent under
// names pvefield.Secret does not all know: an error that repeats the form, or a
// value decoded, must repeat none of it.
func TestNotifyEndpointErrorsRepeatNoWebhookValues(t *testing.T) {
	t.Parallel()
	const header, secret, body = "Bearer s3cret-hdr", "s3cret-hook", `{"key":"s3cret-body"}`
	enc := base64.StdEncoding.EncodeToString
	params := WebhookParams{URL: "https://hooks.example.com/in", Method: "post",
		Header: []NotifySecret{NotifySecret("name=Authorization,value=" + enc([]byte(header)))},
		Body:   NotifySecret(enc([]byte(body))),
		Secret: []NotifySecret{NotifySecret("name=token,value=" + enc([]byte(secret)))}}
	for name, echo := range map[string]string{
		"a header as sent": "name=Authorization,value=" + enc([]byte(header)), "a header's value": header,
		"the body as sent": enc([]byte(body)), "the body decoded": body,
		"a secret as sent": "name=token,value=" + enc([]byte(secret)), "a secret's value": secret,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(w, "Failed to parse '"+echo+"'\n")
			}))
			t.Cleanup(srv.Close)
			err := newTestClient(t, srv.URL).Notifications().CreateEndpoint(context.Background(), "hzwh01", params)
			if err == nil || strings.Contains(err.Error(), echo) || !strings.Contains(err.Error(), "Failed to parse") {
				t.Fatalf("err = %v, want the refusal without %q", err, echo)
			}
		})
	}
}
