package api

import (
	"encoding/base64"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// metricServerRouteCount is how many endpoints registerMetricServerEndpoints
// declares.
const metricServerRouteCount = 5

// metricServerLegacyPermissions is the permission each handler checked with a
// hand-placed requireClusterPerm call BEFORE Phase 6j, transcribed from
// `git show HEAD:internal/api/handlers/metric_servers.go` at commit eaeafa7 —
// five handlers, five calls, every one cluster-scoped on the CLUSTER resource
// rather than on a metric_server resource of its own.
//
// That is carried across unchanged and deliberately: these endpoints edit the
// cluster's status.cfg, so the permission that opens them is the one that edits
// the cluster. Introducing a narrower resource would be a permission-catalogue
// change, not a migration.
var metricServerLegacyPermissions = map[string]string{
	"GET /api/v1/clusters/:cluster_id/metric-servers":               "view:cluster",
	"POST /api/v1/clusters/:cluster_id/metric-servers":              "manage:cluster",
	"GET /api/v1/clusters/:cluster_id/metric-servers/:server_id":    "view:cluster",
	"PUT /api/v1/clusters/:cluster_id/metric-servers/:server_id":    "manage:cluster",
	"DELETE /api/v1/clusters/:cluster_id/metric-servers/:server_id": "manage:cluster",
}

func declaredMetricServerEndpoints(t *testing.T) map[string]Endpoint {
	t.Helper()
	return declaredEndpointsWhere(t, underPath(metricServerScope))
}

// TestMetricServerRoutesDeclareTheSamePermissionTheyEnforced is the tally that
// makes deleting five requireClusterPerm calls a refactor rather than a change.
func TestMetricServerRoutesDeclareTheSamePermissionTheyEnforced(t *testing.T) {
	declared := declaredMetricServerEndpoints(t)
	if len(declared) != metricServerRouteCount {
		t.Fatalf("the registry declares %d metric-server routes, want %d", len(declared), metricServerRouteCount)
	}
	if len(metricServerLegacyPermissions) != metricServerRouteCount {
		t.Fatalf("metricServerLegacyPermissions has %d entries, want %d",
			len(metricServerLegacyPermissions), metricServerRouteCount)
	}

	var view, manage int
	for key, want := range metricServerLegacyPermissions {
		switch want {
		case "view:cluster":
			view++
		case "manage:cluster":
			manage++
		}
		e, ok := declared[key]
		if !ok {
			t.Errorf("%s was gated %s before the migration but is not declared in the registry", key, want)
			continue
		}
		if e.Permissions.Check == nil {
			t.Errorf("%s declares %q rather than a Check", key, e.Permissions.Describe())
			continue
		}
		if got := e.Permissions.Describe(); got != want {
			t.Errorf("%s declares %q but the handler enforced %q before the migration", key, got, want)
		}
		if e.Permissions.Check.Scope != ScopeCluster {
			t.Errorf("%s is %s-scoped; requireClusterPerm resolved the cluster from the path", key, e.Permissions.Check.Scope)
		}
	}
	if view != 2 || manage != 3 {
		t.Errorf("the tally splits %d view:cluster / %d manage:cluster, want 2 / 3", view, manage)
	}

	for key := range declared {
		if _, listed := metricServerLegacyPermissions[key]; !listed {
			t.Errorf("%s is declared but is not in metricServerLegacyPermissions", key)
		}
	}
}

// TestMetricServerCreateTakesIDUnderItsAlias is the assertion behind the one
// declaration in this domain that could not use the wire name it was given.
//
// checkPathParams refuses a parameter NAMED "id" that resolves to anything but
// the path, because clusterIDFromParam reads TWO names — cluster_id, falling
// back to id — so "id" is a name the permission gate also reads. The create
// body genuinely carries one, so it is declared as server_id with "id" as its
// alias, and BOTH spellings have to keep working: the dialog sends "id".
func TestMetricServerCreateTakesIDUnderItsAlias(t *testing.T) {
	e := declaredEndpoint(t, fiber.MethodPost, metricServerScope)
	if _, wrong := e.Parameters["id"]; wrong {
		t.Fatal("the create body declares a parameter literally named id; checkPathParams refuses that " +
			"on a cluster-scoped route, and Register would have panicked")
	}
	if got := e.Parameters["server_id"].Alias; got != "id" {
		t.Fatalf("server_id declares alias %q, want id — the dialog sends id and would otherwise get "+
			"\"unknown parameter\"", got)
	}

	target := strings.ReplaceAll(metricServerScope, ":cluster_id", testClusterID)
	for _, spelling := range []string{"id", "server_id"} {
		cap := &capture{}
		probe := e
		probe.Handler = cap.handler()
		probe.Permissions = Permissions{SelfService: "parameter fixture; authorization is exercised separately"}
		app := newRegistryApp(t, noAuth(), probe)

		body := `{"` + spelling + `":"influx01","type":"influxdb","server":"metrics.example.com","port":8086}`
		status, env := send(t, app, jsonRequest(http.MethodPost, target, body))
		if status != fiber.StatusNoContent {
			t.Fatalf("spelling %q: status = %d (%q), want 204", spelling, status, env.Message)
		}
		if got := cap.params.String("server_id"); got != "influx01" {
			t.Errorf("spelling %q reached the handler as server_id=%q", spelling, got)
		}
	}
}

// TestMetricServerFlagsStayTristate pins the PVE 0/1 flags.
//
// Proxmox reads an absent option as "leave the stored value alone" and an
// explicit 0 as "turn it off" — the same absent-versus-zero distinction that
// destroyed a VM's boot disk through disks/attach. The handler keeps the two
// apart with p.OptInt, which a declared default cannot fool
// (apischema.Property.Default); a Default would still document every save
// that never touched the checkbox as writing it.
func TestMetricServerFlagsStayTristate(t *testing.T) {
	const path = metricServerScope + "/:server_id"
	e := declaredEndpoint(t, fiber.MethodPut, path)
	for _, name := range []string{"disable", "verify-certificate", "otel-verify-ssl"} {
		prop := e.Parameters[name]
		if !prop.Optional {
			t.Errorf("%s is required on the update; the dialog saves without it", name)
		}
		if prop.Default != nil {
			t.Errorf("%s declares default %#v; an omitted one leaves the stored value alone, and a "+
				"default would document it as written", name, prop.Default)
		}
	}

	target := strings.NewReplacer(":cluster_id", testClusterID, ":server_id", "influx01").Replace(path)
	cap := &capture{}
	probe := e
	probe.Handler = cap.handler()
	probe.Permissions = Permissions{SelfService: "parameter fixture; authorization is exercised separately"}
	app := newRegistryApp(t, noAuth(), probe)

	body := `{"server":"192.0.2.30","port":8089,"disable":0}`
	if status, env := send(t, app, jsonRequest(http.MethodPut, target, body)); status != fiber.StatusNoContent {
		t.Fatalf("status = %d (%q), want 204", status, env.Message)
	}
	if value, supplied := cap.params.OptInt("disable"); !supplied || value != 0 {
		t.Errorf("an explicit disable:0 read back as (%d, supplied=%v)", value, supplied)
	}
	if _, supplied := cap.params.OptInt("verify-certificate"); supplied {
		t.Error("verify-certificate reads as supplied on a body that omitted it")
	}
}

// TestMetricServerTokenIsWriteOnly is the secret-handling assertion this domain
// needed.
//
// The InfluxDB token is a credential the caller sends and neither read endpoint
// returns. What the declaration can say is that it is optional and bounded; what
// this pins in addition is that no audit row is built from Params.Raw(), which
// would publish the token to every Viewer — view:audit is a default Viewer
// grant. The handler-side half is
// handlers.TestGuard_MetricServerAuditOmitsTheToken.
func TestMetricServerTokenIsWriteOnly(t *testing.T) {
	for _, tt := range []struct {
		method string
		path   string
	}{
		{fiber.MethodPost, metricServerScope},
		{fiber.MethodPut, metricServerScope + "/:server_id"},
	} {
		prop := declaredEndpoint(t, tt.method, tt.path).Parameters["token"]
		if !prop.Optional {
			t.Errorf("%s %s: token is required; a graphite server has none", tt.method, tt.path)
		}
		if prop.Default != nil {
			t.Errorf("%s %s: token declares a default; a credential must never have one", tt.method, tt.path)
		}
		if !strings.Contains(prop.Description, "Write-only") {
			t.Errorf("%s %s: the token description does not say it is write-only: %q",
				tt.method, tt.path, prop.Description)
		}
	}
}

// TestMetricServerRequestsReachProxmoxAsProxmoxTakesThem follows a body through
// the real declaration and handler to the form Proxmox receives (07.1, 07.2),
// and a read back to the caller (07.6): Proxmox refuses an update without
// server or port, and returns OpenTelemetry headers, which Nexara does not.
func TestMetricServerRequestsReachProxmoxAsProxmoxTakesThem(t *testing.T) {
	t.Parallel()
	headers := base64.StdEncoding.EncodeToString([]byte(`{"Authorization":"Bearer s3cret-otel"}`))
	attrs := base64.StdEncoding.EncodeToString([]byte(`{"environment":"test"}`))
	byID := metricServerScope + "/:server_id"
	influx := `{"type":"influxdb","server":"192.0.2.30","port":8086,"influxdbproto":"https","verify-certificate":1,"api-path-prefix":"influx"}`
	read := `{"type":"opentelemetry","server":"192.0.2.10","port":4318,"otel-protocol":"https","otel-timeout":5,` +
		`"otel-verify-ssl":0,"otel-headers":"` + headers + `"}`
	for _, tt := range []struct {
		name, method, route, target, body string
		status                            int
		want                              url.Values // the form sent, whole; nil when nothing may be sent
		reply                             []string   // in the answer
		withheld                          string     // nowhere in the answer or the audit row
	}{
		{name: "an update without server", method: fiber.MethodPut, route: byID, target: "/otel01",
			body: `{"port":4318,"disable":1}`, status: fiber.StatusBadRequest},
		{name: "an update without port", method: fiber.MethodPut, route: byID, target: "/otel01",
			body: `{"server":"192.0.2.10","disable":1}`, status: fiber.StatusBadRequest},
		{name: "an OpenTelemetry create", method: fiber.MethodPost, route: metricServerScope,
			body: `{"id":"otel01","type":"opentelemetry","server":"192.0.2.10","port":4317,"otel-protocol":"http",` +
				`"otel-path":"/v1/metrics","otel-timeout":10,"otel-headers":"` + headers + `","otel-verify-ssl":0,` +
				`"otel-max-body-size":1024,"otel-resource-attributes":"` + attrs + `","otel-compression":"none"}`,
			status: fiber.StatusCreated, want: url.Values{"type": {"opentelemetry"}, "server": {"192.0.2.10"},
				"port": {"4317"}, "otel-protocol": {"http"}, "otel-path": {"/v1/metrics"}, "otel-timeout": {"10"},
				"otel-headers": {headers}, "otel-verify-ssl": {"0"}, "otel-max-body-size": {"1024"},
				"otel-resource-attributes": {attrs}, "otel-compression": {"none"}}, withheld: headers},
		{name: "an InfluxDB update behind a proxy", method: fiber.MethodPut, route: byID, target: "/influx01",
			body:   `{"server":"192.0.2.30","port":8086,"api-path-prefix":"influx"}`,
			status: fiber.StatusOK, want: url.Values{"server": {"192.0.2.30"}, "port": {"8086"}, "api-path-prefix": {"influx"}}},
		{name: "an InfluxDB update moving the server without the token", method: fiber.MethodPut, route: byID,
			target: "/influx01", body: `{"server":"198.51.100.7","port":8086}`, status: fiber.StatusBadRequest},
		{name: "an InfluxDB update moving the server with the token", method: fiber.MethodPut, route: byID,
			target: "/influx01", body: `{"server":"198.51.100.7","port":8086,"token":"new-token"}`, status: fiber.StatusOK,
			want: url.Values{"server": {"198.51.100.7"}, "port": {"8086"}, "token": {"new-token"}}, withheld: "new-token"},
		{name: "an InfluxDB UDP server moves without a token", method: fiber.MethodPut, route: byID, target: "/influxudp01",
			body: `{"server":"198.51.100.7","port":8090}`, status: fiber.StatusOK,
			want: url.Values{"server": {"198.51.100.7"}, "port": {"8090"}}},
		{name: "an InfluxDB prefix deleted without the token", method: fiber.MethodPut, route: byID, target: "/influx01",
			body: `{"server":"192.0.2.30","port":8086,"delete":"api-path-prefix"}`, status: fiber.StatusBadRequest},
		{name: "an OpenTelemetry server moves without its headers", method: fiber.MethodPut, route: byID, target: "/otel01",
			body: `{"server":"198.51.100.7","port":4318}`, status: fiber.StatusBadRequest},
		{name: "an OpenTelemetry server with emptied headers moves", method: fiber.MethodPut, route: byID, target: "/otelnone01",
			body: `{"server":"198.51.100.7","port":4318}`, status: fiber.StatusOK,
			want: url.Values{"server": {"198.51.100.7"}, "port": {"4318"}}},
		{name: "an OpenTelemetry server moves with its headers", method: fiber.MethodPut, route: byID, target: "/otel01",
			body: `{"server":"198.51.100.7","port":4318,"otel-headers":"` + headers + `"}`, status: fiber.StatusOK,
			want: url.Values{"server": {"198.51.100.7"}, "port": {"4318"}, "otel-headers": {headers}}, withheld: headers},
		{name: "an update keeping the headers", method: fiber.MethodPut, route: byID, target: "/otel01",
			body: `{"server":"192.0.2.10","port":4318,"otel-timeout":3}`, status: fiber.StatusOK,
			want: url.Values{"server": {"192.0.2.10"}, "port": {"4318"}, "otel-timeout": {"3"}}, withheld: headers},
		{name: "a read", method: fiber.MethodGet, route: byID, target: "/otel01", status: fiber.StatusOK,
			reply: []string{`"otel-timeout":5`, `"otel-verify-ssl":0`, `"otel-protocol":"https"`}, withheld: headers},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve, dbtx := &haCreatePVE{replies: map[string]string{"GET /api2/json/cluster/metrics/server/otel01": read,
				"GET /api2/json/cluster/metrics/server/influx01": influx,
				"GET /api2/json/cluster/metrics/server/otelnone01": `{"type":"opentelemetry","server":"192.0.2.10","port":4318,"otel-headers":"` +
					base64.StdEncoding.EncodeToString([]byte("{}")) + `"}`,
				"GET /api2/json/cluster/metrics/server/influxudp01": `{"type":"influxdb","server":"192.0.2.30","port":8089}`}}, &haCreateDBTX{}
			e := declaredEndpoint(t, tt.method, tt.route)
			h := handlers.NewMetricServerHandler(db.New(dbtx), haCreateEncKey, nil)
			e.Handler = map[string]Handler{fiber.MethodGet: h.GetServer, fiber.MethodPost: h.CreateServer,
				fiber.MethodPut: h.UpdateServer}[tt.method]
			app := newHAStandInApp(t, e, pve, dbtx, map[string]bool{"view:cluster": true, "manage:cluster": true})
			req := jsonRequest(tt.method, strings.ReplaceAll(metricServerScope, ":cluster_id", testClusterID)+tt.target, tt.body)
			req.Header.Set("X-Test-User", "yes")
			status, answer := sendBody(t, app, req)
			if status != tt.status {
				t.Fatalf("status = %d (%s), want %d", status, answer, tt.status)
			}
			pve.mu.Lock()
			var sent []url.Values
			for _, r := range pve.seen {
				if r.method != http.MethodGet {
					sent = append(sent, r.form)
				}
			}
			pve.mu.Unlock()
			want := []url.Values{}
			if tt.want != nil {
				want = append(want, tt.want)
			}
			if !slices.EqualFunc(sent, want, func(a, b url.Values) bool { return maps.EqualFunc(a, b, slices.Equal) }) {
				t.Errorf("Proxmox was sent %v, want %v", sent, want)
			}
			for _, part := range tt.reply {
				if !strings.Contains(string(answer), part) {
					t.Errorf("the answer %s lacks %s", answer, part)
				}
			}
			dbtx.mu.Lock()
			for _, row := range dbtx.audits {
				details, _ := row[5].(json.RawMessage)
				answer = append(answer, details...)
			}
			dbtx.mu.Unlock()
			if tt.withheld != "" && strings.Contains(string(answer), tt.withheld) {
				t.Errorf("the answer or the audit row carries the headers: %s", answer)
			}
		})
	}
}

// TestEveryMetricServerEndpointIsDocumented holds the declarations to the
// standard that makes this whole effort worth doing.
func TestEveryMetricServerEndpointIsDocumented(t *testing.T) {
	for key, e := range declaredMetricServerEndpoints(t) {
		if err := e.Parameters.Compile(); err != nil {
			t.Errorf("%s: %v", key, err)
		}
		if strings.TrimSpace(e.Description) == "" {
			t.Errorf("%s has no description", key)
		}
		if e.Group != "Metrics" {
			t.Errorf("%s is in group %q, want Metrics", key, e.Group)
		}
		names := pathParamNames(e.Path)
		if len(names) == 0 || names[0] != "cluster_id" {
			t.Errorf("%s has path parameters %v; :cluster_id must be the first", key, names)
		}
		for name, prop := range e.Parameters {
			if strings.TrimSpace(prop.Description) == "" {
				t.Errorf("%s: parameter %q has no description", key, name)
			}
		}
	}
}
