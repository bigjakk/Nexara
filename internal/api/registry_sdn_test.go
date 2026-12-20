package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// sdnRouteCount is how many endpoints registerSDNEndpoints declares. See
// vmRouteCount in registry_vms_test.go for why the registry total is a sum
// of per-domain constants rather than one number.
const sdnRouteCount = 50

// sdnLegacyPermissions is what each handler checked with a hand-placed call
// BEFORE Phase 6e (the four single reads came later, view:network as the lists), transcribed from
// `git show HEAD:internal/api/handlers/networks.go` at commit eb888b6: one
// requireClusterPerm per handler, nothing else.
//
// This is the one slice of the four where the verb split is regular — read
// is view, create and change are manage, every delete is delete. The table
// is still written out rather than derived from the method, because the
// point of a tally is to be readable against `git show` rather than to be
// clever.
var sdnLegacyPermissions = map[string]string{
	"GET /api/v1/clusters/:cluster_id/sdn/zones":                                "view:network",
	"GET /api/v1/clusters/:cluster_id/sdn/zones/:zone":                          "view:network",
	"GET /api/v1/clusters/:cluster_id/sdn/vnets/:vnet":                          "view:network",
	"GET /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/subnets/:subnet":          "view:network",
	"GET /api/v1/clusters/:cluster_id/sdn/controllers/:controller":              "view:network",
	"POST /api/v1/clusters/:cluster_id/sdn/zones":                               "manage:network",
	"PUT /api/v1/clusters/:cluster_id/sdn/zones/:zone":                          "manage:network",
	"DELETE /api/v1/clusters/:cluster_id/sdn/zones/:zone":                       "delete:network",
	"GET /api/v1/clusters/:cluster_id/sdn/vnets":                                "view:network",
	"POST /api/v1/clusters/:cluster_id/sdn/vnets":                               "manage:network",
	"PUT /api/v1/clusters/:cluster_id/sdn/vnets/:vnet":                          "manage:network",
	"DELETE /api/v1/clusters/:cluster_id/sdn/vnets/:vnet":                       "delete:network",
	"GET /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/subnets":                  "view:network",
	"POST /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/subnets":                 "manage:network",
	"PUT /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/subnets/:subnet":          "manage:network",
	"DELETE /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/subnets/:subnet":       "delete:network",
	"PUT /api/v1/clusters/:cluster_id/sdn/apply":                                "manage:network",
	"GET /api/v1/clusters/:cluster_id/sdn/apply-impact":                         "view:network",
	"GET /api/v1/clusters/:cluster_id/sdn/dry-run":                              "view:network",
	"GET /api/v1/clusters/:cluster_id/sdn/pending":                              "view:network",
	"GET /api/v1/clusters/:cluster_id/sdn/status":                               "view:network",
	"GET /api/v1/clusters/:cluster_id/sdn/zones/:zone/nodes/:node_name/content": "view:network",
	"GET /api/v1/clusters/:cluster_id/sdn/zones/:zone/nodes/:node_name/bridges": "view:network",
	"GET /api/v1/clusters/:cluster_id/sdn/zones/:zone/nodes/:node_name/ip-vrf":  "view:network",
	"GET /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/nodes/:node_name/mac-vrf": "view:network",
	"POST /api/v1/clusters/:cluster_id/sdn/lock":                                "manage:network",
	"DELETE /api/v1/clusters/:cluster_id/sdn/lock":                              "manage:network",
	"GET /api/v1/clusters/:cluster_id/sdn/controllers":                          "view:network",
	"POST /api/v1/clusters/:cluster_id/sdn/controllers":                         "manage:network",
	"PUT /api/v1/clusters/:cluster_id/sdn/controllers/:controller":              "manage:network",
	"DELETE /api/v1/clusters/:cluster_id/sdn/controllers/:controller":           "delete:network",
	"GET /api/v1/clusters/:cluster_id/sdn/ipams":                                "view:network",
	"POST /api/v1/clusters/:cluster_id/sdn/ipams":                               "manage:network",
	"PUT /api/v1/clusters/:cluster_id/sdn/ipams/:ipam":                          "manage:network",
	"DELETE /api/v1/clusters/:cluster_id/sdn/ipams/:ipam":                       "delete:network",
	"GET /api/v1/clusters/:cluster_id/sdn/ipams/:ipam/status":                   "view:network",
	"POST /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/ips":                     "manage:network",
	"PUT /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/ips":                      "manage:network",
	"DELETE /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/ips":                   "delete:network",
	"GET /api/v1/clusters/:cluster_id/sdn/dns":                                  "view:network",
	"POST /api/v1/clusters/:cluster_id/sdn/dns":                                 "manage:network",
	"PUT /api/v1/clusters/:cluster_id/sdn/dns/:dns":                             "manage:network",
	"DELETE /api/v1/clusters/:cluster_id/sdn/dns/:dns":                          "delete:network",

	// A VNet's firewall (added 2026-12, no legacy handler).
	"GET /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/firewall/rules":         "view:network",
	"POST /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/firewall/rules":        "manage:network",
	"PUT /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/firewall/rules/:pos":    "manage:network",
	"DELETE /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/firewall/rules/:pos": "delete:network",
	"GET /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/firewall/options":       "view:network",
	"PUT /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/firewall/options":       "manage:network",
}

func TestSDNRoutesDeclareTheSamePermissionTheyEnforced(t *testing.T) {
	// sdnRouteCount less the revert, which holds two permissions and is pinned below.
	assertNetworkTally(t, sdnLegacyPermissions, sdnRouteCount-1, ScopeCluster, map[string]int{
		"view:network":   21,
		"manage:network": 20,
		"delete:network": 8,
	})
}

// A revert without confirm is a 400 from the schema, not a misleading "moved" 409.
func TestSDNRevertRequiresConfirm(t *testing.T) {
	for _, e := range sharedRouteStub(t).registry.Endpoints() {
		if e.Method == fiber.MethodPost && e.Path == sdnScope+"/rollback" {
			if e.Parameters["confirm"].Optional {
				t.Error("confirm is optional on the revert")
			}
			return
		}
	}
	t.Fatal("the revert is not declared")
}

// sdnRoutesOutsideTheClusterCheckShape is the revert, gated on two Checks.
var sdnRoutesOutsideTheClusterCheckShape = map[string]string{
	"POST /api/v1/clusters/:cluster_id/sdn/rollback": "AllOf: manage:network and delete:network, as it deletes staged objects",
}

// The revert deletes other people's staged objects, so manage:network alone
// does not open it: it takes delete:network too.
func TestSDNRevertNeedsManageAndDelete(t *testing.T) {
	var revert Endpoint
	for _, e := range sharedRouteStub(t).registry.Endpoints() {
		if e.Method == fiber.MethodPost && e.Path == sdnScope+"/rollback" {
			revert = e
		}
	}
	for granted, want := range map[string]int{"manage:network": fiber.StatusForbidden,
		"delete:network": fiber.StatusForbidden, "manage:network delete:network": fiber.StatusNoContent} {
		grants := map[string]bool{}
		for _, g := range strings.Fields(granted) {
			grants[g] = true
		}
		cap := &capture{}
		app := newRegistryApp(t, stubAuth(grants), gatedEndpoint(cap, revert.Permissions))
		status, _ := send(t, app, authedRequest(http.MethodPost, "/api/v1/clusters/"+testClusterID+"/widgets"))
		if status != want || cap.called != (want == fiber.StatusNoContent) {
			t.Errorf("holding %s: status %d, handler ran %v; want %d", granted, status, cap.called, want)
		}
	}
}

// TestEveryDeclaredSDNRouteIsInTheTally is the other direction, and a
// SEPARATE test for the reason its node counterpart spells out.
func TestEveryDeclaredSDNRouteIsInTheTally(t *testing.T) {
	s := sharedRouteStub(t)
	seen := 0
	for _, e := range s.registry.Endpoints() {
		if !strings.HasPrefix(e.Path, sdnScope+"/") {
			continue
		}
		seen++
		if _, listed := sdnLegacyPermissions[e.Method+" "+e.Path]; listed || e.Path == sdnScope+"/rollback" {
			continue
		}
		t.Errorf("%s %s is declared under the SDN scope but is not in sdnLegacyPermissions — "+
			"add it to the tally, or the tally stops being a review surface", e.Method, e.Path)
	}
	if seen == 0 {
		t.Fatal("no declared route matched the SDN scope; this guard would pass vacuously")
	}
}

// TestSDNBodiesDeclareEveryProxmoxParamField is this slice's half of the
// regression guard registry_networks_test.go explains at length: every JSON
// tag on the params struct a handler used to bind is a key that has always
// been accepted, and apischema rejects a key the schema does not declare.
//
// Twelve structs, six create/update pairs, reflected over rather than
// listed — so a field added to any of them in a later release fails here
// until it is declared, instead of quietly becoming unsendable.
func TestSDNBodiesDeclareEveryProxmoxParamField(t *testing.T) {
	for _, tt := range []struct {
		name   string
		method string
		path   string
		params any
	}{
		{"zone create", fiber.MethodPost, sdnScope + "/zones", proxmox.CreateSDNZoneParams{}},
		{"zone update", fiber.MethodPut, sdnScope + "/zones/:zone", proxmox.UpdateSDNZoneParams{}},
		{"vnet create", fiber.MethodPost, sdnScope + "/vnets", proxmox.CreateSDNVNetParams{}},
		{"vnet update", fiber.MethodPut, sdnScope + "/vnets/:vnet", proxmox.UpdateSDNVNetParams{}},
		{"subnet create", fiber.MethodPost, sdnScope + "/vnets/:vnet/subnets", proxmox.CreateSDNSubnetParams{}},
		{"subnet update", fiber.MethodPut, sdnScope + "/vnets/:vnet/subnets/:subnet", proxmox.UpdateSDNSubnetParams{}},
		{"controller create", fiber.MethodPost, sdnScope + "/controllers", proxmox.CreateSDNControllerParams{}},
		{"controller update", fiber.MethodPut, sdnScope + "/controllers/:controller", proxmox.UpdateSDNControllerParams{}},
		{"ipam create", fiber.MethodPost, sdnScope + "/ipams", proxmox.CreateSDNIPAMParams{}},
		{"ipam update", fiber.MethodPut, sdnScope + "/ipams/:ipam", proxmox.UpdateSDNIPAMParams{}},
		{"dns create", fiber.MethodPost, sdnScope + "/dns", proxmox.CreateSDNDNSParams{}},
		{"dns update", fiber.MethodPut, sdnScope + "/dns/:dns", proxmox.UpdateSDNDNSParams{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := declaredEndpoint(t, tt.method, tt.path)
			tags := jsonFieldNames(reflect.TypeOf(tt.params))
			if len(tags) == 0 {
				t.Fatal("no JSON tags found; this guard would pass vacuously")
			}
			for _, tag := range tags {
				if _, ok := e.Parameters[tag]; !ok {
					t.Errorf("%s %s does not declare %q, which c.Bind().Body accepted before the "+
						"migration", tt.method, tt.path, tag)
				}
			}
		})
	}
}

// TestSDNUpdateBodiesDropTheIdentifiersTheyNeverRead is the other side of
// the same coin, and it is the reason the update declarations are NOT just
// the create ones.
//
// proxmox.UpdateSDNZoneParams has no Type and UpdateSDNSubnetParams has
// neither Subnet nor Type, so a body carrying one was bound into nothing and
// silently discarded. Declaring them would document a parameter with no
// effect; leaving them out turns the same request into a 400 that says so.
func TestSDNUpdateBodiesDropTheIdentifiersTheyNeverRead(t *testing.T) {
	for _, tt := range []struct {
		name    string
		path    string
		absent  []string
		present []string
	}{
		{
			name:    "zone",
			path:    sdnScope + "/zones/:zone",
			absent:  []string{"type"},
			present: []string{"zone", "bridge", "mtu"},
		},
		{
			name:   "subnet",
			path:   sdnScope + "/vnets/:vnet/subnets/:subnet",
			absent: []string{"type"},
			// `subnet` IS declared, but as the path id rather than as the
			// CIDR the create body takes — the two are different values.
			present: []string{"subnet", "vnet", "gateway", "snat"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := declaredEndpoint(t, fiber.MethodPut, tt.path)
			for _, name := range tt.absent {
				if _, declared := e.Parameters[name]; declared {
					t.Errorf("the update declares %q, which the Proxmox update params have no field for", name)
				}
			}
			for _, name := range tt.present {
				requireDeclaredProperty(t, e, name)
			}
		})
	}

	// The VNet update is the mirror image: zone IS a field of
	// UpdateSDNVNetParams, sent only when non-empty, so it is declared and
	// OPTIONAL — required on create, optional here.
	create := declaredEndpoint(t, fiber.MethodPost, sdnScope+"/vnets")
	update := declaredEndpoint(t, fiber.MethodPut, sdnScope+"/vnets/:vnet")
	if requireDeclaredProperty(t, create, "zone").Optional {
		t.Error("the VNet create makes zone optional; CreateSDNVNet refused an empty one")
	}
	if !requireDeclaredProperty(t, update, "zone").Optional {
		t.Error("the VNet update makes zone required; omitting it means \"keep the current zone\"")
	}
}

// TestSDNNumericSettingsKeepTheirZeroSentinel pins the shape every numeric
// SDN setting shares: the form builders in internal/proxmox/client.go test
// `if p.X != 0` before writing the field, so 0 means "do not send this" and
// a Minimum of 1 would 400 a caller spelling "unset" the way the endpoint
// has always accepted.
//
// The Minimum of 0 is not cosmetic either: a NEGATIVE value used to be
// rendered with strconv.Itoa and sent to Proxmox verbatim.
func TestSDNNumericSettingsKeepTheirZeroSentinel(t *testing.T) {
	for _, tt := range []struct {
		method string
		path   string
		params []string
	}{
		{fiber.MethodPost, sdnScope + "/zones", []string{"tag", "mtu", "vrf-vxlan", "advertise-subnets", "disable-arp-nd-suppression"}},
		{fiber.MethodPost, sdnScope + "/vnets", []string{"tag", "vlanaware", "isolate"}},
		{fiber.MethodPost, sdnScope + "/vnets/:vnet/subnets", []string{"snat"}},
		{fiber.MethodPost, sdnScope + "/controllers", []string{"asn", "ebgp-multihop"}},
		{fiber.MethodPost, sdnScope + "/ipams", []string{"section"}},
	} {
		e := declaredEndpoint(t, tt.method, tt.path)
		for _, name := range tt.params {
			t.Run(tt.path+" "+name, func(t *testing.T) {
				prop := requireDeclaredProperty(t, e, name)
				if !prop.Optional {
					t.Errorf("%s is required; no handler ever demanded it", name)
				}
				if prop.Default != 0 {
					t.Errorf("%s defaults to %v, want 0 — the \"not set\" sentinel", name, prop.Default)
				}
				if prop.Minimum == nil || *prop.Minimum != 0 {
					t.Errorf("%s has minimum %v, want 0", name, prop.Minimum)
				}
				if prop.Maximum == nil {
					t.Errorf("%s has no ceiling, so a value Proxmox cannot use still reaches it", name)
				}
				if _, err := e.Parameters.Validate(sdnParamsWith(t, e, map[string]any{name: -1})); err == nil {
					t.Errorf("%s accepted -1, which used to be relayed to Proxmox verbatim", name)
				}
			})
		}
	}
}

// TestSDNTagCeilingIsTheVXLANOne pins the one bound that had to be chosen
// rather than copied.
//
// A VNet's tag is a 12-bit VLAN id in a VLAN zone and a 24-bit VXLAN VNI in
// a VXLAN one. Which, depends on the zone — a cross-field rule the schema
// cannot express — so the ceiling has to be the LOOSER of the two or a
// legitimate VXLAN VNI would be refused.
func TestSDNTagCeilingIsTheVXLANOne(t *testing.T) {
	e := declaredEndpoint(t, fiber.MethodPost, sdnScope+"/vnets")
	if _, err := e.Parameters.Validate(sdnParamsWith(t, e, map[string]any{"tag": 4095})); err != nil {
		t.Errorf("tag refused 4095, which is a legal VXLAN VNI: %v", err)
	}
	if _, err := e.Parameters.Validate(sdnParamsWith(t, e, map[string]any{"tag": maxVXLANVNI})); err != nil {
		t.Errorf("tag refused the VXLAN ceiling: %v", err)
	}
	if _, err := e.Parameters.Validate(sdnParamsWith(t, e, map[string]any{"tag": maxVXLANVNI + 1})); err == nil {
		t.Error("tag accepted a value above the VXLAN ceiling")
	}
}

// TestSDNSubnetBodyIsACIDRAndThePathIsNot pins the one place in this domain
// where the same parameter NAME means two different things.
//
// The create body's `subnet` is a network in CIDR form; the update and
// delete routes' `:subnet` is the dashed id Proxmox DERIVES from it
// ("myzone-192.0.2.0-24"). Giving both the cidr format would make the update
// route undrivable, and giving neither would lose the one real format this
// domain has.
func TestSDNSubnetBodyIsACIDRAndThePathIsNot(t *testing.T) {
	create := declaredEndpoint(t, fiber.MethodPost, sdnScope+"/vnets/:vnet/subnets")
	if got := requireDeclaredProperty(t, create, "subnet").Format; got != "cidr" {
		t.Errorf("the create body's subnet declares format %q, want cidr", got)
	}
	for _, bad := range []string{"", "192.0.2.0", "not-a-network", "192.0.2.0/33"} {
		if _, err := create.Parameters.Validate(sdnParamsWith(t, create, map[string]any{"subnet": bad})); err == nil {
			t.Errorf("the create body accepted subnet=%q", bad)
		}
	}
	if _, err := create.Parameters.Validate(sdnParamsWith(t, create, map[string]any{"subnet": "192.0.2.0/24"})); err != nil {
		t.Errorf("the create body refused a CIDR: %v", err)
	}

	update := declaredEndpoint(t, fiber.MethodPut, sdnScope+"/vnets/:vnet/subnets/:subnet")
	if got := requireDeclaredProperty(t, update, "subnet").Format; got != "" {
		t.Errorf("the update path's subnet declares format %q; the derived id is not a CIDR", got)
	}
	// Both address families. The IPv6 case is the reason :subnet does not
	// share pveObjectNameParam: its derived id carries the address's COLONS,
	// and refusing them would make an existing IPv6 subnet un-editable and
	// un-deletable through this API — the exact failure the shared anchor's
	// own comment says it exists to avoid.
	for _, id := range []string{"storezone-192.0.2.0-24", "storezone-2001:db8::-64"} {
		if _, err := update.Parameters.Validate(sdnParamsWith(t, update, map[string]any{"subnet": id})); err != nil {
			t.Errorf("the update path refused the derived subnet id %q: %v", id, err)
		}
	}
}

// TestSDNSubnetTypeDefaultMovedIntoTheDeclaration pins the one handler
// default that became a schema default: CreateSDNSubnet filled in "subnet"
// when the body left type empty, so the declaration states it instead and
// the docs answer what omitting it does.
func TestSDNSubnetTypeDefaultMovedIntoTheDeclaration(t *testing.T) {
	e := declaredEndpoint(t, fiber.MethodPost, sdnScope+"/vnets/:vnet/subnets")
	prop := requireDeclaredProperty(t, e, "type")
	if !prop.Optional {
		t.Error("type is required; the handler filled it in when it was empty")
	}
	if prop.Default != "subnet" {
		t.Errorf("type defaults to %v, want \"subnet\" — the value the handler substituted", prop.Default)
	}
	params, err := e.Parameters.Validate(sdnParamsWith(t, e, nil))
	if err != nil {
		t.Fatalf("the known-good parameter set was rejected: %v", err)
	}
	if got := params.String("type"); got != "subnet" {
		t.Errorf("an omitted type reads back as %q, want \"subnet\"", got)
	}
	// An EMPTY type meant "subnet" too, but a Default never applies to a key
	// the caller sent — so the schema must let "" through, and
	// CreateSDNSubnet substitutes it (TestSDNSubnetCreateSendsSubnetForAnEmptyType
	// in the handlers package pins that half).
	if _, err := e.Parameters.Validate(sdnParamsWith(t, e, map[string]any{"type": ""})); err != nil {
		t.Errorf("an empty type was refused (%v); the handler has always read it as \"subnet\"", err)
	}
}

// TestSDNVNetUpdateZoneKeepsTheEmptySentinel pins that the VNet update's schema admits the empty zone
// it always took: sdnVNetUpdateToForm drops an empty zone, so "" has always kept the VNet where it is. The
// bare object-name rule refuses "" (a 400); the declaration carries the -or-empty variant and still refuses
// a traversal. That "" really leaves the zone alone is the client's, TestUpdateSDNVNetOmitsAnEmptyZone in
// internal/proxmox. It also holds this call site of pveObjectNameOrEmptyParam: the pattern must be the
// catalogued rule and the MaxLength must survive, because a Pattern reassigned to a literal after the
// helper returns is invisible to the source-reading guards (registry_rule_reference_ratchet_test.go).
func TestSDNVNetUpdateZoneKeepsTheEmptySentinel(t *testing.T) {
	e := declaredEndpoint(t, fiber.MethodPut, sdnScope+"/vnets/:vnet")
	prop := e.Parameters["zone"]
	if want := apischema.Rule("pve-object-id-or-empty"); prop.Pattern != want {
		t.Errorf("zone declares pattern %q, want the catalogued pve-object-id-or-empty %q", prop.Pattern, want)
	}
	if prop.MaxLength == nil {
		t.Error("zone declares no MaxLength, want 64 — the bound pveObjectNameParam sets")
	} else if *prop.MaxLength != 64 {
		t.Errorf("zone declares MaxLength %d, want 64 — the bound pveObjectNameParam sets", *prop.MaxLength)
	}
	for _, tt := range []struct {
		zone string
		ok   bool
	}{
		{"", true},
		{"storezone", true},
		{"..", false},
	} {
		_, err := e.Parameters.Validate(sdnParamsWith(t, e, map[string]any{"zone": tt.zone}))
		if (err == nil) != tt.ok {
			t.Errorf("zone %q: err = %v, want accepted=%v", tt.zone, err, tt.ok)
		}
	}
}

// TestSDNPathIDsRefuseATraversalSegment is the reason pveObjectNameParam exists. None of the SDN client
// methods runs proxmox.validatePathSegment and url.PathEscape leaves "." and ".." alone, so the request
// resolves onto the PARENT collection wherever a proxy in front of pveproxy normalises it (pveproxy itself
// takes the segment literally). The worst is PUT /cluster/sdn/zones/.., which normalises to PUT
// /cluster/sdn: the SDN APPLY endpoint, which refuses a zone field but applies the whole pending
// configuration for an update that carries none. Same permission, so not an escalation, but "change this
// zone" landing there is not a thing to leave declarable.
func TestSDNPathIDsRefuseATraversalSegment(t *testing.T) {
	for _, tt := range []struct {
		method string
		path   string
		param  string
	}{
		{fiber.MethodPut, sdnScope + "/zones/:zone", "zone"},
		{fiber.MethodDelete, sdnScope + "/zones/:zone", "zone"},
		{fiber.MethodPut, sdnScope + "/vnets/:vnet", "vnet"},
		{fiber.MethodDelete, sdnScope + "/vnets/:vnet", "vnet"},
		{fiber.MethodGet, sdnScope + "/vnets/:vnet/subnets", "vnet"},
		{fiber.MethodPost, sdnScope + "/vnets/:vnet/subnets", "vnet"},
		{fiber.MethodPut, sdnScope + "/vnets/:vnet/subnets/:subnet", "subnet"},
		{fiber.MethodDelete, sdnScope + "/vnets/:vnet/subnets/:subnet", "subnet"},
		{fiber.MethodPut, sdnScope + "/controllers/:controller", "controller"},
		{fiber.MethodDelete, sdnScope + "/controllers/:controller", "controller"},
		{fiber.MethodPut, sdnScope + "/ipams/:ipam", "ipam"},
		{fiber.MethodDelete, sdnScope + "/ipams/:ipam", "ipam"},
		{fiber.MethodGet, sdnScope + "/ipams/:ipam/status", "ipam"},
		{fiber.MethodPost, sdnScope + "/vnets/:vnet/ips", "vnet"},
		{fiber.MethodDelete, sdnScope + "/vnets/:vnet/ips", "vnet"},
		{fiber.MethodPut, sdnScope + "/dns/:dns", "dns"},
		{fiber.MethodDelete, sdnScope + "/dns/:dns", "dns"},
	} {
		t.Run(tt.method+" "+tt.path+" "+tt.param, func(t *testing.T) {
			e := declaredEndpoint(t, tt.method, tt.path)
			prop := requireDeclaredProperty(t, e, tt.param)
			if prop.Pattern == "" {
				t.Fatalf("%q carries no pattern, so nothing keeps \"..\" out of a Proxmox path segment", tt.param)
			}
			if _, err := e.Parameters.Validate(sdnParamsWith(t, e, nil)); err != nil {
				t.Fatalf("the known-good parameter set was rejected: %v", err)
			}
			for _, bad := range []string{".", "..", "a/b", `a\b`, "-leading", ""} {
				_, err := e.Parameters.Validate(sdnParamsWith(t, e, map[string]any{tt.param: bad}))
				if err == nil {
					t.Errorf("%q accepted %q", tt.param, bad)
					continue
				}
				if !strings.HasPrefix(err.Error(), tt.param+":") {
					t.Errorf("%q = %q was rejected, but the message blames something else: %v", tt.param, bad, err)
				}
			}
		})
	}
}

// sdnValidValues is one acceptable value per REQUIRED parameter across this
// slice. See networkValidValues for why a helper like this has to fail
// rather than guess.
//
// The ids are the placeholder scheme's, not textbook "tank"/"zone1": these
// are route substitutions and a value that could collide with a real object
// buys nothing and has to be argued about in every review.
var sdnValidValues = map[string]any{
	"cluster_id": testClusterID,
	"zone":       "storezone",
	"vnet":       "storevnet",
	"subnet":     "192.0.2.0/24",
	"controller": "storectl",
	"ipam":       "storeipam",
	"dns":        "storedns",
	"ip":         "192.0.2.10",
	"mac":        "02:00:00:00:00:01",
	"type":       "simple",
}

// sdnParamsWith fills every required parameter of e with a known-good value,
// then applies overrides.
//
// `subnet` needs the same two-spelling care the firewall helper gives
// `cidr`: the create body wants a CIDR and the update/delete path wants the
// derived id, so the path spelling is substituted when the route's path
// names it.
func sdnParamsWith(t *testing.T, e Endpoint, overrides map[string]any) map[string]any {
	t.Helper()
	pathParams := pathParamNames(e.Path)
	out := map[string]any{}
	for name, prop := range e.Parameters {
		if prop.Optional {
			continue
		}
		v, ok := sdnValidValues[name]
		if !ok {
			t.Fatalf("%s %s: no known-good value for required parameter %q; add one to sdnValidValues",
				e.Method, e.Path, name)
		}
		if name == "subnet" && slices.Contains(pathParams, name) {
			v = "storezone-192.0.2.0-24"
		}
		out[name] = v
	}
	for k, v := range overrides {
		out[k] = v
	}
	return out
}

// An unticked flag on a VNet update is a 0, and Proxmox clears an option only when
// delete= names it (Vnets.pm's update); omitted, the flag is left alone.
func TestSDNVNetUpdateClearsAFlagSentAsZero(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, body string
		want       url.Values
	}{
		{"both unticked", `{"vlanaware": 0, "isolate": 0}`, url.Values{"delete": {"isolate-ports,vlanaware"}}},
		{"one ticked, one left out", `{"isolate": 1}`, url.Values{"isolate-ports": {"1"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &accessUpdatePVE{}
			pve.reply("GET /api2/json/cluster/sdn/vnets/vnet01", `{"data":{"vlanaware":1,"isolate-ports":1}}`)
			h := handlers.NewNetworkHandler(db.New(newClusterStore(t, pve.serve(t), "", "")), accessUpdateEncKey, nil)
			app := mountReal(t, stubAuth(grantsOf("manage:network")),
				realRoute{fiber.MethodPut, sdnScope + "/vnets/:vnet", h.UpdateSDNVNet})
			target := strings.ReplaceAll(sdnScope+"/vnets/vnet01", ":cluster_id", testClusterID)
			req := jsonRequest(fiber.MethodPut, target, tt.body)
			req.Header.Set("X-Test-User", "yes")
			if status, body := sendBody(t, app, req); status != fiber.StatusOK {
				t.Fatalf("answered %d %s", status, body)
			}
			var got url.Values
			for _, r := range pve.requests() {
				if r.method == fiber.MethodPut {
					got = r.form
				}
			}
			if !sameForm(got, tt.want) {
				t.Errorf("Proxmox was sent %v, want %v", got, tt.want)
			}
		})
	}
}

// An update clears by name: a flag sent as 0 or a `delete` entry reaches Proxmox as
// delete=, but only for an option the object read just before has, and an option
// both deleted and set is a 400. Subnet, VNet and DNS stand for the six kinds. A
// zone's type options (pve-network Zones/*Plugin.pm) reach Proxmox and come back.
func TestSDNUpdatesClearByName(t *testing.T) {
	t.Parallel()
	type route struct {
		method, pattern, target string
		handler                 func(*handlers.NetworkHandler) Handler
	}
	put := func(pattern, target string, h func(*handlers.NetworkHandler) Handler) route {
		return route{fiber.MethodPut, pattern, target, h}
	}
	subnet := put("/vnets/:vnet/subnets/:subnet", "/vnets/vnet01/subnets/zone01-192.0.2.0-24",
		func(h *handlers.NetworkHandler) Handler { return h.UpdateSDNSubnet })
	vnet := put("/vnets/:vnet", "/vnets/vnet01", func(h *handlers.NetworkHandler) Handler { return h.UpdateSDNVNet })
	dns := put("/dns/:dns", "/dns/dns01", func(h *handlers.NetworkHandler) Handler { return h.UpdateSDNDNS })
	zone := put("/zones/:zone", "/zones/zone01", func(h *handlers.NetworkHandler) Handler { return h.UpdateSDNZone })
	controller := put("/controllers/:controller", "/controllers/ctl01",
		func(h *handlers.NetworkHandler) Handler { return h.UpdateSDNController })
	ipam := put("/ipams/:ipam", "/ipams/ipam01", func(h *handlers.NetworkHandler) Handler { return h.UpdateSDNIPAM })
	zoneCreate := route{fiber.MethodPost, "/zones", "/zones", func(h *handlers.NetworkHandler) Handler { return h.CreateSDNZone }}
	zoneRead := route{fiber.MethodGet, "/zones/:zone", "/zones/zone01", func(h *handlers.NetworkHandler) Handler { return h.GetSDNZone }}
	controllerCreate := route{fiber.MethodPost, "/controllers", "/controllers",
		func(h *handlers.NetworkHandler) Handler { return h.CreateSDNController }}
	controllerRead := route{fiber.MethodGet, "/controllers/:controller", "/controllers/ctl01",
		func(h *handlers.NetworkHandler) Handler { return h.GetSDNController }}
	const evpnController = `{"controller":"ctl01","type":"evpn","asn":65000,"bgp-mode":"internal",` +
		`"peer-group-name":"group01","fabric":"fabric01","route-map-in":"map01","route-map-out":"map02"}`
	ipamCreate := route{fiber.MethodPost, "/ipams", "/ipams", func(h *handlers.NetworkHandler) Handler { return h.CreateSDNIPAM }}
	ipamList := route{fiber.MethodGet, "/ipams", "/ipams", func(h *handlers.NetworkHandler) Handler { return h.ListSDNIPAMs }}
	fingerprint := strings.TrimSuffix(strings.Repeat("AA:", 32), ":")
	subnetCreate := route{fiber.MethodPost, "/vnets/:vnet/subnets", "/vnets/vnet01/subnets",
		func(h *handlers.NetworkHandler) Handler { return h.CreateSDNSubnet }}
	subnetRead := route{fiber.MethodGet, "/vnets/:vnet/subnets/:subnet", "/vnets/vnet01/subnets/zone01-192.0.2.0-24",
		func(h *handlers.NetworkHandler) Handler { return h.GetSDNSubnet }}
	// Subnets.pm sdn_subnets_config derives cidr, zone, network and mask from the id.
	const subnetGet = `{"subnet":"zone01-192.0.2.0-24","vnet":"vnet01","type":"subnet","dnszoneprefix":"adm",` +
		`"cidr":"192.0.2.0/24","zone":"zone01","network":"192.0.2.0","mask":"24"}`
	ranges := []string{"start-address=192.0.2.10,end-address=192.0.2.20", "start-address=192.0.2.30,end-address=192.0.2.40"}
	const evpnRead = `{"zone":"zone01","type":"evpn","exitnodes-primary":"pve-01","exitnodes-local-routing":1,` +
		`"rt-import":"65000:9901","secondary-controllers":["ctl02","ctl03"],"vxlan-port":4790,"bridge-disable-mac-learning":1}`
	const simpleRead = `{"zone":"zone01","type":"simple","ipam":"pve","dhcp":"dnsmasq","dedicated-vrf":1,"ct-zone":16384,` +
		`"route":["prefix=198.51.100.0/24,via=192.0.2.1"]}`
	for _, tt := range []struct {
		name       string
		r          route
		body, read string
		want       url.Values
		status     int
		served     string // for a read, what the answer must carry
	}{
		{"snat unticked", subnet, `{"snat":0}`, `{"snat":1}`, url.Values{"delete": {"snat"}}, 200, ""},
		{"snat unticked, not set", subnet, `{"snat":0}`, `{"gateway":"192.0.2.1"}`, nil, 200, ""},
		{"ranges sent one key each", subnet,
			`{"gateway":"192.0.2.1","dhcp-range":["` + ranges[0] + `","` + ranges[1] + `"]}`, `{}`,
			url.Values{"gateway": {"192.0.2.1"}, "dhcp-range": ranges}, 200, ""},
		{"alias emptied", vnet, `{"delete":["alias"]}`, `{"alias":"uplink"}`, url.Values{"delete": {"alias"}}, 200, ""},
		{"read failed keeps only explicit deletes", subnet, `{"snat":0,"delete":["gateway"]}`, `null`, url.Values{"delete": {"gateway"}}, 200, ""},
		{"empty range list", subnet, `{"dhcp-range":[]}`, `{"dhcp-range":[{"start-address":"192.0.2.10","end-address":"192.0.2.20"}]}`,
			url.Values{"delete": {"dhcp-range"}}, 200, ""},
		{"zone flag unticked", zone, `{"advertise-subnets":0}`, `{"advertise-subnets":1}`, url.Values{"delete": {"advertise-subnets"}}, 200, ""},
		{"controller loopback cleared", controller, `{"delete":["loopback"]}`, `{"loopback":"lo"}`, url.Values{"delete": {"loopback"}}, 200, ""},
		// The two plugin routes carry delete to Proxmox as well, whichever it accepts.
		{"ipam delete carried", ipam, `{"delete":["token"]}`, `{"token":"x"}`, url.Values{"delete": {"token"}}, 200, ""},
		{"dns delete carried", dns, `{"delete":["url"]}`, `{"url":"https://dns.example.com"}`, url.Values{"delete": {"url"}}, 200, ""},
		{"set and deleted", vnet, `{"alias":"uplink","delete":["alias"]}`, `{"alias":"old"}`, nil, 400, ""},
		{"not deletable", vnet, `{"delete":["zone"]}`, `{}`, nil, 400, ""},
		{"a simple zone's automatic DHCP", zoneCreate, `{"zone":"zone01","type":"simple","ipam":"pve","dhcp":"dnsmasq"}`, `{}`,
			url.Values{"zone": {"zone01"}, "type": {"simple"}, "ipam": {"pve"}, "dhcp": {"dnsmasq"}}, 201, ""},
		{"an EVPN zone's options, one key per controller", zoneCreate,
			`{"zone":"zone01","type":"evpn","controller":"ctl01","vrf-vxlan":9901,"exitnodes-primary":"pve-01",` +
				`"exitnodes-local-routing":1,"rt-import":"65000:9901","secondary-controllers":["ctl02","ctl03"],` +
				`"vxlan-port":4790,"bridge-disable-mac-learning":1}`, `{}`,
			url.Values{"zone": {"zone01"}, "type": {"evpn"}, "controller": {"ctl01"}, "vrf-vxlan": {"9901"},
				"exitnodes-primary": {"pve-01"}, "exitnodes-local-routing": {"1"}, "rt-import": {"65000:9901"},
				"secondary-controllers": {"ctl02", "ctl03"}, "vxlan-port": {"4790"}, "bridge-disable-mac-learning": {"1"}}, 201, ""},
		{"exit nodes' local routing unticked", zone, `{"exitnodes-local-routing":0}`, evpnRead,
			url.Values{"delete": {"exitnodes-local-routing"}}, 200, ""},
		{"additional controllers emptied", zone, `{"secondary-controllers":[]}`, evpnRead,
			url.Values{"delete": {"secondary-controllers"}}, 200, ""},
		{"a simple zone's VRF and routes, one key per route", zoneCreate,
			`{"zone":"zone01","type":"simple","dedicated-vrf":1,"route":["prefix=192.0.2.128/25,via=192.0.2.1","prefix=0.0.0.0/0,iface=eth0"]}`, `{}`,
			url.Values{"zone": {"zone01"}, "type": {"simple"}, "dedicated-vrf": {"1"},
				"route": {"prefix=192.0.2.128/25,via=192.0.2.1", "prefix=0.0.0.0/0,iface=eth0"}}, 201, ""},
		{"routes emptied", zone, `{"route":[]}`, simpleRead, url.Values{"delete": {"route"}}, 200, ""},
		{"VRF unticked", zone, `{"dedicated-vrf":0}`, simpleRead, url.Values{"delete": {"dedicated-vrf"}}, 200, ""},
		{"routes and VRF removed in one edit", zone, `{"dedicated-vrf":0,"route":[]}`, simpleRead,
			url.Values{"delete": {"dedicated-vrf,route"}}, 200, ""},
		{"routes set and deleted", zone, `{"route":["prefix=192.0.2.128/25,via=192.0.2.1"],"delete":["route"]}`, simpleRead, nil, 400, ""},
		{"a zone MTU up to the API's 65535", zone, `{"mtu":65535}`, `{"mtu":1500}`, url.Values{"mtu": {"65535"}}, 200, ""},
		{"a VNet alias up to the API's 256", vnet, `{"alias":"` + strings.Repeat("a", 256) + `"}`, `{"alias":"lab"}`,
			url.Values{"alias": {strings.Repeat("a", 256)}}, 200, ""},
		{"an EVPN zone reads back", zoneRead, "", evpnRead, nil, 200, evpnRead},
		{"a subnet's DNS zone prefix on create", subnetCreate, `{"subnet":"192.0.2.0/24","dnszoneprefix":"adm"}`, `[]`,
			url.Values{"subnet": {"192.0.2.0/24"}, "type": {"subnet"}, "dnszoneprefix": {"adm"}}, 201, ""},
		{"a subnet's DNS zone prefix on update", subnet, `{"dnszoneprefix":"adm"}`, `{}`,
			url.Values{"dnszoneprefix": {"adm"}}, 200, ""},
		{"a subnet reads back its CIDR", subnetRead, "", subnetGet, nil, 200, subnetGet},
		{"a BGP controller's eBGP and multipath", controllerCreate,
			`{"controller":"bgppve-01","type":"bgp","node":"pve-01","asn":65001,"peers":"192.0.2.11",` +
				`"ebgp":1,"bgp-multipath-as-path-relax":1}`, `[]`,
			url.Values{"controller": {"bgppve-01"}, "type": {"bgp"}, "node": {"pve-01"}, "asn": {"65001"},
				"peers": {"192.0.2.11"}, "ebgp": {"1"}, "bgp-multipath-as-path-relax": {"1"}}, 201, ""},
		{"an empty route map is not sent", controllerCreate,
			`{"controller":"ctl01","type":"evpn","asn":65000,"route-map-in":"","route-map-out":"map02"}`, `[]`,
			url.Values{"controller": {"ctl01"}, "type": {"evpn"}, "asn": {"65000"}, "route-map-out": {"map02"}}, 201, ""},
		{"an EVPN controller's BGP mode and peer group", controller, `{"bgp-mode":"internal","peer-group-name":"group01"}`,
			`{"asn":65000}`, url.Values{"bgp-mode": {"internal"}, "peer-group-name": {"group01"}}, 200, ""},
		{"eBGP unticked", controller, `{"ebgp":0}`, `{"ebgp":1}`, url.Values{"delete": {"ebgp"}}, 200, ""},
		{"an EVPN controller reads back", controllerRead, "", evpnController, nil, 200, evpnController},
		{"a NetBox IPAM's fingerprint", ipamCreate,
			`{"ipam":"ipam01","type":"netbox","url":"https://192.0.2.30/api","token":"x","fingerprint":"` + fingerprint + `"}`,
			`[]`, url.Values{"ipam": {"ipam01"}, "type": {"netbox"}, "url": {"https://192.0.2.30/api"}, "token": {"x"},
				"fingerprint": {fingerprint}}, 201, ""},
		{"a PowerDNS TTL and fingerprint", dns, `{"ttl":3600,"fingerprint":"` + fingerprint + `"}`, `{}`,
			url.Values{"ttl": {"3600"}, "fingerprint": {fingerprint}}, 200, ""},
		{"an IPAM list keeps the fingerprint, never the token", ipamList, "",
			`[{"ipam":"ipam01","type":"netbox","url":"https://192.0.2.30/api","token":"x","fingerprint":"` + fingerprint + `"}]`,
			nil, 200, `{"items":[{"ipam":"ipam01","type":"netbox","url":"https://192.0.2.30/api","fingerprint":"` + fingerprint + `"}]}`},
		{"a simple zone reads back", zoneRead, "", simpleRead, nil, 200, simpleRead},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &accessUpdatePVE{}
			pve.reply("GET /api2/json/cluster/sdn"+tt.r.target, `{"data":`+tt.read+`}`)
			h := handlers.NewNetworkHandler(db.New(newClusterStore(t, pve.serve(t), "", "")), accessUpdateEncKey, nil)
			app := mountReal(t, stubAuth(grantsOf("manage:network", "view:network")),
				realRoute{tt.r.method, sdnScope + tt.r.pattern, tt.r.handler(h)})
			req := jsonRequest(tt.r.method, strings.ReplaceAll(sdnScope, ":cluster_id", testClusterID)+tt.r.target, tt.body)
			req.Header.Set("X-Test-User", "yes")
			status, body := sendBody(t, app, req)
			if status != tt.status {
				t.Fatalf("answered %d %s, want %d", status, body, tt.status)
			}
			var got url.Values
			for _, r := range pve.requests() {
				if r.method == tt.r.method && r.method != fiber.MethodGet {
					got = r.form
				}
			}
			if !sameForm(got, tt.want) {
				t.Errorf("Proxmox was sent %v, want %v", got, tt.want)
			}
			if tt.served != "" {
				var want, served map[string]any
				if err := json.Unmarshal([]byte(tt.served), &want); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(body, &served); err != nil {
					t.Fatalf("answer %s: %v", body, err)
				}
				for k, v := range want {
					if !reflect.DeepEqual(served[k], v) {
						t.Errorf("%s read back as %v, want %v", k, served[k], v)
					}
				}
			}
		})
	}
}

// SDN edits are compare-and-swap: a single read answers its file's digest, an update relays the digest
// it is sent, and Proxmox's stale-digest die (pve-common assert_if_modified, wrapped by pve-network's
// lock_sdn_config as "update sdn zone object failed: …") is a 409. No IPAM or DNS digest is handed out.
func TestSDNEditsCompareAndSwap(t *testing.T) {
	t.Parallel()
	const digest = "0f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c"
	const stale = `{"data":null,"message":"update sdn zone object failed: detected modified configuration - ` +
		`file changed by other user? Try again.\n"}`
	type route struct {
		method, pattern, target string
		handler                 func(*handlers.NetworkHandler) Handler
	}
	get := func(pattern, target string, h func(*handlers.NetworkHandler) Handler) route {
		return route{fiber.MethodGet, pattern, target, h}
	}
	zoneRead := get("/zones/:zone", "/zones/zone01", func(h *handlers.NetworkHandler) Handler { return h.GetSDNZone })
	zonePut := route{fiber.MethodPut, "/zones/:zone", "/zones/zone01",
		func(h *handlers.NetworkHandler) Handler { return h.UpdateSDNZone }}
	ipamPut := route{fiber.MethodPut, "/ipams/:ipam", "/ipams/ipam01",
		func(h *handlers.NetworkHandler) Handler { return h.UpdateSDNIPAM }}
	for _, tt := range []struct {
		name       string
		r          route
		body, read string // read: Proxmox's answer to the GET of the route's target
		refusePut  bool
		status     int
		wantForm   url.Values // what the PUT sent; nil for a read
		wantDigest string     // the response's digest; "" for none
	}{
		{"zone read", zoneRead, "", `{"zone":"zone01","type":"simple","digest":"` + digest + `"}`, false, 200, nil, digest},
		{"vnet read", get("/vnets/:vnet", "/vnets/vnet01", func(h *handlers.NetworkHandler) Handler { return h.GetSDNVNet }),
			"", `{"vnet":"vnet01","zone":"zone01","type":"vnet","digest":"` + digest + `"}`, false, 200, nil, digest},
		{"subnet read", get("/vnets/:vnet/subnets/:subnet", "/vnets/vnet01/subnets/zone01-192.0.2.0-24",
			func(h *handlers.NetworkHandler) Handler { return h.GetSDNSubnet }),
			"", `{"subnet":"zone01-192.0.2.0-24","vnet":"vnet01","type":"subnet","digest":"` + digest + `"}`, false, 200, nil, digest},
		{"controller read", get("/controllers/:controller", "/controllers/ctl01",
			func(h *handlers.NetworkHandler) Handler { return h.GetSDNController }),
			"", `{"controller":"ctl01","type":"evpn","asn":65000,"digest":"` + digest + `"}`, false, 200, nil, digest},
		{"zone update relays the digest", zonePut, `{"mtu":1450,"digest":"` + digest + `"}`, `{"mtu":1400}`, false, 200,
			url.Values{"mtu": {"1450"}, "digest": {digest}}, ""},
		{"an API caller's IPAM digest is relayed", ipamPut, `{"url":"https://ipam.example.com","digest":"` + digest + `"}`,
			`{"url":"https://old.example.com"}`, false, 200, url.Values{"url": {"https://ipam.example.com"}, "digest": {digest}}, ""},
		{"a stale digest is a conflict", zonePut, `{"mtu":1450,"digest":"` + digest + `"}`, `{"mtu":1400}`, true, 409,
			url.Values{"mtu": {"1450"}, "digest": {digest}}, ""},
		{"the IPAM list hands out no digest", get("/ipams", "/ipams", func(h *handlers.NetworkHandler) Handler { return h.ListSDNIPAMs }),
			"", `[{"ipam":"pve","type":"pve","digest":"` + digest + `"}]`, false, 200, nil, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &accessUpdatePVE{}
			pve.reply("GET /api2/json/cluster/sdn"+tt.r.target, `{"data":`+tt.read+`}`)
			if tt.refusePut {
				pve.refuse("PUT /api2/json/cluster/sdn"+tt.r.target, fiber.StatusInternalServerError, stale)
			}
			h := handlers.NewNetworkHandler(db.New(newClusterStore(t, pve.serve(t), "", "")), accessUpdateEncKey, nil)
			app := mountReal(t, stubAuth(grantsOf("view:network", "manage:network")),
				realRoute{tt.r.method, sdnScope + tt.r.pattern, tt.r.handler(h)})
			req := jsonRequest(tt.r.method, strings.ReplaceAll(sdnScope, ":cluster_id", testClusterID)+tt.r.target, tt.body)
			req.Header.Set("X-Test-User", "yes")
			status, body := sendBody(t, app, req)
			if status != tt.status {
				t.Fatalf("answered %d %s, want %d", status, body, tt.status)
			}
			var sent url.Values
			for _, r := range pve.requests() {
				if r.method == fiber.MethodPut {
					sent = r.form
				}
			}
			if !sameForm(sent, tt.wantForm) {
				t.Errorf("Proxmox was sent %v, want %v", sent, tt.wantForm)
			}
			if tt.wantForm != nil {
				return
			}
			var one struct {
				Digest string `json:"digest"`
			}
			var list struct {
				Items []map[string]any `json:"items"`
			}
			if strings.HasPrefix(tt.r.pattern, "/ipams") {
				if err := json.Unmarshal(body, &list); err != nil || len(list.Items) != 1 {
					t.Fatalf("list body %s: %v", body, err)
				}
				if _, has := list.Items[0]["digest"]; has {
					t.Errorf("the IPAM list carries a digest: %s", body)
				}
				return
			}
			if err := json.Unmarshal(body, &one); err != nil || one.Digest != tt.wantDigest {
				t.Errorf("read answered %s (%v), want digest %q", body, err, tt.wantDigest)
			}
		})
	}
}

// A grid reads the pending view, which pve-network builds in SDN.pm pending_config: the running values at
// the top, each staged one under pending ("deleted" for a removed key), a new object's keys there alone,
// and the object's state. The flag reaches Proxmox only when asked for, and both come back.
func TestSDNListsReadThePendingView(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, pattern, target, query, wantQuery, row string
		handler                                      func(*handlers.NetworkHandler) Handler
	}{
		{"zones", "/zones", "/zones", "?pending=1", "pending=1",
			`{"zone":"zone01","type":"simple","mtu":1450,"pending":{"mtu":1500,"dns":"deleted"},"state":"changed"}`,
			func(h *handlers.NetworkHandler) Handler { return h.ListSDNZones }},
		{"vnets", "/vnets", "/vnets", "?pending=1", "pending=1",
			`{"vnet":"vnet01","type":"vnet","pending":{"zone":"zone01","tag":100},"state":"new"}`,
			func(h *handlers.NetworkHandler) Handler { return h.ListSDNVNets }},
		{"subnets", "/vnets/:vnet/subnets", "/vnets/vnet01/subnets", "?pending=1", "pending=1",
			`{"subnet":"zone01-192.0.2.0-24","vnet":"vnet01","type":"subnet","cidr":"192.0.2.0/24",` +
				`"pending":{"gateway":"192.0.2.1"},"state":"new"}`,
			func(h *handlers.NetworkHandler) Handler { return h.ListSDNSubnets }},
		{"controllers", "/controllers", "/controllers", "?pending=1", "pending=1",
			`{"controller":"ctl01","type":"evpn","asn":65000,"pending":{"asn":65001},"state":"changed"}`,
			func(h *handlers.NetworkHandler) Handler { return h.ListSDNControllers }},
		{"running", "/zones", "/zones", "?running=1", "running=1", `{"zone":"zone01","type":"simple"}`,
			func(h *handlers.NetworkHandler) Handler { return h.ListSDNZones }},
		{"the plain view asks for neither", "/zones", "/zones", "", "", `{"zone":"zone01","type":"simple"}`,
			func(h *handlers.NetworkHandler) Handler { return h.ListSDNZones }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &accessUpdatePVE{}
			pve.reply("GET /api2/json/cluster/sdn"+tt.target, `{"data":[`+tt.row+`]}`)
			h := handlers.NewNetworkHandler(db.New(newClusterStore(t, pve.serve(t), "", "")), accessUpdateEncKey, nil)
			app := mountReal(t, stubAuth(grantsOf("view:network")),
				realRoute{fiber.MethodGet, sdnScope + tt.pattern, tt.handler(h)})
			req := jsonRequest(fiber.MethodGet, strings.ReplaceAll(sdnScope, ":cluster_id", testClusterID)+tt.target+tt.query, "")
			req.Header.Set("X-Test-User", "yes")
			status, body := sendBody(t, app, req)
			if status != fiber.StatusOK {
				t.Fatalf("answered %d %s", status, body)
			}
			reqs := pve.requests()
			asked := make([]string, 0, len(reqs))
			for _, r := range reqs {
				asked = append(asked, r.query)
			}
			if !slices.Equal(asked, []string{tt.wantQuery}) {
				t.Errorf("Proxmox was asked with %q, want %q", asked, tt.wantQuery)
			}
			var got struct {
				Items []map[string]any `json:"items"`
			}
			var want map[string]any
			if err := json.Unmarshal(body, &got); err != nil || len(got.Items) != 1 {
				t.Fatalf("answer %s: %v", body, err)
			}
			if err := json.Unmarshal([]byte(tt.row), &want); err != nil {
				t.Fatal(err)
			}
			for _, k := range []string{"pending", "state"} {
				if !reflect.DeepEqual(got.Items[0][k], want[k]) {
					t.Errorf("%s came back as %v, want %v", k, got.Items[0][k], want[k])
				}
			}
		})
	}
}

// A mapping's ip and mac are validated here, as Proxmox's formats do, and the
// update's VMID stays in Proxmox's range; the writes carry no lock-token.
func TestSDNIPMappingRoutesValidateAddresses(t *testing.T) {
	for _, tt := range []struct {
		name      string
		overrides map[string]any
		wantParam string
	}{
		{"good", nil, ""},
		{"bad mac", map[string]any{"mac": "02:00:00:00:00"}, "mac"},
		{"multicast mac", map[string]any{"mac": "01:00:00:00:00:01"}, "mac"},
		{"bad ip", map[string]any{"ip": "192.0.2.300"}, "ip"},
		{"vmid below 100", map[string]any{"vmid": 99}, "vmid"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := declaredEndpoint(t, fiber.MethodPut, sdnScope+"/vnets/:vnet/ips")
			_, err := e.Parameters.Validate(sdnParamsWith(t, e, tt.overrides))
			if (err == nil) != (tt.wantParam == "") || (err != nil && !strings.HasPrefix(err.Error(), tt.wantParam+":")) {
				t.Errorf("err = %v, want a refusal of %q", err, tt.wantParam)
			}
		})
	}
	// A guest's uppercase MAC reaches Proxmox as written: the IPAM matches case-sensitively.
	e := declaredEndpoint(t, fiber.MethodPut, sdnScope+"/vnets/:vnet/ips")
	got, err := e.Parameters.Validate(sdnParamsWith(t, e, map[string]any{"mac": "BC:24:11:AA:BB:CC"}))
	if err != nil || got.String("mac") != "BC:24:11:AA:BB:CC" {
		t.Errorf("uppercase MAC: %v, %v", got, err)
	}
	if _, ok := declaredEndpoint(t, fiber.MethodPost, sdnScope+"/vnets/:vnet/ips").Parameters["lock-token"]; ok {
		t.Error("the IP mapping routes declare lock-token, which Proxmox's Ips.pm does not know")
	}
}

// A route re-sent with its prefix not first is the route the zone holds: the
// audit names only what changed.
func TestSDNZoneRouteResentInAnotherOrderIsNoChange(t *testing.T) {
	t.Parallel()
	pve := &accessUpdatePVE{}
	pve.reply("GET /api2/json/cluster/sdn/zones/zone01", `{"data":{"zone":"zone01","type":"simple","mtu":1500,`+
		`"route":["prefix=198.51.100.0/24,via=192.0.2.1","prefix=0.0.0.0/0,iface=eth0"]}}`)
	store := newClusterStore(t, pve.serve(t), "", "")
	h := handlers.NewNetworkHandler(db.New(store), accessUpdateEncKey, nil)
	app := mountReal(t, stubAuth(grantsOf("manage:network", "view:network")),
		realRoute{fiber.MethodPut, sdnScope + "/zones/:zone", h.UpdateSDNZone})
	req := jsonRequest(fiber.MethodPut, strings.ReplaceAll(sdnScope, ":cluster_id", testClusterID)+"/zones/zone01",
		`{"mtu":1400,"route":["via=192.0.2.1,prefix=198.51.100.0/24","iface=eth0,prefix=0.0.0.0/0"]}`)
	req.Header.Set("X-Test-User", "yes")
	if status, body := sendBody(t, app, req); status != http.StatusOK {
		t.Fatalf("answered %d %s", status, body)
	}
	if row := oneAccessAuditRow(t, store.auditRows()); !strings.Contains(row.details, `"fields":["mtu"]`) {
		t.Errorf("audit details %s, want the MTU alone changed", row.details)
	}
}
