package api

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// noopHandler is a stand-in for a real handler in declaration tests: none
// of them issues a request, so the body never runs.
func noopHandler(_ fiber.Ctx, _ *apischema.Params) error { return nil }

// validEndpoint is the shape every case in this file starts from, so that
// each one differs from a working declaration in exactly one way.
func validEndpoint() Endpoint {
	return Endpoint{
		Method:      fiber.MethodGet,
		Path:        "/api/v1/clusters/:cluster_id/widgets",
		Description: "List the widgets of a cluster.",
		Group:       "Widgets",
		Permissions: Permissions{Check: &Check{Action: "view", Resource: "widget", Scope: ScopeCluster}},
		Parameters: apischema.Properties{
			"cluster_id": apischema.StdOption("cluster-id"),
			"limit":      {Type: apischema.Integer, Optional: true, Default: 50, Minimum: apischema.Ptr(1.0), Maximum: apischema.Ptr(500.0)},
		},
		Handler: noopHandler,
	}
}

// registerPanic registers e and returns the panic message, or "" if the
// declaration was accepted. It drives the exported Register rather than
// the internal register, because panicking IS the contract: an error
// value a caller could ignore is how a malformed declaration reaches a
// request in the first place.
func registerPanic(t *testing.T, e Endpoint) (msg string) {
	t.Helper()
	reg := NewRegistry()
	defer func() {
		if r := recover(); r != nil {
			msg = fmt.Sprint(r)
		}
	}()
	reg.Register(e)
	return ""
}

func TestRegisterAcceptsAWellFormedEndpoint(t *testing.T) {
	if msg := registerPanic(t, validEndpoint()); msg != "" {
		t.Fatalf("Register panicked on a valid endpoint: %s", msg)
	}
}

func TestRegisterRejectsMalformedDeclarations(t *testing.T) {
	cases := []struct {
		name string
		edit func(*Endpoint)
		want string
	}{
		{
			name: "unknown method",
			edit: func(e *Endpoint) { e.Method = "FETCH" },
			want: "not a known HTTP verb",
		},
		{
			name: "lower-case method",
			edit: func(e *Endpoint) { e.Method = "get" },
			want: "not a known HTTP verb",
		},
		{
			name: "path outside the API prefix",
			edit: func(e *Endpoint) { e.Path = "/internal/widgets" },
			want: "does not start with /api/v1/",
		},
		{
			name: "no description",
			edit: func(e *Endpoint) { e.Description = "  " },
			want: "has no Description",
		},
		{
			name: "no group",
			edit: func(e *Endpoint) { e.Group = "" },
			want: "has no Group",
		},
		{
			name: "no handler",
			edit: func(e *Endpoint) { e.Handler = nil },
			want: "has no Handler",
		},
		{
			// Params panics on an undeclared key, so this route would 500
			// on its first request rather than fail at boot.
			name: "path parameter missing from the schema",
			edit: func(e *Endpoint) { e.Path = "/api/v1/clusters/:cluster_id/widgets/:widget_id" },
			want: `path parameter "widget_id" with no matching entry in Parameters`,
		},
		{
			// The quieter direction: nothing ever supplies it, so a
			// required one rejects everybody and an optional one carries
			// its default forever.
			name: "path-sourced parameter missing from the path",
			edit: func(e *Endpoint) {
				e.Parameters["node"] = apischema.Property{Type: apischema.String, Source: apischema.SourcePath}
			},
			want: `declares parameter "node" as a path parameter, but the path has no :node`,
		},
		{
			name: "no permissions declared",
			edit: func(e *Endpoint) { e.Permissions = Permissions{} },
			want: "declares no Permissions field",
		},
		{
			name: "two permissions fields",
			edit: func(e *Endpoint) {
				e.Permissions.Deferred = "the handler picks the resource from the body"
			},
			want: "declares 2 Permissions fields (Check, Deferred)",
		},
		{
			name: "deferred with a blank reason",
			edit: func(e *Endpoint) { e.Permissions = Permissions{Deferred: "   "} },
			want: "Deferred has a blank reason",
		},
		{
			name: "public with a blank reason",
			edit: func(e *Endpoint) { e.Permissions = Permissions{Public: " "} },
			want: "Public has a blank reason",
		},
		{
			name: "self-service with a blank reason",
			edit: func(e *Endpoint) { e.Permissions = Permissions{SelfService: " "} },
			want: "SelfService has a blank reason",
		},
		{
			name: "advisory without a reason",
			edit: func(e *Endpoint) {
				e.Permissions = Permissions{Advisory: &AdvisoryCheck{
					Check: Check{Action: "view", Resource: "cluster", Scope: ScopeGlobal},
				}}
			},
			want: "Advisory has no Reason",
		},
		{
			name: "check without an action",
			edit: func(e *Endpoint) {
				e.Permissions = Permissions{Check: &Check{Resource: "widget", Scope: ScopeCluster}}
			},
			want: "Check has no Action",
		},
		{
			name: "check without a resource",
			edit: func(e *Endpoint) {
				e.Permissions = Permissions{Check: &Check{Action: "view", Scope: ScopeCluster}}
			},
			want: "Check has no Resource",
		},
		{
			// The zero ScopeKind must not quietly mean "global": a
			// declaration that forgot its scope would then enforce a
			// different permission than the one it looks like it
			// enforces, and nothing would say so.
			name: "check with no scope",
			edit: func(e *Endpoint) {
				e.Permissions = Permissions{Check: &Check{Action: "view", Resource: "widget"}}
			},
			want: `Check has scope ""`,
		},
		{
			// clusterIDFromParam answers 400 when the path names no
			// cluster, so this gate would reject every caller rather than
			// authorize any of them.
			name: "cluster-scoped check on a path with no cluster",
			edit: func(e *Endpoint) {
				e.Path = "/api/v1/widgets"
				delete(e.Parameters, "cluster_id")
			},
			want: "is cluster-scoped but the path does not name the cluster it acts on",
		},
		{
			// clusterIDFromParam falls back to :id, so this registers if
			// the guard only asks "is there an :id". At runtime it would
			// look up the GUEST's uuid as a cluster: a global grant
			// short-circuits and passes, every cluster-scoped operator is
			// refused, and the declaration reads as cluster enforcement
			// while enforcing nothing of the kind. It fails closed, which
			// is exactly why it would survive review.
			name: "cluster-scoped check on an :id that is not a cluster",
			edit: func(e *Endpoint) {
				e.Path = "/api/v1/vms/:id"
				delete(e.Parameters, "cluster_id")
				e.Parameters["id"] = apischema.Property{Type: apischema.String, Format: "uuid", Source: apischema.SourcePath}
			},
			want: "is cluster-scoped but the path does not name the cluster it acts on",
		},
		{
			// An unanchored substring test would accept this: the path
			// contains "/clusters/:id" but c.Params("id") returns the
			// GUEST uuid, because :id comes first.
			name: "an /clusters/:id that is not at the start of the path",
			edit: func(e *Endpoint) {
				e.Path = "/api/v1/vms/:id/clusters/:idx/attach"
				delete(e.Parameters, "cluster_id")
				e.Parameters["id"] = apischema.Property{Type: apischema.String, Format: "uuid", Source: apischema.SourcePath}
				e.Parameters["idx"] = apischema.Property{Type: apischema.String, Format: "uuid", Source: apischema.SourcePath}
			},
			want: "is cluster-scoped but the path does not name the cluster it acts on",
		},
		{
			// The cluster named here is the migration DESTINATION, so
			// gating on it would let a caller holding manage on the
			// destination move a guest out of a cluster they hold nothing
			// on. A cluster that is not the subject must be named
			// something else.
			name: "a :cluster_id that is the destination, not the subject",
			edit: func(e *Endpoint) {
				e.Path = "/api/v1/vms/:vm_id/migrate/:cluster_id"
				e.Parameters["vm_id"] = apischema.StdOption("vm-id")
			},
			want: "is cluster-scoped but the path does not name the cluster it acts on",
		},
		{
			// clusterIDFromParam reads :cluster_id BEFORE it falls back to
			// :id, so on the legacy prefix a later :cluster_id wins the
			// lookup. The gate would authorize the DESTINATION while the
			// handler acts on the cluster in :id — the escalation the case
			// above describes, reached through the legacy :id exemption
			// instead. The prefix alone once satisfied the guard.
			name: "a later :cluster_id after the legacy /clusters/:id prefix",
			edit: func(e *Endpoint) {
				e.Path = "/api/v1/clusters/:id/migrate-to/:cluster_id"
				e.Parameters["id"] = apischema.StdOption("cluster-id")
			},
			want: "is cluster-scoped but the path does not name the cluster it acts on",
		},
		{
			// The same, spelled in another case. Fiber matches parameter
			// names case-insensitively, so c.Params("cluster_id") reads
			// :Cluster_Id and the gate authorizes the destination exactly as
			// above — which is why the guard compares with EqualFold. The
			// lower-case cluster_id is deleted because, left in, checkPathParams
			// would refuse it first — it is declared as a path parameter the
			// path does not spell — for a different reason than this row is
			// about.
			name: "a later :Cluster_Id, in another case, after the legacy prefix",
			edit: func(e *Endpoint) {
				e.Path = "/api/v1/clusters/:id/migrate-to/:Cluster_Id"
				delete(e.Parameters, "cluster_id")
				e.Parameters["id"] = apischema.StdOption("cluster-id")
				e.Parameters["Cluster_Id"] = apischema.StdOption("cluster-id")
			},
			want: "is cluster-scoped but the path does not name the cluster it acts on",
		},
		{
			// An optional :cluster_id? can be sent empty — /clusters//vms/<id>
			// — and clusterIDFromParam then falls back to :id, so the gate
			// would authorize whatever that segment names: here, a guest.
			name: "an optional :cluster_id?",
			edit: func(e *Endpoint) {
				e.Path = "/api/v1/clusters/:cluster_id?/vms/:id"
				e.Parameters["id"] = apischema.Property{Type: apischema.String, Format: "uuid", Source: apischema.SourcePath}
			},
			want: `uses "?" in its path`,
		},
		{
			// The same bypass through a CONSTRAINED optional parameter — Fiber
			// writes the constraint before the "?", so ":cluster_id<guid>?"
			// also matches an empty segment. A substring check for
			// ":cluster_id?" missed it.
			name: "a constrained, optional :cluster_id<guid>?",
			edit: func(e *Endpoint) {
				e.Path = "/api/v1/clusters/:cluster_id<guid>?/vms/:id"
				e.Parameters["id"] = apischema.Property{Type: apischema.String, Format: "uuid", Source: apischema.SourcePath}
			},
			want: `uses "<" in its path`,
		},
		{
			// The other half of the same hole, and the one that escalates
			// rather than merely confuses: the path spells :id, so a guard
			// that only protects the spelled name leaves cluster_id free
			// to be declared in the body. The gate then reads cluster A
			// from the URL while the handler reads cluster B from the body.
			name: "the gate's other name declared in the body",
			edit: func(e *Endpoint) {
				e.Path = "/api/v1/clusters/:id/widgets"
				delete(e.Parameters, "cluster_id")
				e.Parameters["id"] = apischema.StdOption("cluster-id")
				e.Parameters["cluster_id"] = apischema.Property{
					Type: apischema.String, Format: "uuid", Optional: true, Source: apischema.SourceBody,
				}
			},
			want: `declares "cluster_id" as a body parameter, but the permission middleware`,
		},
		{
			// Fiber matches path parameters case-insensitively
			// (CaseSensitive is false), so c.Params("cluster_id") reads
			// :CLUSTER_ID — and a case-sensitive guard would not see it.
			name: "the gate's name in a different case",
			edit: func(e *Endpoint) {
				e.Parameters["CLUSTER_ID"] = apischema.Property{
					Type: apischema.String, Format: "uuid", Optional: true, Source: apischema.SourceQuery,
				}
			},
			want: `declares "CLUSTER_ID" as a query parameter, but the permission middleware`,
		},
		{
			// The alias would be read via c.Params(alias), which is always
			// empty, and checkMisplaced would then tell the caller to send
			// it "in the request path" — something a URL cannot express.
			name: "an alias on a path parameter",
			edit: func(e *Endpoint) {
				prop := e.Parameters["cluster_id"]
				prop.Alias = "cluster"
				e.Parameters["cluster_id"] = prop
			},
			want: `declares an alias "cluster" on the path parameter "cluster_id"`,
		},
		{
			// pathParamNames skips wildcards, so a wildcard segment is the
			// one part of a path that reaches a handler unvalidated — and
			// path traversal lives exactly there.
			name: "a greedy wildcard",
			edit: func(e *Endpoint) {
				e.Path = "/api/v1/clusters/:cluster_id/files/*"
			},
			want: `uses the wildcard "*"`,
		},
		{
			name: "a one-or-more wildcard",
			edit: func(e *Endpoint) {
				e.Path = "/api/v1/clusters/:cluster_id/files/+"
			},
			want: `uses the wildcard "+"`,
		},
		{
			// ResolveSource gives an explicit Source priority over the
			// path match, so extraction would read cluster_id out of the
			// query while clusterIDFromParam — and therefore the gate —
			// still read it from the path. The route would authorize
			// against one cluster and act on another.
			name: "a path parameter re-sourced to the query",
			edit: func(e *Endpoint) {
				prop := e.Parameters["cluster_id"]
				prop.Source = apischema.SourceQuery
				e.Parameters["cluster_id"] = prop
			},
			want: `declares parameter "cluster_id" with source "query", but :cluster_id is a path parameter`,
		},
		{
			name: "a single alternative is not an alternative",
			edit: func(e *Endpoint) {
				e.Permissions = Permissions{Alternatives: []Check{
					{Action: "view", Resource: "vm", Scope: ScopeCluster},
				}}
			},
			want: "declares a single Alternatives entry",
		},
		{
			name: "an alternative with no scope",
			edit: func(e *Endpoint) {
				e.Permissions = Permissions{Alternatives: []Check{
					{Action: "view", Resource: "vm", Scope: ScopeCluster},
					{Action: "view", Resource: "container"},
				}}
			},
			want: `Alternatives[1] has scope ""`,
		},
		{
			name: "a single requirement is not all of anything",
			edit: func(e *Endpoint) {
				e.Permissions = Permissions{AllOf: []Check{{Action: "view", Resource: "audit", Scope: ScopeCluster}}}
			},
			want: "declares a single AllOf entry",
		},
		{
			name: "a portal permission outside the vocabulary",
			edit: func(e *Endpoint) {
				e.Path, e.Parameters = "/api/v1/portal/machines/:machine_id", apischema.Properties{"machine_id": portalMachineIDParam}
				e.Permissions = Permissions{Portal: "machine.delete"}
			},
			want: `Portal names "machine.delete", which is not a portal permission`,
		},
		{
			name: "a portal gate off the portal machine path",
			edit: func(e *Endpoint) {
				e.Permissions = Permissions{Portal: "machine.read"}
			},
			want: "Portal needs the path to start with",
		},
		{
			name: "a portal gate on a path with another first parameter",
			edit: func(e *Endpoint) {
				e.Path = "/api/v1/portal/machines/:machine_id/x/:id"
				e.Parameters = apischema.Properties{"machine_id": portalMachineIDParam, "id": portalMachineIDParam}
				e.Permissions = Permissions{Portal: "machine.read"}
			},
			want: "Portal declares :id, which the cluster gate reads",
		},
		{
			// The gate reads :machine_id from the path; a body or query value of that
			// name would let the handler act on another machine than the one authorized.
			name: "machine_id re-sourced to the query",
			edit: func(e *Endpoint) {
				e.Path = "/api/v1/portal/machines"
				e.Method = fiber.MethodPost
				e.Parameters = apischema.Properties{"machine_id": {Type: apischema.String, Format: "uuid", Source: apischema.SourceQuery}}
				e.Permissions = Permissions{SelfService: "synthetic"}
			},
			want: "the portal gate resolves the machine from the path parameter :machine_id",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := validEndpoint()
			tc.edit(&e)
			msg := registerPanic(t, e)
			if msg == "" {
				t.Fatalf("Register accepted the declaration; want a panic containing %q", tc.want)
			}
			if !strings.Contains(msg, tc.want) {
				t.Errorf("panic = %q, want it to contain %q", msg, tc.want)
			}
		})
	}
}

// TestRegisterAcceptsAClusterIDUnderTheLegacyIDSpelling keeps the
// previous case from over-correcting: /api/v1/clusters/:id is the shape
// the legacy cluster routes use, and there :id really is a cluster.
func TestRegisterAcceptsAClusterIDUnderTheLegacyIDSpelling(t *testing.T) {
	e := validEndpoint()
	e.Path = "/api/v1/clusters/:id"
	delete(e.Parameters, "cluster_id")
	e.Parameters["id"] = apischema.StdOption("cluster-id")

	if msg := registerPanic(t, e); msg != "" {
		t.Fatalf("Register rejected a cluster route spelled with :id: %s", msg)
	}
}

// TestRegisterAcceptsAnAdvisoryOnAPathWithNoCluster keeps the
// cluster-scope guard off the one shape it must not touch. Advisory
// installs no middleware, so nothing calls clusterIDFromParam and the
// Scope is documentation. GET /api/v1/clusters — the accessibleClusters
// listing AdvisoryCheck's own doc names — has neither a :cluster_id nor
// a /clusters/:id, so requiring one would make the shape undeclarable on
// the endpoints it exists for, and push authors to write ScopeGlobal,
// which Describe() would then report as an instance-wide requirement
// that is not real.
func TestRegisterAcceptsAnAdvisoryOnAPathWithNoCluster(t *testing.T) {
	e := validEndpoint()
	e.Path = "/api/v1/clusters"
	delete(e.Parameters, "cluster_id")
	e.Permissions = Permissions{Advisory: &AdvisoryCheck{
		Check:  Check{Action: "view", Resource: "cluster", Scope: ScopeCluster},
		Reason: "accessibleClusters filters the listing to the caller's granted clusters",
	}}

	if msg := registerPanic(t, e); msg != "" {
		t.Fatalf("Register rejected an advisory listing endpoint: %s", msg)
	}
}

// TestRegisterStillChecksAdvisoryVocabulary is the other side of that
// exemption: skipping the PATH requirement must not skip the rest.
func TestRegisterStillChecksAdvisoryVocabulary(t *testing.T) {
	for _, tc := range []struct {
		name  string
		check Check
		want  string
	}{
		{"no action", Check{Resource: "cluster", Scope: ScopeGlobal}, "Advisory has no Action"},
		{"no resource", Check{Action: "view", Scope: ScopeGlobal}, "Advisory has no Resource"},
		{"no scope", Check{Action: "view", Resource: "cluster"}, `Advisory has scope ""`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := validEndpoint()
			e.Path = "/api/v1/clusters"
			delete(e.Parameters, "cluster_id")
			e.Permissions = Permissions{Advisory: &AdvisoryCheck{Check: tc.check, Reason: "filtered in the handler"}}

			msg := registerPanic(t, e)
			if msg == "" {
				t.Fatalf("Register accepted the declaration; want a panic containing %q", tc.want)
			}
			if !strings.Contains(msg, tc.want) {
				t.Errorf("panic = %q, want it to contain %q", msg, tc.want)
			}
		})
	}
}

func TestRegisterRejectsADuplicateRoute(t *testing.T) {
	reg := NewRegistry()
	reg.Register(validEndpoint())

	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("Register accepted the same method+path twice")
		}
		if msg := fmt.Sprint(r); !strings.Contains(msg, "is already registered") {
			t.Errorf("panic = %q, want it to name the duplicate", msg)
		}
	}()
	reg.Register(validEndpoint())
}

// TestRegisterCompilesEverySchema is the reason Register exists in this
// shape. It mirrors apischema's TestCompileIsSufficientForStartup case for
// case: each of these is a declaration defect that Validate does NOT catch
// on its own, so without a Compile at registration each one reaches a
// request — as a 400 that blames the caller for our bug, or as a 500 on
// whichever request first happens to supply the parameter.
//
// If this test ever goes quiet, check that Register still calls
// Parameters.Compile before it accepts the endpoint.
func TestRegisterCompilesEverySchema(t *testing.T) {
	cases := []struct {
		name  string
		props apischema.Properties
		want  string
	}{
		{
			name:  "an enum entry its own pattern rejects",
			props: apischema.Properties{"v": {Type: apischema.String, Pattern: `^[a-z]+$`, Enum: []string{"ABC"}}},
			want:  `enum value "ABC" of parameter "v" is invalid`,
		},
		{
			name:  "an enum entry its own length bound rejects",
			props: apischema.Properties{"v": {Type: apischema.String, MaxLength: apischema.Ptr(2), Enum: []string{"abc"}}},
			want:  `enum value "abc" of parameter "v" is invalid`,
		},
		{
			name:  "an unregistered format on a parameter nobody sends",
			props: apischema.Properties{"v": {Type: apischema.String, Optional: true, Format: "no-such-format"}},
			want:  `unregistered format "no-such-format"`,
		},
		{
			name: "a nested array inside items",
			props: apischema.Properties{"v": {Type: apischema.Array, Items: &apischema.Property{
				Type: apischema.Array, Items: &apischema.Property{Type: apischema.String},
			}}},
			want: "only scalar element types are supported",
		},
		{
			name:  "an object element type",
			props: apischema.Properties{"v": {Type: apischema.Array, Items: &apischema.Property{Type: apischema.Object}}},
			want:  "only scalar element types are supported",
		},
		{
			name:  "numeric bounds on a string",
			props: apischema.Properties{"v": {Type: apischema.String, Minimum: apischema.Ptr(1.0), Maximum: apischema.Ptr(10.0)}},
			want:  "declares numeric bounds but is string",
		},
		{
			name:  "a type that is not one of the six",
			props: apischema.Properties{"v": {Type: apischema.Type("str")}},
			want:  `unknown type "str"`,
		},
		// Beyond the seven: a contradictory enum, which Validate reports
		// as a 400 against the caller because checkEnumReachable only
		// guards the enum-miss branch.
		{
			name:  "an enum entry its own format would rewrite",
			props: apischema.Properties{"v": {Type: apischema.String, Format: "disk-size", Enum: []string{"1T"}}},
			want:  "could never match",
		},
		{
			name:  "a default that fails its own bounds",
			props: apischema.Properties{"v": {Type: apischema.Integer, Optional: true, Maximum: apischema.Ptr(10.0), Default: 99}},
			want:  `default for parameter "v" is invalid`,
		},
		{
			name:  "a non-finite bound, which would enforce nothing",
			props: apischema.Properties{"v": {Type: apischema.Number, Optional: true, Minimum: apischema.Ptr(math.NaN())}},
			want:  "non-finite minimum",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := validEndpoint()
			e.Path = "/api/v1/widgets"
			e.Permissions = Permissions{Check: &Check{Action: "view", Resource: "widget", Scope: ScopeGlobal}}
			e.Parameters = tc.props

			msg := registerPanic(t, e)
			if msg == "" {
				t.Fatalf("Register accepted a schema Compile rejects; want a panic containing %q", tc.want)
			}
			if !strings.Contains(msg, tc.want) {
				t.Errorf("panic = %q, want it to contain %q", msg, tc.want)
			}
		})
	}
}

func TestPathParamNames(t *testing.T) {
	cases := []struct {
		path string
		want []string
	}{
		{"/api/v1/widgets", nil},
		{"/api/v1/clusters/:cluster_id/widgets", []string{"cluster_id"}},
		{"/api/v1/clusters/:cluster_id/nodes/:node_name/disks/:id", []string{"cluster_id", "node_name", "id"}},
		// Fiber allows several params in one segment and suffixes on a
		// param, so the name is the identifier run after the colon.
		{"/api/v1/f/:a-:b", []string{"a", "b"}},
		{"/api/v1/f/:id<int>", []string{"id"}},
		{"/api/v1/f/:name?", []string{"name"}},
		// A wildcard is not a named parameter; Fiber calls it "*1" and no
		// schema declares it.
		{"/api/v1/files/*", nil},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			got := pathParamNames(tc.path)
			if len(got) != len(tc.want) {
				t.Fatalf("pathParamNames(%q) = %v, want %v", tc.path, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("pathParamNames(%q) = %v, want %v", tc.path, got, tc.want)
				}
			}
		})
	}
}

func TestPermissionsDescribe(t *testing.T) {
	cases := []struct {
		name  string
		perms Permissions
		want  string
	}{
		{"check", Permissions{Check: &Check{Action: "view", Resource: "vm", Scope: ScopeCluster}}, "view:vm"},
		{"alternatives", Permissions{Alternatives: []Check{
			{Action: "view", Resource: "vm", Scope: ScopeCluster},
			{Action: "view", Resource: "container", Scope: ScopeCluster},
		}}, "view:vm | view:container"},
		{"all of", Permissions{AllOf: []Check{
			{Action: "view", Resource: "audit", Scope: ScopeCluster},
			{Action: "view", Resource: "node", Scope: ScopeCluster},
		}}, "view:audit + view:node"},
		{"advisory", Permissions{Advisory: &AdvisoryCheck{
			Check:  Check{Action: "view", Resource: "cluster", Scope: ScopeGlobal},
			Reason: "accessibleClusters filters the listing",
		}}, "view:cluster (filtered)"},
		{"deferred", Permissions{Deferred: "resource depends on the upload's content type"}, "deferred"},
		{"public", Permissions{Public: "issues the session"}, "public"},
		{"self-service", Permissions{SelfService: "the caller's own profile"}, "self-service"},
		{"portal", Permissions{Portal: "snapshot.create"}, "portal snapshot.create"},
		{"undeclared", Permissions{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.perms.Describe(); got != tc.want {
				t.Errorf("Describe() = %q, want %q", got, tc.want)
			}
		})
	}
}

// An alias is a second spelling the CALLER chooses, so the gate-name
// refusal has to cover it too — otherwise a parameter honestly named
// target_cluster_id that also answers to "cluster_id" walks past a check
// that only matches declared names.
//
// The rule is deliberately narrow, and both halves of that narrowness are
// load-bearing: "id" stays legal (registry_replication.go ships it), and
// a route with no cluster gate has nothing to diverge from (no cluster_id
// alias declared today sits behind a cluster gate).
func TestRegisterRefusesAClusterIDAliasOnlyWhereAGateRuns(t *testing.T) {
	h := func(c fiber.Ctx, p *apischema.Params) error { return nil }
	clusterCheck := Permissions{Check: &Check{Action: "manage", Resource: "vm", Scope: ScopeCluster}}
	globalGate := Permissions{Check: &Check{Action: "manage", Resource: "veeam", Scope: ScopeGlobal}}
	deferred := Permissions{Deferred: "the handler resolves the cluster from the row it loads"}

	// The path parameter differs per case on purpose: apischema already
	// refuses an alias that collides with a DECLARED name, so aliasing to
	// "id" requires a path that does not declare one. That is exactly
	// replication's shape — :cluster_id in the path, "id" as a body alias
	// — and it is why the gate there never reaches its fallback.
	aliased := func(pathParam, alias string) apischema.Properties {
		p := apischema.Property{Type: apischema.String, Format: "uuid", Optional: true, Alias: alias}
		return apischema.Properties{
			pathParam:           apischema.StdOption("cluster-id"),
			"target_cluster_id": p,
		}
	}

	tests := []struct {
		name       string
		perms      Permissions
		pathParam  string
		params     apischema.Properties
		wantRefuse bool
	}{
		{"cluster_id alias behind a cluster gate is the escalation", clusterCheck, "id", aliased("id", "cluster_id"), true},
		{"cluster_id alias with no gate has nothing to diverge from", deferred, "id", aliased("id", "cluster_id"), false},
		// MapPlatform's shape: a global Check resolves no cluster from the
		// path, so an alias spelled cluster_id has no gate to diverge from.
		{"cluster_id alias behind a GLOBAL gate resolves no cluster", globalGate, "id", aliased("id", "cluster_id"), false},
		{"an id alias stays legal — replication ships one", clusterCheck, "cluster_id", aliased("cluster_id", "id"), false},
		{"an unrelated alias is untouched", clusterCheck, "id", aliased("id", "target"), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ep := Endpoint{
				Method: "POST", Path: "/api/v1/clusters/:" + tt.pathParam + "/thing",
				Description: "Test.", Group: "Test",
				Permissions: tt.perms, Parameters: tt.params, Handler: h,
			}
			var refused bool
			func() {
				defer func() { refused = recover() != nil }()
				NewRegistry().Register(ep)
			}()
			if refused != tt.wantRefuse {
				t.Errorf("refused = %v, want %v", refused, tt.wantRefuse)
			}
		})
	}
}
