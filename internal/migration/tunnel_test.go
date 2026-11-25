package migration

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// A source on 9.2.33 or later refuses an older node where the migration lands:
// the target cluster's node at its API address, else, when that cannot be told,
// any node only if every one of known version is older. Such a source, and no
// other, also has allow-new-uid.
func TestRemoteTunnelRefusal(t *testing.T) {
	t.Parallel()
	src, tgt := uuid.New(), uuid.New()
	node := func(name, address, version string) db.Node {
		n := db.Node{Name: name, Address: address}
		if version != "" {
			n.PveVersion = "pve-manager/" + version + "/0123abcd"
		}
		return n
	}
	const atEndpoint, elsewhere = "https://192.0.2.12:8006", "https://192.0.2.20:8006"
	for _, tt := range []struct {
		name, source, apiURL string
		targets              []db.Node
		want                 string
		wantNewUID           bool
	}{
		{"endpoint node older", "9.3.1", atEndpoint,
			[]db.Node{node("pve-02", "192.0.2.12", "9.2.32"), node("pve-03", "192.0.2.13", "9.3.1")},
			"pve-02, the target cluster's node at its API address, where the migration lands, runs Proxmox VE " +
				"9.2.32, and a remote migration from pve-01, on 9.3.1, needs 9.2.33 or later there", true},
		{"endpoint node upgraded", "9.3.1", atEndpoint,
			[]db.Node{node("pve-02", "192.0.2.12", "9.2.33"), node("pve-03", "192.0.2.13", "9.2.30")}, "", true},
		{"older source", "9.2.32", atEndpoint, []db.Node{node("pve-02", "192.0.2.12", "9.2.32")}, "", false},
		{"no node at the address, every one older", "9.3.1", elsewhere,
			[]db.Node{node("pve-02", "192.0.2.12", "9.2.32"), node("pve-03", "192.0.2.13", "9.2.30")},
			"pve-02, the newest node of the target cluster, runs Proxmox VE 9.2.32", true},
		{"no node at the address, one upgraded", "9.3.1", elsewhere,
			[]db.Node{node("pve-02", "192.0.2.12", "9.2.32"), node("pve-03", "192.0.2.13", "9.3.1")}, "", true},
		{"endpoint version not read", "9.3.1", atEndpoint,
			[]db.Node{node("pve-02", "192.0.2.12", ""), node("pve-03", "192.0.2.13", "9.2.30")},
			"pve-03, the newest node of the target cluster, runs Proxmox VE 9.2.30", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			q := db.New(&jobDB{t: t, apiURL: tt.apiURL, nodes: map[uuid.UUID][]db.Node{
				src: {node("pve-01", "192.0.2.11", tt.source)}, tgt: tt.targets}})
			got := CheckRemoteTunnel(context.Background(), q, src, "pve-01", tgt)
			if (tt.want == "") != (got.Refusal == "") || !strings.Contains(got.Refusal, tt.want) ||
				got.SourceHasNewUID != tt.wantNewUID {
				t.Errorf("CheckRemoteTunnel = %+v, want a refusal containing %q and allow-new-uid %v",
					got, tt.want, tt.wantNewUID)
			}
		})
	}
}

// Execute refuses such a job before it builds a client: the job fails with the
// reason, and GetCluster, which jobDB fails the test for, is never asked.
func TestExecute_RefusesARemoteTunnelBeforeAnyClient(t *testing.T) {
	t.Parallel()
	src, tgt := uuid.New(), uuid.New()
	job := db.MigrationJob{ID: uuid.New(), SourceClusterID: src, TargetClusterID: tgt, SourceNode: "pve-01",
		TargetNode: "pve-02", Vmid: 100, VmType: VMTypeQEMU, MigrationType: TypeCrossCluster, MigrationMode: ModeLive}
	d := &jobDB{t: t, job: job, members: map[uuid.UUID][]string{src: {"pve-01"}, tgt: {"pve-02"}},
		apiURL: "https://192.0.2.12:8006", nodes: map[uuid.UUID][]db.Node{
			src: {{Name: "pve-01", PveVersion: "pve-manager/9.3.1/0123abcd"}},
			tgt: {{Name: "pve-02", Address: "192.0.2.12", PveVersion: "pve-manager/9.2.32/0123abcd"}}}}
	o := NewOrchestrator(db.New(d), "", slog.New(slog.DiscardHandler), nil)

	o.Execute(context.Background(), job.ID, uuid.New(), ExecuteOptions{AllowNewUID: true})

	done := d.execs["CompleteMigrationJob"]
	failed := slices.Contains(done, any(StatusFailed)) && slices.ContainsFunc(done, func(a any) bool {
		msg, _ := a.(string)
		return strings.HasPrefix(msg, "pve-02, the target cluster's node at its API address")
	})
	if !failed {
		t.Errorf("CompleteMigrationJob(%v), want the job failed with the tunnel's reason", done)
	}
}

// A job started with allow_new_uid, from a source that has it, sends it.
func TestExecuteCrossCluster_SendsAllowNewUID(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var sent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		mu.Lock()
		sent = r.PostForm.Get("allow-new-uid")
		mu.Unlock()
		_, _ = io.WriteString(w, `{"data":"UPID:pve-01:00001234:0001ABCD:65000000:qmigrate:100:nexara@pve!api:"}`)
	}))
	defer srv.Close()
	o := newCredTestOrchestrator(t, srv.URL, nil)
	srcClient, srcCluster, err := o.clientForCluster(context.Background(), uuid.New())
	if err != nil {
		t.Fatalf("clientForCluster: %v", err)
	}
	job := db.MigrationJob{SourceClusterID: uuid.New(), TargetClusterID: uuid.New(), SourceNode: credTestNode,
		Vmid: credTestSourceVM, VmType: VMTypeQEMU, MigrationType: TypeCrossCluster,
		NetworkMap: []byte(`{"vmbr0":"vmbr0"}`), StorageMap: []byte(`{}`), TargetVmid: 999}

	if _, err := o.executeCrossCluster(context.Background(), srcClient, srcCluster, job,
		&migrationContext{job: job, allowNewUID: true}); err != nil {
		t.Fatalf("executeCrossCluster: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if sent != "1" {
		t.Errorf("allow-new-uid = %q, want 1", sent)
	}
}
