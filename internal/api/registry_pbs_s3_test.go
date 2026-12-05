package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
)

// Through the real registry (not a handler test's mirror of it): an S3 endpoint's
// id is a path parameter of a change, so a body that repeats it is refused, and
// the create, which has no such path, takes it in its body.
func TestPBSS3EndpointIDTravelsWhereItIsDeclared(t *testing.T) {
	t.Parallel()
	put := declaredEndpoint(t, fiber.MethodPut, pbsBackupScope+"/s3-endpoints/:endpoint_id")
	post := declaredEndpoint(t, fiber.MethodPost, pbsBackupScope+"/s3-endpoints")
	for _, tt := range []struct {
		name, method, path, body string
		e                        Endpoint
		want                     int
	}{
		{"change, id in the path", http.MethodPut, "/s3-endpoints/endpoint01", `{"rate-in":"10 MiB"}`, put, http.StatusNoContent},
		{"change, id repeated in the body", http.MethodPut, "/s3-endpoints/endpoint01",
			`{"endpoint_id":"endpoint01","rate-in":"10 MiB"}`, put, http.StatusBadRequest},
		{"create, id in the body", http.MethodPost, "/s3-endpoints",
			`{"endpoint_id":"endpoint01","endpoint":"s3.example.com","access-key":"a","secret-key":"b"}`, post, http.StatusNoContent},
	} {
		cap := &capture{}
		probe := tt.e
		probe.Handler = cap.handler()
		probe.Permissions = Permissions{SelfService: "parameter fixture; authorization is exercised separately"}
		app := newRegistryApp(t, noAuth(), probe)
		target := "/api/v1/pbs-servers/" + testClusterID + tt.path
		req := httptest.NewRequest(tt.method, target, strings.NewReader(tt.body))
		req.Header.Set("Content-Type", "application/json")
		if status, env := send(t, app, req); status != tt.want {
			t.Errorf("%s: status %d (%q), want %d", tt.name, status, env.Message, tt.want)
		}
	}
}

// PBS builds an shmem file name from the datastore name of a check or a reset
// and follows "..": the name is held to a PBS safe id.
func TestPBSS3CounterDatastoreNameIsASafeID(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		route, field, prefix string
		want                 int
	}{
		{"check", "store-prefix", "datastore01", http.StatusNoContent},
		{"check", "store-prefix", "..", http.StatusBadRequest},
		{"check", "store-prefix", "../x", http.StatusBadRequest},
		{"reset-counters", "store", "datastore01", http.StatusNoContent},
		{"reset-counters", "store", "..", http.StatusBadRequest},
	} {
		probe := declaredEndpoint(t, fiber.MethodPost, pbsBackupScope+"/s3-endpoints/:endpoint_id/"+tt.route)
		probe.Handler = (&capture{}).handler()
		probe.Permissions = Permissions{SelfService: "parameter fixture; authorization is exercised separately"}
		app := newRegistryApp(t, noAuth(), probe)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/pbs-servers/"+testClusterID+"/s3-endpoints/endpoint01/"+tt.route,
			strings.NewReader(`{"bucket":"bucket01","`+tt.field+`":"`+tt.prefix+`"}`))
		req.Header.Set("Content-Type", "application/json")
		if status, env := send(t, app, req); status != tt.want {
			t.Errorf("store-prefix %q: status %d (%q), want %d", tt.prefix, status, env.Message, tt.want)
		}
	}
}
