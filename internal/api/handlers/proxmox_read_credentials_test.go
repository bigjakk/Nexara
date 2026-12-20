package handlers

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/token"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// Six GET handlers return a Proxmox struct with credential-shaped fields and keep them out of the
// response: storage/:storage_id/config StorageConfig{password,keyring}, sdn/ipams SDNIPAM{token},
// sdn/dns SDNDNS{key}, access/users and access/users/:userid AccessUser{keys} (a has_keys bool says
// whether it is set), nodes/:node_name/subscription NodeSubscription{key,serverid,signature}, all
// gated on view:* every Viewer holds. Three layers: TestReadStructsStripCredentials
// fills every string field with a probe and checks what survives into the JSON (it fails when a strip
// is removed and on a NEW credential-shaped field nobody classified); the ...HasOneConstructor guards pin
// the bodies to their constructors; TestGuard_CredentialReadsAreShapedBeforeResponding requires every
// reading handler to call its shaper. Limits: THIS package and the six readStructs only, and the walk
// is flat and string-only: a credential-bearing struct held as a field is never opened (exporting a
// field buys no coverage; the fix is redaction on the TYPE).

// readStruct is one Proxmox struct that a GET handler in this package hands to
// the response writer, together with the classification of every
// credential-shaped field on it.
type readStruct struct {
	// name is what the failure message calls the struct.
	name string
	// typ is the Proxmox struct itself, walked field by field.
	typ reflect.Type
	// respond runs the value through the handler's own response shaping and
	// returns exactly what would be marshalled. The test never re-implements
	// the stripping: if respond stops stripping, the test fails.
	respond func(reflect.Value) any
	// stripped are the json names respond must blank.
	stripped []string
	// keptFields are the credential-SHAPED names that are not credentials,
	// each with the reason it stays. A value here must still reach the body:
	// stripping it would be noise, and silently dropping it would break the
	// editor that reads it.
	keptFields map[string]string
	// keptNonString are the keptFields that are not strings, which the probe
	// cannot write: an explicit opt-in per field, so a kept string retyped
	// later fails instead of passing unprobed.
	keptNonString []string
}

// readStructs lists the six response structs. Every other internal/proxmox struct with a
// credential-shaped field was reviewed and is not enforced here: AccessToken carries no secret (PVE
// returns a token's value once, at creation); AccessTokenCreated.Value IS the secret, returned on
// purpose and kept out of the audit row; TermProxyResponse.Password is never read (Ticket is noVNC's
// password, logged by length only); TargetEndpoint.
// APIToken and ClientConfig.TokenSecret are never returned by a handler and redact on the TYPE
// (TestGuard_TargetEndpointNeverPrintsItsToken, TestGuard_ClientConfigNeverPrintsItsTokenSecret in
// internal/proxmox); TLS fingerprints are public; VMConfig is a bare map no field list can guard;
// AccessDomainDetail's cert and certkey are paths on the node, and TestAccessDomainFieldSet pins
// its every field.
func readStructs() []readStruct {
	return []readStruct{
		{
			name: "proxmox.StorageConfig",
			typ:  reflect.TypeOf(proxmox.StorageConfig{}),
			respond: func(v reflect.Value) any {
				cfg, ok := v.Interface().(proxmox.StorageConfig)
				if !ok {
					panic("readStructs: StorageConfig probe built the wrong type")
				}
				cfg.Type = "pbs" // the kept keys below are a pbs storage's; other types blank them
				return newStorageConfigResponse(cfg)
			},
			stripped: []string{"password", "keyring"},
			keptFields: map[string]string{
				"fingerprint":   "the PBS server's TLS certificate fingerprint — public, and the edit dialog shows it",
				"master-pubkey": "a PUBLIC key: PBS encrypts a copy of the backup key to it so the private half can recover it",
				"encryption-key": "the key's FINGERPRINT on this read — PBSPlugin stores the key under /etc/pve/priv and " +
					"writes only its fingerprint (or 1) to storage.cfg — and the edit dialog shows it read-only as " +
					"the storage's encryption status, which a non-empty value is the only sign of",
			},
		},
		{
			name: "proxmox.SDNIPAM",
			typ:  reflect.TypeOf(proxmox.SDNIPAM{}),
			respond: func(v reflect.Value) any {
				ipam, ok := v.Interface().(proxmox.SDNIPAM)
				if !ok {
					panic("readStructs: SDNIPAM probe built the wrong type")
				}
				return sdnIPAMsForRead([]proxmox.SDNIPAM{ipam})
			},
			stripped: []string{"token"},
			keptFields: map[string]string{
				"fingerprint": "the SHA-256 fingerprint of the plugin's TLS certificate, which the server shows anyone who connects",
			},
		},
		{
			name: "proxmox.SDNDNS",
			typ:  reflect.TypeOf(proxmox.SDNDNS{}),
			respond: func(v reflect.Value) any {
				dns, ok := v.Interface().(proxmox.SDNDNS)
				if !ok {
					panic("readStructs: SDNDNS probe built the wrong type")
				}
				return sdnDNSForRead([]proxmox.SDNDNS{dns})
			},
			stripped: []string{"key"},
			keptFields: map[string]string{
				"fingerprint": "the SHA-256 fingerprint of the server's TLS certificate, which it shows anyone who connects",
			},
		},
		{
			name: "proxmox.AccessUser",
			typ:  reflect.TypeOf(proxmox.AccessUser{}),
			respond: func(v reflect.Value) any {
				user, ok := v.Interface().(proxmox.AccessUser)
				if !ok {
					panic("readStructs: AccessUser probe built the wrong type")
				}
				return accessUsersForRead([]proxmox.AccessUser{user})
			},
			stripped: []string{"keys"},
			keptFields: map[string]string{
				"tokens": "token METADATA from user.cfg (tokenid, comment, expire, privsep): Proxmox keeps token " +
					"secrets in /etc/pve/priv/token.cfg and returns a value only once, from create or regenerate " +
					"(AccessTokenCreated), never in /access/users?full=1",
			},
			keptNonString: []string{"tokens"},
		},
		{
			name: "proxmox.AccessUserDetail",
			typ:  reflect.TypeOf(proxmox.AccessUserDetail{}),
			respond: func(v reflect.Value) any {
				user, ok := v.Interface().(proxmox.AccessUserDetail)
				if !ok {
					panic("readStructs: AccessUserDetail probe built the wrong type")
				}
				return accessUserDetailForRead(user)
			},
			stripped:   []string{"keys"},
			keptFields: map[string]string{},
		},
		{
			// key and serverid are the enterprise repository's login and
			// signature signs an offline key (pve-manager Subscription.pm).
			name: "proxmox.NodeSubscription",
			typ:  reflect.TypeOf(proxmox.NodeSubscription{}),
			respond: func(v reflect.Value) any {
				sub, ok := v.Interface().(proxmox.NodeSubscription)
				if !ok {
					panic("readStructs: NodeSubscription probe built the wrong type")
				}
				return nodeSubscriptionForRead(sub)
			},
			stripped:   []string{"key", "serverid", "signature"},
			keptFields: map[string]string{},
		},
	}
}

// jsonName is the wire name of a struct field, or "" when it is not marshalled.
func jsonName(f reflect.StructField) string {
	tag, ok := f.Tag.Lookup("json")
	if !ok {
		return f.Name
	}
	name, _, _ := strings.Cut(tag, ",")
	switch name {
	case "-":
		return ""
	case "":
		return f.Name
	}
	return name
}

// probeValue is the marker written into a field. It has to be findable in the
// marshalled body and obviously not a real credential — this repo is public.
func probeValue(structName, wireName string) string {
	return fmt.Sprintf("PROBE-%s-%s-NOT-A-REAL-VALUE", structName, wireName)
}

// TestReadStructsStripCredentials fills every string field of each read struct
// with a distinct probe, runs it through the handler's own response shaping,
// and reads the resulting JSON back.
//
// A stripped field's probe must be gone and its key with it; a kept field's
// probe must survive. A credential-shaped field that is in neither list fails
// the test by name — that is the guard against a NEW credential appearing on a
// struct these handlers return.
func TestReadStructsStripCredentials(t *testing.T) {
	structsSeen := 0

	for _, rs := range readStructs() {
		t.Run(rs.name, func(t *testing.T) {
			if rs.typ.Kind() != reflect.Struct {
				t.Fatalf("%s is a %s, not a struct — the probe cannot fill it", rs.name, rs.typ.Kind())
			}

			probe := reflect.New(rs.typ).Elem()
			credentialFields := 0
			// aliveProbes are the probes of fields that are NOT credentials.
			// At least one must reach the body, otherwise "the secret is
			// absent" is true only because nothing was marshalled at all.
			aliveProbes := map[string]string{}
			// probed records the wire names actually written, so a stripped
			// entry naming a field that no longer exists is caught. Without
			// this, deleting Keyring from StorageConfig while leaving
			// "keyring" in stripped would keep passing: the probe is never
			// written, so its absence from the body proves nothing.
			probed := map[string]bool{}
			// keptUnprobed are the keptNonString fields met: neither probed nor
			// looked for in the body.
			keptUnprobed := map[string]bool{}

			for i := range rs.typ.NumField() {
				field := rs.typ.Field(i)
				if !field.IsExported() {
					continue
				}
				name := jsonName(field)
				if name == "" {
					continue
				}
				credential := isCredentialish(name)
				if credential {
					credentialFields++
					classified := slices.Contains(rs.stripped, name)
					if _, kept := rs.keptFields[name]; kept {
						classified = true
					}
					if !classified {
						t.Errorf("%s.%s (json %q) looks like a credential and nothing in this test says what to do with it.\n"+
							"Either blank it on the read and add %q to stripped, or, if it is not a secret "+
							"(a public key or a fingerprint is not), add it to keptFields with the reason.",
							rs.name, field.Name, name, name)
						continue
					}
				}

				if field.Type.Kind() != reflect.String {
					// A credential the probe cannot write is a credential this
					// test cannot check — say so rather than pass vacuously.
					if _, kept := rs.keptFields[name]; credential && kept && slices.Contains(rs.keptNonString, name) {
						keptUnprobed[name] = true
					} else if credential {
						t.Errorf("%s.%s (json %q) is credential-shaped but a %s, which this probe cannot fill. "+
							"Extend probeValue/this loop to cover that kind before relying on this test.",
							rs.name, field.Name, name, field.Type.Kind())
					}
					continue
				}

				value := probeValue(rs.typ.Name(), name)
				probe.Field(i).SetString(value)
				probed[name] = true
				if !credential {
					aliveProbes[name] = value
				}
			}

			for _, name := range rs.keptNonString {
				if !keptUnprobed[name] {
					t.Errorf("%s: keptNonString names %q, which is no kept non-string field", rs.name, name)
				}
			}
			if credentialFields == 0 {
				t.Fatalf("%s: examined 0 credential-shaped fields. Either the struct lost them all "+
					"(then delete this entry) or credentialish/jsonName stopped matching (then this "+
					"test has been passing without looking at anything).", rs.name)
			}
			if len(aliveProbes) == 0 {
				t.Fatalf("%s: no non-credential string field to probe with, so an absent secret proves nothing.", rs.name)
			}

			encoded, err := json.Marshal(rs.respond(probe))
			if err != nil {
				t.Fatalf("marshal %s response: %v", rs.name, err)
			}
			body := string(encoded)

			// The body has to be live before absence means anything.
			alive := false
			for _, value := range aliveProbes {
				if strings.Contains(body, value) {
					alive = true
					break
				}
			}
			if !alive {
				t.Fatalf("%s: none of the %d non-credential probes reached the body %s — "+
					"the response shaping dropped everything, so this test cannot tell a stripped "+
					"secret from an empty response.", rs.name, len(aliveProbes), body)
			}

			for _, name := range rs.stripped {
				if !probed[name] {
					t.Errorf("%s: stripped names %q, but no string field marshals under that name. "+
						"The check below would pass without testing anything — fix the name or drop it.",
						rs.name, name)
					continue
				}
				value := probeValue(rs.typ.Name(), name)
				if strings.Contains(body, value) {
					t.Errorf("%s: the %q credential reached the response body. "+
						"GET responses on these routes are readable by every Viewer.\nbody: %s",
						rs.name, name, body)
				}
				// A stripped field's key must be dropped outright, not
				// published blank — which would read as "this storage has no
				// password set", or "this user has no two-factor keys" where
				// has_keys is there to say so truthfully. The body is already
				// in the message above when both fire; don't print it twice.
				if strings.Contains(body, `"`+name+`":`) {
					t.Errorf("%s: the %q key is still present in the response body; it should be "+
						"omitted entirely, not blanked.", rs.name, name)
				}
			}

			for name, reason := range rs.keptFields {
				if keptUnprobed[name] {
					continue
				}
				value := probeValue(rs.typ.Name(), name)
				if !strings.Contains(body, value) {
					t.Errorf("%s: %q was dropped from the response but is not a secret (%s). "+
						"Stripping it is noise and breaks the reader that needs it.\nbody: %s",
						rs.name, name, reason, body)
				}
			}
		})
		structsSeen++
	}

	if structsSeen == 0 {
		t.Fatal("readStructs() returned nothing — this test examined no struct at all")
	}
}

// parsePackageFiles parses every non-test .go file in this package: parseGoFiles
// over ".", which fails on an empty package, so the AST guards below cannot pass
// without looking at anything.
func parsePackageFiles(t *testing.T) (*token.FileSet, []*ast.File) {
	t.Helper()
	return parseGoFiles(t, ".")
}

// TestGuard_StorageConfigResponseHasOneConstructor keeps the credential
// stripping from being optional. Blanking inside newStorageConfigResponse only
// helps while that is the only way the response body gets built; a bare
// `storageConfigResponse{*cfg}` anywhere else reinstates the leak, and reads as
// perfectly ordinary Go.
func TestGuard_StorageConfigResponseHasOneConstructor(t *testing.T) {
	fset, files := parsePackageFiles(t)

	literals := 0
	for _, file := range files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				lit, ok := n.(*ast.CompositeLit)
				if !ok {
					return true
				}
				ident, ok := lit.Type.(*ast.Ident)
				if !ok || ident.Name != "storageConfigResponse" {
					return true
				}
				literals++
				if fn.Name.Name != "newStorageConfigResponse" {
					t.Errorf("%s: storageConfigResponse is built in %s, not in newStorageConfigResponse. "+
						"That construction site does not blank password/keyring — "+
						"build the body through the constructor.",
						fset.Position(lit.Pos()), fn.Name.Name)
				}
				return true
			})
		}
	}

	if literals == 0 {
		t.Fatal("found no storageConfigResponse composite literal at all — the constructor was renamed " +
			"or removed, and this guard has stopped watching anything")
	}
}

// TestGuard_AccessUserResponsesHaveOneConstructor is the same rule for the two
// user bodies. A composite literal of either response type outside its
// constructor would still leave keys out of the body, because the field that
// hides it belongs to the type, but it would hold the value and never set
// has_keys, so a user with keys would read as having none.
func TestGuard_AccessUserResponsesHaveOneConstructor(t *testing.T) {
	fset, files := parsePackageFiles(t)

	for _, body := range []struct{ literal, constructor string }{
		{"accessUserResponse", "accessUsersForRead"},
		{"accessUserDetailResponse", "accessUserDetailForRead"},
	} {
		literals := 0
		for _, file := range files {
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					lit, ok := n.(*ast.CompositeLit)
					if !ok {
						return true
					}
					ident, ok := lit.Type.(*ast.Ident)
					if !ok || ident.Name != body.literal {
						return true
					}
					literals++
					if fn.Name.Name != body.constructor {
						t.Errorf("%s: %s is built in %s, not in %s. That construction site does not "+
							"withhold the keys value or set has_keys — build the body through the constructor.",
							fset.Position(lit.Pos()), body.literal, fn.Name.Name, body.constructor)
					}
					return true
				})
			}
		}

		if literals == 0 {
			t.Fatalf("found no %s composite literal at all — the constructor was renamed or "+
				"removed, and this guard has stopped watching anything", body.literal)
		}
	}
}

// credentialRead ties a Proxmox client read that returns a credential to the
// function that must shape the result before it reaches the response writer.
type credentialRead struct {
	// clientCall is the *proxmox.Client method, by bare name.
	clientCall string
	// shaper is the function in this package that blanks the credential. Any
	// handler calling clientCall must call it too.
	shaper string
	// alsoShaper, when set, must be called as well (a second shaper the read needs).
	alsoShaper string
	// exempt are functions that call clientCall but hand none of the struct
	// back, mapped to why. Each entry must match a real call site: a stale
	// exemption is an unguarded handler wearing a permission slip.
	exempt map[string]string
}

// TestGuard_CredentialReadsAreShapedBeforeResponding pins the other half of the
// mistake the constructor guard cannot see. Blanking inside a shaper only helps
// while every handler that performs the read calls it, and a call is easy to
// drop — or never to add in a new handler — while the function around it still
// reads as ordinary Go. In particular, this is what stops GetConfig from going
// back to `return c.JSON(*cfg)`: that leaves newStorageConfigResponse intact
// but unused, which the constructor guard would happily accept.
func TestGuard_CredentialReadsAreShapedBeforeResponding(t *testing.T) {
	reads := []credentialRead{
		{clientCall: "GetSDNIPAMs", shaper: "sdnIPAMsForRead"},
		{clientCall: "GetSDNDNSPlugins", shaper: "sdnDNSForRead"},
		{clientCall: "GetAccessUsers", shaper: "accessUsersForRead"},
		{
			clientCall: "GetAccessUser", shaper: "accessUserDetailForRead",
			exempt: map[string]string{
				"userGroupsOf":  "returns only the user's groups to the self-credential guard; never the user, never keys",
				"UnlockUserTFA": "reads the user only to tell it exists; answers was_locked, never the user",
			},
		},
		{clientCall: "GetNodeSubscription", shaper: "nodeSubscriptionForRead"},
		{
			clientCall: "GetAccessDomains", shaper: "accessDomainsForRead",
			exempt: map[string]string{
				"guardRealmSyncReach": "reads the realm ids alone, to tell which a realm sync reaches; names at most two in its 409",
			},
		},
		{
			clientCall: "GetAccessDomainForEdit", shaper: "accessDomainViewOf",
			exempt: map[string]string{
				"UpdateDomain": "reads the realm to gate the write on it; never returns it, and the keys it holds stay in the request",
			},
		},
		{
			clientCall: "GetStorageConfig",
			shaper:     "newStorageConfigResponse",
			// The digest covers every section, so GetConfig also withholds it for a sibling's.
			alsoShaper: "withholdDigestWhenAnySectionMasks",
			exempt: map[string]string{
				"DeleteImportSource": "reads cfg.Type and cfg.Content to decide whether the storage is an import source; never returns cfg",
				"EnableImportContent": "reads cfg.Content to decide whether 'import' is already set, and echoes that one " +
					"non-credential field; never returns cfg",
			},
		},
	}

	fset, files := parsePackageFiles(t)

	callers := map[string]int{}
	exemptUsed := map[string]bool{}
	for _, file := range files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			called := map[string]bool{}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				switch f := call.Fun.(type) {
				case *ast.SelectorExpr:
					called[f.Sel.Name] = true
				case *ast.Ident:
					called[f.Name] = true
				}
				return true
			})
			for _, read := range reads {
				if !called[read.clientCall] {
					continue
				}
				callers[read.clientCall]++
				if _, ok := read.exempt[fn.Name.Name]; ok {
					exemptUsed[read.clientCall+"."+fn.Name.Name] = true
					continue
				}
				if read.alsoShaper != "" && !called[read.alsoShaper] {
					t.Errorf("%s: %s calls %s but never %s", fset.Position(fn.Pos()), fn.Name.Name,
						read.clientCall, read.alsoShaper)
				}
				if !called[read.shaper] {
					t.Errorf("%s: %s calls %s but never %s — the credential would reach the response, "+
						"which the route's view permission (view:storage, view:network or view:access) "+
						"makes readable by every Viewer. Shape it, or "+
						"add %s to this read's exempt map with the reason it returns nothing sensitive.",
						fset.Position(fn.Pos()), fn.Name.Name, read.clientCall, read.shaper, fn.Name.Name)
				}
			}
		}
	}

	for _, read := range reads {
		if callers[read.clientCall] == 0 {
			t.Fatalf("found no call to %s in this package — it was renamed or moved, and this guard "+
				"has stopped watching it", read.clientCall)
		}
		for name := range read.exempt {
			if !exemptUsed[read.clientCall+"."+name] {
				t.Errorf("%s is exempted from the %s check but no function of that name calls %s. "+
					"A stale exemption silently excuses whatever takes the name next — drop it.",
					name, read.shaper, read.clientCall)
			}
		}
	}
}
