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

// An OpenTelemetry server's headers can carry a bearer token, and are sent
// under a name pvefield.Secret does not know: an error that repeats the form,
// or the headers decoded, or one header's value, must repeat none of it.
func TestMetricServerErrorsRepeatNoOTelHeaders(t *testing.T) {
	t.Parallel()
	const decoded, value = `{"Authorization":"Bearer s3cret-otel"}`, "Bearer s3cret-otel"
	headers := base64.StdEncoding.EncodeToString([]byte(decoded))
	for name, echo := range map[string]string{"as sent": headers, "decoded": decoded, "one value": value} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(w, "Failed to parse headers '"+echo+"'\n")
			}))
			t.Cleanup(srv.Close)
			err := newTestClient(t, srv.URL).CreateMetricServer(context.Background(), CreateMetricServerParams{
				ID: "otel01", Type: "opentelemetry", Server: "192.0.2.10", Port: 4318,
				MetricServerOTel: MetricServerOTel{OTelHeaders: headers},
			})
			if err == nil || strings.Contains(err.Error(), echo) || !strings.Contains(err.Error(), "Failed to parse headers") {
				t.Fatalf("err = %v, want the refusal without %q", err, echo)
			}
		})
	}
}
