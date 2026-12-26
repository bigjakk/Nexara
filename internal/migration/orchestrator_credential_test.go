package migration

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bigjakk/nexara/internal/castore"
	"github.com/bigjakk/nexara/internal/castore/castoretest"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/redact"
)

// Synthetic throughout. The token id is the house fixture, the secret is a
// made-up UUID, and the key is a throwaway 32-byte hex string.
const (
	credTestKey       = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	credTestTokenID   = "nexara@pve!api"
	credTestSecret    = "11111111-2222-3333-4444-555555555555"
	credTestSourceVM  = 100
	credTestSourceCT  = 200
	credTestNode      = "pve-01"
	credTestClusterFP = "AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99"
)

// --- a DBTX that answers GetCluster and nothing else ---

// stubDBTX answers the clusters read behind clientForCluster, being its own
// pgx.Row since that query returns one row, and the VMIDs kept for customers.
type stubDBTX struct {
	t       *testing.T
	cluster db.Cluster
	held    []db.ListHeldPortalVMIDsRow
	job     db.MigrationJob // what a stopping instance reads again
	// execs, when non-nil, records every write instead of rejecting it.
	execs *[]execCall
}

// execCall is one write the code under test performed.
type execCall struct {
	sql  string
	args []any
}

func (s stubDBTX) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	// Honour the context as pgx does, before recording: a real pool refuses a write on a cancelled
	// context, so a stub that accepted one could not catch the shutdown-path mistake of passing the
	// cancelled parent instead of cleanupCtxFor's context. This is the only test of migration's
	// cleanupCtxFor, for failJob and pollTaskStatus's ctx.Done() branch.
	if err := ctx.Err(); err != nil {
		return pgconn.CommandTag{}, err
	}
	// A test that has not opted into recording writes is asserting there are
	// none, so keep failing loudly for it.
	if s.execs == nil && strings.Contains(sql, "-- name: SetPortalMoveTargetVMID ") {
		return pgconn.CommandTag{}, nil // every cross-cluster job records it, handover or not
	}
	if s.execs == nil {
		s.t.Errorf("stubDBTX: unexpected Exec — this path should not write: %s", sql)
		return pgconn.CommandTag{}, errors.New("stubDBTX: Exec not expected")
	}
	*s.execs = append(*s.execs, execCall{sql: sql, args: args})
	return pgconn.CommandTag{}, nil
}

// arg returns the nth bind parameter of the first recorded write whose SQL
// contains needle, and fails the test if there was no such write — so an
// assertion can never quietly pass because the write never happened.
func findExecArg(t *testing.T, execs []execCall, needle string, n int) string {
	t.Helper()
	for _, e := range execs {
		if !strings.Contains(e.sql, needle) {
			continue
		}
		if n >= len(e.args) {
			t.Fatalf("write matching %q has %d args, wanted arg %d", needle, len(e.args), n)
		}
		got, ok := e.args[n].(string)
		if !ok {
			t.Fatalf("write matching %q arg %d is %T, not a string", needle, n, e.args[n])
		}
		return got
	}
	t.Fatalf("no write matching %q was performed — nothing was tested (saw %d writes)", needle, len(execs))
	return ""
}

func (s stubDBTX) Query(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
	if strings.Contains(sql, "-- name: ListHeldPortalVMIDs :many") {
		return &stubRows[db.ListHeldPortalVMIDsRow]{t: s.t, rows: s.held}, nil
	}
	s.t.Errorf("stubDBTX: unexpected Query: %s", sql)
	return nil, errors.New("stubDBTX: Query not expected")
}

func (s stubDBTX) QueryRow(_ context.Context, sql string, _ ...any) pgx.Row {
	s.t.Helper()
	if strings.Contains(sql, "-- name: GetMigrationJob ") {
		return structRow{t: s.t, v: s.job}
	}
	if !strings.Contains(sql, "FROM clusters") {
		s.t.Fatalf("stubDBTX: only the clusters read is faked, got: %s", sql)
	}
	return s
}

// Scan fills the caller's destinations from the one cluster this stub holds.
// The generated GetCluster scans the columns in struct-field order, so field i
// goes to dest[i]; a count mismatch means sqlc regenerated with a different
// column list and this fake is lying rather than failing.
func (s stubDBTX) Scan(dest ...any) error {
	s.t.Helper()
	v := reflect.ValueOf(s.cluster)
	if len(dest) != v.NumField() {
		s.t.Fatalf("GetCluster scanned %d columns but db.Cluster has %d fields — "+
			"this fake is out of step with sqlc", len(dest), v.NumField())
	}
	for i := range dest {
		reflect.ValueOf(dest[i]).Elem().Set(v.Field(i))
	}
	return nil
}

// newCredTestOrchestrator wires an Orchestrator whose only cluster is the one
// at serverURL, holding an encrypted credTestSecret; held are the VMIDs kept
// for a customer's container there.
func newCredTestOrchestrator(t *testing.T, serverURL string, execs *[]execCall, held ...int32) *Orchestrator {
	t.Helper()
	return newPinnedTestOrchestrator(t, serverURL, credTestClusterFP, execs, held...)
}

// newPinnedTestOrchestrator is newCredTestOrchestrator whose cluster is pinned to pin.
func newPinnedTestOrchestrator(t *testing.T, serverURL, pin string, execs *[]execCall, held ...int32) *Orchestrator {
	t.Helper()
	encrypted, err := crypto.Encrypt(credTestSecret, credTestKey)
	if err != nil {
		t.Fatalf("crypto.Encrypt: %v", err)
	}
	stub := stubDBTX{t: t, execs: execs, job: db.MigrationJob{Upid: "UPID:x", MigrationMode: ModeLive}, cluster: db.Cluster{
		ID:                   uuid.New(),
		Name:                 "cluster02",
		ApiUrl:               serverURL,
		TokenID:              credTestTokenID,
		TokenSecretEncrypted: encrypted,
		TlsFingerprint:       pin,
		IsActive:             true,
	}}
	for _, vmid := range held {
		stub.held = append(stub.held, db.ListHeldPortalVMIDsRow{Vmid: vmid})
	}
	return NewOrchestrator(
		db.New(stub),
		credTestKey,
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		nil,
	)
}

// Change 1: executeCrossCluster puts the target cluster's long-lived token in target-endpoint,
// and its error reaches failJob, which logs it and writes migration_jobs.error_message, a
// Viewer-level read. The fixture has Proxmox echo the token (not observed, but out of our
// control). Non-vacuity: the secret went out and came back, the error keeps its context and the
// upstream message, and REDACTED is present.
func TestExecuteCrossCluster_ScrubsTheTargetTokenFromTheFailure(t *testing.T) {
	bodies := []struct {
		name string
		make func(endpoint string) (int, string)
	}{
		{
			// The Proxmox validation-error envelope, which parseProxmoxError
			// flattens into "<field>: <msg>".
			name: "parameter rejection envelope",
			make: func(endpoint string) (int, string) {
				return http.StatusBadRequest, fmt.Sprintf(
					`{"errors":{"target-endpoint":"invalid format - %s"},"message":"Parameter verification failed."}`,
					endpoint)
			},
		},
		{
			// Anything that is not that envelope reaches APIError.Message as
			// the body's text, cleaned and scrubbed by the client.
			name: "raw body",
			make: func(endpoint string) (int, string) {
				return http.StatusInternalServerError,
					"500 Internal Server Error: could not connect using " + endpoint
			},
		},
	}

	guests := []struct {
		name   string
		vmType string
		vmid   int32
		path   string
		wrap   string
		config string // the config read the storage map is completed from
	}{
		{"QEMU", VMTypeQEMU, credTestSourceVM,
			"/api2/json/nodes/pve-01/qemu/100/remote_migrate",
			"remote migrate VM 100 on pve-01", `{"scsi0":"store01:vm-100-disk-0,size=32G"}`},
		{"LXC", VMTypeLXC, credTestSourceCT,
			"/api2/json/nodes/pve-01/lxc/200/remote_migrate",
			"remote migrate CT 200 on pve-01", `{"rootfs":"store01:subvol-200-disk-0,size=8G"}`},
	}

	for _, body := range bodies {
		for _, g := range guests {
			t.Run(body.name+"/"+g.name, func(t *testing.T) {
				var echoed bool

				mux := http.NewServeMux()
				mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
					t.Errorf("request went to an unexpected path %s — the fixture is wrong", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				})
				mux.HandleFunc(strings.TrimSuffix(g.path, "remote_migrate")+"config", func(w http.ResponseWriter, _ *http.Request) {
					_, _ = io.WriteString(w, `{"data":`+g.config+`}`)
				})
				mux.HandleFunc(g.path, func(w http.ResponseWriter, r *http.Request) {
					if err := r.ParseForm(); err != nil {
						t.Errorf("ParseForm: %v", err)
					}
					endpoint := r.PostFormValue("target-endpoint")
					if !strings.Contains(endpoint, credTestSecret) {
						t.Errorf("target-endpoint = %q — the credential never reached the wire, "+
							"so the scrub below is being tested against nothing", endpoint)
						return
					}
					echoed = true
					status, respBody := body.make(endpoint)
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(status)
					_, _ = io.WriteString(w, respBody)
				})
				srv := httptest.NewServer(mux)
				defer srv.Close()

				host := mustHostname(t, srv.URL)
				o := newCredTestOrchestrator(t, srv.URL, nil)
				srcClient, srcCluster, err := o.clientForCluster(context.Background(), uuid.New())
				if err != nil {
					t.Fatalf("clientForCluster: %v", err)
				}

				job := db.MigrationJob{
					SourceClusterID: uuid.New(),
					TargetClusterID: uuid.New(),
					SourceNode:      credTestNode,
					Vmid:            g.vmid,
					VmType:          g.vmType,
					MigrationType:   TypeCrossCluster,
					// Both are set so the auto-detect paths, which would need
					// more of the API faked, stay out of the way.
					NetworkMap: []byte(`{"vmbr0":"vmbr0"}`),
					StorageMap: []byte(`{}`),
					TargetVmid: 999,
				}

				mc := &migrationContext{job: job}
				_, err = o.executeCrossCluster(context.Background(), srcClient, srcCluster, job, mc)
				if err == nil {
					t.Fatal("executeCrossCluster succeeded; the fixture was supposed to reject the request")
				}
				if !echoed {
					t.Fatal("the upstream handler never echoed the endpoint back — nothing was tested")
				}

				// This is the exact string Execute hands to failJob.
				msg := err.Error()

				if strings.Contains(msg, credTestSecret) {
					t.Errorf("the token secret reached failJob: %s", msg)
				}
				if strings.Contains(msg, credTestTokenID+"="+credTestSecret) {
					t.Errorf("the full apitoken reached failJob: %s", msg)
				}
				if !strings.Contains(msg, redactedTokenSecret) {
					t.Errorf("no %s marker — the scrub did not run, the secret simply was not there: %s",
						redactedTokenSecret, msg)
				}
				// Survival. A scrub that returned "" passes every check above,
				// which is the defect this repo repeats most often.
				survives := []string{
					g.wrap,                  // the client's own context
					host,                    // the endpoint it was talking to
					"apitoken=PVEAPIToken=", // the echoed property string, minus the secret
					credTestTokenID,         // the token id half, deliberately kept
				}
				for _, want := range survives {
					if !strings.Contains(msg, want) {
						t.Errorf("the scrub ate %q; the failure is no longer diagnosable: %s", want, msg)
					}
				}
			})
		}
	}
}

// A remote migration needs target-storage and refuses the identity map, so each
// storage the guest's volumes are on goes as itself unless the job maps it, as
// Proxmox maps an unlisted one (pve-common map_id). The bridges come from the same
// one config read, whose other keys add no storage (shapes: Proxmox's GET …/config).
func TestExecuteCrossCluster_SendsEveryStorageTheGuestIsOn(t *testing.T) {
	t.Parallel()
	const (
		ct = `{"rootfs":"store01:subvol-200-disk-0,size=8G","mp0":"/srv/share,mp=/share",` +
			`"net0":"name=eth0,bridge=vmbr0,hwaddr=02:00:00:00:00:02,ip=dhcp,type=veth"}`
		vm = `{"scsi0":"store01:vm-100-disk-0,size=32G","scsi1":"store02:vm-100-disk-1,size=8G",` +
			`"ide2":"none,media=cdrom","unused0":"store03:vm-100-disk-2","net0":"virtio=02:00:00:00:00:01,bridge=vmbr0"}`
	)
	for _, tt := range []struct {
		name, vmType, config, storageMap string
		vmid                             int32
		want                             []string
	}{
		{"container, nothing mapped", VMTypeLXC, ct, `{}`, credTestSourceCT, []string{"store01:store01"}},
		{"VM, nothing mapped", VMTypeQEMU, vm, `{}`, credTestSourceVM,
			[]string{"store01:store01", "store02:store02", "store03:store03"}},
		{"VM, partly mapped", VMTypeQEMU, vm, `{"store02":"store04"}`, credTestSourceVM,
			[]string{"store01:store01", "store02:store04", "store03:store03"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			guest := "/api2/json/nodes/pve-01/" + tt.vmType + "/" + strconv.Itoa(int(tt.vmid))
			var mu sync.Mutex
			var configReads int
			var form url.Values
			mux := http.NewServeMux()
			mux.HandleFunc(guest+"/config", func(w http.ResponseWriter, _ *http.Request) {
				mu.Lock()
				configReads++
				mu.Unlock()
				_, _ = io.WriteString(w, `{"data":`+tt.config+`}`)
			})
			mux.HandleFunc(guest+"/remote_migrate", func(w http.ResponseWriter, r *http.Request) {
				_ = r.ParseForm()
				mu.Lock()
				form = r.PostForm
				mu.Unlock()
				_, _ = io.WriteString(w, `{"data":"UPID:pve-01:00001234:0001ABCD:65000000:qmigrate:100:nexara@pve!api:"}`)
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()
			execs := &[]execCall{}
			o := newCredTestOrchestrator(t, srv.URL, execs)
			srcClient, srcCluster, err := o.clientForCluster(context.Background(), uuid.New())
			if err != nil {
				t.Fatalf("clientForCluster: %v", err)
			}
			job := db.MigrationJob{SourceClusterID: uuid.New(), TargetClusterID: uuid.New(), SourceNode: credTestNode,
				Vmid: tt.vmid, VmType: tt.vmType, MigrationType: TypeCrossCluster, NetworkMap: []byte(`{}`),
				StorageMap: []byte(tt.storageMap), TargetVmid: 999}

			if _, err := o.executeCrossCluster(context.Background(), srcClient, srcCluster, job,
				&migrationContext{job: job}); err != nil {
				t.Fatalf("executeCrossCluster: %v", err)
			}
			mu.Lock()
			defer mu.Unlock()
			// The VMID a handover's move looks for is the one sent.
			sent := slices.IndexFunc(*execs, func(e execCall) bool { return strings.Contains(e.sql, "SetPortalMoveTargetVMID") })
			if sent < 0 || !slices.Contains((*execs)[sent].args, any(int32(999))) {
				t.Errorf("recorded %v, want the target VMID 999", *execs)
			}
			got := strings.Split(form.Get("target-storage"), ",")
			slices.Sort(got)
			if !slices.Equal(got, tt.want) || form.Get("target-bridge") != "vmbr0:vmbr0" || configReads != 1 {
				t.Errorf("sent target-storage %q and target-bridge %q after %d config reads; want %q, vmbr0:vmbr0 and one",
					got, form.Get("target-bridge"), configReads, tt.want)
			}
		})
	}
}

// A migrated guest never takes a VMID kept for a customer's container on the target cluster, whether
// the job names it, Nexara picks one, or neither knows and Proxmox would reuse the source's.
func TestExecuteCrossCluster_LeavesAHeldVMID(t *testing.T) {
	t.Parallel()
	const inUse = `{"data":[{"type":"lxc","vmid":101,"node":"pve-02"}]}` // the target cluster's one guest
	for _, tt := range []struct {
		name    string
		target  int32
		guests  string // the target cluster's listing, "" to refuse it
		wantErr bool
		sent    string
	}{
		{"the job names it", credTestSourceVM, inUse, true, ""},
		{"the job names another", 999, inUse, false, "999"},
		{"the next free one is picked", 0, inUse, false, "102"},
		{"the target cluster's guests are unreadable", 0, "", true, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			sent := ""
			mux := http.NewServeMux()
			mux.HandleFunc("/api2/json/cluster/resources", func(w http.ResponseWriter, _ *http.Request) {
				if tt.guests == "" {
					w.WriteHeader(http.StatusInternalServerError)
				}
				_, _ = io.WriteString(w, tt.guests)
			})
			mux.HandleFunc("/api2/json/nodes/pve-01/qemu/100/config", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, `{"data":{"scsi0":"store01:vm-100-disk-0,size=32G"}}`)
			})
			mux.HandleFunc("/api2/json/nodes/pve-01/qemu/100/remote_migrate", func(w http.ResponseWriter, r *http.Request) {
				_ = r.ParseForm()
				mu.Lock()
				sent = r.PostForm.Get("target-vmid")
				mu.Unlock()
				_, _ = io.WriteString(w, `{"data":"UPID:pve-01:00001234:0001ABCD:65000000:qmigrate:100:nexara@pve!api:"}`)
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()
			o := newCredTestOrchestrator(t, srv.URL, nil, credTestSourceVM)
			srcClient, srcCluster, err := o.clientForCluster(context.Background(), uuid.New())
			if err != nil {
				t.Fatalf("clientForCluster: %v", err)
			}
			job := db.MigrationJob{SourceClusterID: uuid.New(), TargetClusterID: uuid.New(), SourceNode: credTestNode,
				Vmid: credTestSourceVM, VmType: VMTypeQEMU, MigrationType: TypeCrossCluster,
				NetworkMap: []byte(`{"vmbr0":"vmbr0"}`), StorageMap: []byte(`{}`), TargetVmid: tt.target}

			_, err = o.executeCrossCluster(context.Background(), srcClient, srcCluster, job, &migrationContext{job: job})
			mu.Lock()
			defer mu.Unlock()
			// Everyone who may see the job reads why: not that the VMID is a customer's.
			if refused := err != nil && err.Error() == "VMID 100 is reserved. Choose another."; refused != tt.wantErr || sent != tt.sent {
				t.Errorf("sent target-vmid %q, error %v; want %q, refused %v", sent, err, tt.sent, tt.wantErr)
			}
		})
	}
}

func mustHostname(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		t.Fatalf("parse %q: %v", raw, err)
	}
	return u.Hostname()
}

// The empty-needle case is the classic vacuous input: strings.ReplaceAll with
// "" splices the replacement in at every position. These pin the boundaries of
// scrubEndpointSecret directly, since the end-to-end test above can only reach
// the well-formed one.
func TestScrubEndpointSecret(t *testing.T) {
	tests := []struct {
		name     string
		in       string
		apiToken string
		want     string
	}{
		{
			name:     "removes the secret half and keeps the rest",
			in:       "remote migrate VM 100 on pve-01: proxmox API error 400: target-endpoint: invalid format - apitoken=PVEAPIToken=nexara@pve!api=" + credTestSecret + ",host=pve-01.example.com",
			apiToken: credTestTokenID + "=" + credTestSecret,
			want:     "remote migrate VM 100 on pve-01: proxmox API error 400: target-endpoint: invalid format - apitoken=PVEAPIToken=nexara@pve!api=REDACTED,host=pve-01.example.com",
		},
		{
			name:     "an empty token leaves the message byte for byte",
			in:       "remote migrate VM 100 on pve-01: connection refused",
			apiToken: "",
			want:     "remote migrate VM 100 on pve-01: connection refused",
		},
		{
			name:     "a token id with no secret leaves the message byte for byte",
			in:       "remote migrate VM 100 on pve-01: connection refused",
			apiToken: credTestTokenID + "=",
			want:     "remote migrate VM 100 on pve-01: connection refused",
		},
		{
			name:     "a token with no separator is treated as secret in full",
			in:       "remote migrate VM 100 on pve-01: rejected bare-secret-value",
			apiToken: "bare-secret-value",
			want:     "remote migrate VM 100 on pve-01: rejected REDACTED",
		},
		{
			name:     "a message that never held the secret is untouched",
			in:       "remote migrate VM 100 on pve-01: connection refused",
			apiToken: credTestTokenID + "=" + credTestSecret,
			want:     "remote migrate VM 100 on pve-01: connection refused",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := scrubEndpointSecret(errors.New(tt.in), tt.apiToken)
			if got.Error() != tt.want {
				t.Errorf("scrubEndpointSecret() = %q, want %q", got.Error(), tt.want)
			}
		})
	}

	if scrubEndpointSecret(nil, credTestTokenID+"="+credTestSecret) != nil {
		t.Error("scrubEndpointSecret(nil, ...) should stay nil")
	}
}

// Unwrap is kept so a sentinel check still sees through the scrub. Without it
// a caller reaching for proxmox.ErrForbidden would silently stop matching.
func TestScrubEndpointSecretKeepsTheErrorChain(t *testing.T) {
	inner := fmt.Errorf("%w: token %s rejected", proxmox.ErrForbidden, credTestSecret)
	got := scrubEndpointSecret(inner, credTestTokenID+"="+credTestSecret)

	if strings.Contains(got.Error(), credTestSecret) {
		t.Errorf("the secret survived: %s", got.Error())
	}
	if !errors.Is(got, proxmox.ErrForbidden) {
		t.Error("errors.Is no longer reaches ErrForbidden through the scrub")
	}
}

// L1: when Proxmox accepts the remote_migrate and the worker dies later, pollTaskStatus writes
// PVE's die message to migration_jobs.error_message and task_history.exit_status, both
// Viewer-readable, so the scrub armed by executeCrossCluster must reach it. Each sink is checked
// for survival and absence. Not covered, knowingly: the o.logger.Error line beside them (no HTTP
// route serves the application log).
func TestPollTaskStatus_ScrubsTheTargetTokenFromTheWorkerFailure(t *testing.T) {
	const (
		node = credTestNode
		upid = "UPID:pve-01:00001234:00000000:68000000:qmigrate:100:root@pam:"
	)
	// What PVE's worker would say if it echoed the endpoint it was handed, which the exit text's
	// redaction masks, then the secret bare, which only the armed scrub can know.
	dieMessage := "migration aborted (duration 00:00:03): error - target endpoint " +
		"apitoken=PVEAPIToken=" + credTestTokenID + "=" + credTestSecret + " refused, key " + credTestSecret

	var polled bool
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("request went to an unexpected path %s — the fixture is wrong", r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("/api2/json/nodes/"+node+"/tasks/"+upid+"/status",
		func(w http.ResponseWriter, _ *http.Request) {
			polled = true
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
				"status": "stopped", "exitstatus": dieMessage,
				"type": "qmigrate", "upid": upid, "node": node,
			}})
		})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	var execs []execCall
	o := newCredTestOrchestrator(t, srv.URL, &execs)
	client, _, err := o.clientForCluster(context.Background(), uuid.New())
	if err != nil {
		t.Fatalf("clientForCluster: %v", err)
	}

	// Armed the way executeCrossCluster arms it, from the same token string.
	mc := &migrationContext{job: db.MigrationJob{
		SourceClusterID: uuid.New(), Vmid: credTestSourceVM, VmType: VMTypeQEMU,
		MigrationType: TypeCrossCluster,
	}}
	mc.armEndpointScrubber(credTestTokenID + "=" + credTestSecret)

	o.pollTaskStatus(context.Background(), client, node, upid, uuid.New(), mc)

	if !polled {
		t.Fatal("the task-status handler never ran — nothing was tested")
	}
	if !strings.Contains(dieMessage, credTestSecret) {
		t.Fatal("the fixture die-message does not contain the secret — nothing was tested")
	}

	// CompleteMigrationJob binds (id, status, completed_at, error_message).
	// ReconcileTaskHistory binds (upid, status, exit_status, finished_at).
	for _, sink := range []struct {
		name     string
		needle   string
		arg      int
		survives string
	}{
		{"migration_jobs.error_message", "UPDATE migration_jobs", 3, "Task exit status: migration aborted"},
		{"task_history.exit_status", "UPDATE task_history", 2, "migration aborted"},
	} {
		t.Run(sink.name, func(t *testing.T) {
			got := findExecArg(t, execs, sink.needle, sink.arg)
			if strings.Contains(got, credTestSecret) {
				t.Errorf("the token secret was written to %s: %s", sink.name, got)
			}
			if !strings.Contains(got, redactedTokenSecret) {
				t.Errorf("no %s marker in %s — the scrub did not run: %s",
					redactedTokenSecret, sink.name, got)
			}
			if !strings.Contains(got, redact.Set) {
				t.Errorf("no %s in %s — the exit text was not redacted: %s", redact.Set, sink.name, got)
			}
			// Survival: a scrubber that returned "" would pass both checks
			// above while destroying the operator's only clue.
			if !strings.Contains(got, sink.survives) {
				t.Errorf("the scrub ate %q from %s: %s", sink.survives, sink.name, got)
			}
		})
	}
}

// The other half of L1: pollTaskStatus can only scrub what executeCrossCluster
// armed. This pins the wiring between them, which is invisible to both of the
// tests above — one arms the context by hand, the other never reaches the
// async path.
func TestExecuteCrossCluster_ArmsTheContextScrubber(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, "nope")
	}))
	defer srv.Close()

	o := newCredTestOrchestrator(t, srv.URL, nil)
	srcClient, srcCluster, err := o.clientForCluster(context.Background(), uuid.New())
	if err != nil {
		t.Fatalf("clientForCluster: %v", err)
	}

	mc := &migrationContext{}
	if got := mc.scrub("secret " + credTestSecret); got != "secret "+credTestSecret {
		t.Fatalf("an unarmed context should pass text through, got %q", got)
	}

	_, _ = o.executeCrossCluster(context.Background(), srcClient, srcCluster, db.MigrationJob{
		SourceClusterID: uuid.New(), TargetClusterID: uuid.New(),
		SourceNode: credTestNode, Vmid: credTestSourceVM, VmType: VMTypeQEMU,
		MigrationType: TypeCrossCluster,
		NetworkMap:    []byte(`{"vmbr0":"vmbr0"}`), StorageMap: []byte(`{}`),
		TargetVmid: 999,
	}, mc)

	got := mc.scrub("worker died: " + credTestSecret + " refused")
	if strings.Contains(got, credTestSecret) {
		t.Errorf("executeCrossCluster did not arm the scrubber; the async sinks are unprotected: %s", got)
	}
	if !strings.Contains(got, "worker died:") || !strings.Contains(got, "refused") {
		t.Errorf("the armed scrubber ate the surrounding text: %s", got)
	}
}

// armEndpointScrubber leaves the context unarmed when there is no secret to
// hide, so that mc.scrubber != nil keeps meaning "this job has a credential in
// play". Without this the guard is unkillable: installing a do-nothing closure
// behaves identically at every call site, so only the nil-ness distinguishes
// them.
func TestArmEndpointScrubberLeavesASecretlessTokenUnarmed(t *testing.T) {
	for _, apiToken := range []string{"", credTestTokenID + "="} {
		t.Run("token "+strconv.Quote(apiToken), func(t *testing.T) {
			mc := &migrationContext{}
			mc.armEndpointScrubber(apiToken)
			if mc.scrubber != nil {
				t.Errorf("armed a scrubber for %q, which has no secret to hide", apiToken)
			}
		})
	}

	// And the positive control, so the assertion above is not passing because
	// arming never works.
	mc := &migrationContext{}
	mc.armEndpointScrubber(credTestTokenID + "=" + credTestSecret)
	if mc.scrubber == nil {
		t.Fatal("a real token did not arm the scrubber")
	}
}

// TestFailJob_ScrubsAnArmedContextsCredential drives failJob directly with an armed context and
// unscrubbed text: executeCrossCluster scrubs at its exit, so failJob's own scrub survived every
// mutation. It closes the next early `return "", err` between arming and that exit, whose raw
// text failJob would write to the job row, the audit details and the log.
func TestFailJob_ScrubsAnArmedContextsCredential(t *testing.T) {
	var execs []execCall
	o := newCredTestOrchestrator(t, "http://127.0.0.1:1", &execs)

	// userID stays zero so failJob skips the audit insert: this test is about
	// the job row, and auditLog's own scrubbing rides on the same errMsg.
	mc := &migrationContext{job: db.MigrationJob{Vmid: credTestSourceVM, VmType: VMTypeQEMU}}
	mc.armEndpointScrubber(credTestTokenID + "=" + credTestSecret)

	raw := "remote migrate failed: apitoken=PVEAPIToken=" +
		credTestTokenID + "=" + credTestSecret + ",host=pve-01.example.com"
	if !strings.Contains(raw, credTestSecret) {
		t.Fatal("the fixture does not carry the secret, so this test would pass against anything")
	}

	o.failJob(context.Background(), uuid.New(), raw, mc)

	got := findExecArg(t, execs, "UPDATE migration_jobs", 3)
	if strings.Contains(got, credTestSecret) {
		t.Errorf("failJob wrote the token secret to migration_jobs.error_message: %q", got)
	}
	// Survival, without which a scrub returning "" would pass the line above.
	if !strings.Contains(got, "remote migrate failed") {
		t.Errorf("error_message = %q, want the failure text to survive the scrub", got)
	}
	if !strings.Contains(got, credTestTokenID) {
		t.Errorf("error_message = %q, want the token ID to survive; only the secret half is scrubbed", got)
	}
}

// A cross-cluster job Proxmox refused, or that never got as far as asking, cannot be running: the
// handover's pending move is dropped at once, before the job reads failed. A lost answer may
// have started it, and a stopping Nexara leaves a started one running, so there the move stays
// for internal/portalmove.
func TestFailedCrossClusterJob_DropsTheMoveOnlyWhenNothingStarted(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		answer http.HandlerFunc // nil: never asked
		stop   bool             // Nexara stops once the job has started
		drops  bool
		text   string
	}{
		"refused":               {answer: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }, drops: true},
		"answer lost":           {answer: func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }},
		"never asked":           {drops: true, text: "no answer"},
		"started, then stopped": {answer: func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"data":"UPID:x"}`) }, stop: true, text: "The guest may have moved all the same"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			mux := http.NewServeMux()
			mux.HandleFunc("/api2/json/nodes/pve-01/qemu/100/config", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, `{"data":{"scsi0":"store01:vm-100-disk-0,size=32G"}}`)
			})
			if tt.answer != nil {
				mux.HandleFunc("/api2/json/nodes/pve-01/qemu/100/remote_migrate", tt.answer)
			}
			srv := httptest.NewServer(mux)
			defer srv.Close()
			execs := &[]execCall{}
			o := newCredTestOrchestrator(t, srv.URL, execs)
			job := db.MigrationJob{ID: uuid.New(), SourceClusterID: uuid.New(), TargetClusterID: uuid.New(), SourceNode: credTestNode, Vmid: credTestSourceVM,
				VmType: VMTypeQEMU, MigrationType: TypeCrossCluster, NetworkMap: []byte(`{}`), StorageMap: []byte(`{}`), TargetVmid: 999}
			mc := &migrationContext{job: job}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.answer == nil {
				o.failJob(ctx, job.ID, "source cluster client: no answer", mc)
			} else {
				client, cluster, err := o.clientForCluster(ctx, job.SourceClusterID)
				if err != nil {
					t.Fatal(err)
				}
				upid, err := o.executeCrossCluster(ctx, client, cluster, job, mc)
				if (err == nil) != tt.stop {
					t.Fatalf("executeCrossCluster: %q, %v", upid, err)
				}
				if tt.stop {
					cancel()
					o.pollTaskStatus(ctx, client, credTestNode, upid, job.ID, mc)
				} else {
					o.failJob(ctx, job.ID, err.Error(), mc)
				}
			}
			at := func(q string) int {
				return slices.IndexFunc(*execs, func(e execCall) bool { return strings.Contains(e.sql, q) })
			}
			dropped, failed := at("DropPortalMoveOfJob"), at("CompleteMigrationJob")
			if failed < 0 || (dropped >= 0) != tt.drops || dropped > failed {
				t.Fatalf("dropped at %d, failed at %d; want dropped %v, before the job fails", dropped, failed, tt.drops)
			}
			if got := fmt.Sprint((*execs)[failed].args...); !strings.Contains(got, tt.text) {
				t.Errorf("the job's error is %q, want it to say %q", got, tt.text)
			}
		})
	}
}

// The source node connects to the target cluster itself and knows no CA imported into Nexara, so a
// target that is not pinned goes with the fingerprint Nexara verified. Not parallel: the trusted
// CAs are the process's.
func TestExecuteCrossCluster_GivesProxmoxAVerifiedFingerprint(t *testing.T) {
	t.Cleanup(func() { castore.Set(nil) })
	root := castoretest.New(t, "root01", nil, time.Hour)
	leaf := castoretest.New(t, "pve-02", root, time.Hour, "127.0.0.9")
	ln, err := net.Listen("tcp", "127.0.0.9:8006") // the port Proxmox connects to, whatever the API URL says
	if err != nil {
		t.Skipf("127.0.0.9:8006 is taken: %v", err)
	}
	target := httptest.NewUnstartedServer(http.NotFoundHandler())
	target.Listener, target.TLS = ln, leaf.Server()
	target.StartTLS()
	defer target.Close()
	endpoints := make(chan string, 1)
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if e := r.PostForm.Get("target-endpoint"); e != "" {
			endpoints <- e
		}
		_, _ = io.WriteString(w, `{"data":{}}`)
	}))
	defer source.Close()
	srcClient, srcCluster, err := newCredTestOrchestrator(t, source.URL, &[]execCall{}).clientForCluster(context.Background(), uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	o := newPinnedTestOrchestrator(t, "https://127.0.0.9", "", &[]execCall{})
	job := db.MigrationJob{SourceClusterID: uuid.New(), TargetClusterID: uuid.New(), SourceNode: credTestNode,
		Vmid: credTestSourceVM, VmType: VMTypeQEMU, MigrationType: TypeCrossCluster, NetworkMap: []byte(`{}`), StorageMap: []byte(`{}`), TargetVmid: 999}
	for _, tt := range []struct {
		name    string
		trusted *castoretest.CA
		want    string
	}{
		{"its CA is imported", root, "fingerprint=" + castore.Fingerprint(leaf.Cert)},
		{"another CA is", castoretest.New(t, "root02", nil, time.Hour), ""},
	} {
		castore.Set([]*x509.Certificate{tt.trusted.Cert})
		_, err := o.executeCrossCluster(context.Background(), srcClient, srcCluster, job, &migrationContext{job: job})
		select {
		case got := <-endpoints:
			if !strings.Contains(got, tt.want) || strings.Contains(got, "fingerprint=") != (tt.want != "") {
				t.Errorf("%s: target-endpoint = %q, want the fingerprint %q", tt.name, got, tt.want)
			}
		default:
			t.Errorf("%s: nothing was sent to the source node: %v", tt.name, err)
		}
	}
}
