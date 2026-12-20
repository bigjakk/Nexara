package rolling

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// A job's migrations send with-local-disks as its option says, so a running
// VM's local disks move with it, as in Proxmox's bulk migrate. The restore is
// the path here; the drain builds its request through the same migrateParams.
func TestRestore_SendsWithLocalDisksAsTheJobSays(t *testing.T) {
	t.Parallel()
	const upid = "UPID:pve-02:00001234:00000000:68000000:qmigrate:101:nexara@pve!api:"
	for _, tt := range []struct {
		name string
		on   bool
		want string
	}{
		{"on", true, "online=1&target=pve-01&with-local-disks=1"},
		{"off", false, "online=1&target=pve-01"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var forms []string
			d := &memberDB{t: t, jobStatus: "running", audits: true, accept: map[string]int64{"SetNodeRestoreStarted": 1}}
			o, client, _ := engineOn(t, d, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api2/json/nodes":
					_, _ = w.Write([]byte(`{"data":[{"node":"pve-01","status":"online"},{"node":"pve-02","status":"online"}]}`))
				case "/api2/json/nodes/pve-02/qemu":
					_, _ = w.Write([]byte(`{"data":[{"vmid":101,"status":"running"}]}`))
				case "/api2/json/nodes/pve-02/qemu/101/migrate":
					_ = r.ParseForm()
					mu.Lock()
					forms = append(forms, r.PostForm.Encode())
					mu.Unlock()
					_, _ = w.Write([]byte(`{"data":"` + upid + `"}`))
				default:
					http.Error(w, "refused", http.StatusInternalServerError)
				}
			})
			// Stops at once after the migration is recorded, as in TestRestore_RecordsTheMigrationItStarts.
			shutdown, cancel := context.WithCancel(context.Background())
			cancel()
			o.shutdownCtx = shutdown
			job := db.RollingUpdateJob{ID: uuid.New(), Status: "running", AutoRestoreGuests: true, WithLocalDisks: tt.on}
			node := db.RollingUpdateNode{ID: uuid.New(), JobID: job.ID, NodeName: "pve-01", Step: "health_check",
				GuestsJson: []byte(`[{"vmid":101,"type":"qemu"}]`), StoppedPassthroughJson: []byte(`[]`)}

			o.advanceHealthCheck(context.Background(), client, job, node)

			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(forms, []string{tt.want}) {
				t.Errorf("sent %q, want [%q]", forms, tt.want)
			}
		})
	}
}

// With local disk migration off, the pre-flight names each running VM on the
// nodes to drain that has local disks, and no other: not one HA manages, as
// HA's migrate copies its disks regardless, unless a disarm in ignore mode has
// HA manage none.
func TestAnalyzeLocalDisks_NamesEachRunningVMWithLocalDisks(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, haStatus string
		want           []int
	}{
		{"HA armed", `{"data":[{"id":"fencing","type":"fencing","armed-state":"armed"}]}`, []int{101}},
		{"HA disarmed to ignore", `{"data":[{"id":"fencing","type":"fencing","armed-state":"disarmed","resource_mode":"ignore"}]}`,
			[]int{101, 104}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			analyzeLocalDisks(t, tt.haStatus, tt.want)
		})
	}
}

func analyzeLocalDisks(t *testing.T, haStatus string, want []int) {
	t.Helper()
	localDisk := func(vmid string) string {
		return `{"data":{"running":1,"local_disks":[{"volid":"store01:vm-` + vmid + `-disk-0","cdrom":0,"is_unused":0}]}}`
	}
	_, client, _ := engineOn(t, &memberDB{t: t}, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api2/json/cluster/ha/status/current":
			_, _ = w.Write([]byte(haStatus))
		case "/api2/json/cluster/ha/resources":
			_, _ = w.Write([]byte(`{"data":[{"sid":"vm:104","type":"vm","state":"started"}]}`))
		case "/api2/json/nodes/pve-01/qemu":
			_, _ = w.Write([]byte(`{"data":[{"vmid":101,"name":"linux01","status":"running"},` +
				`{"vmid":102,"name":"linux02","status":"running"},{"vmid":103,"name":"linux03","status":"stopped"},` +
				`{"vmid":104,"name":"linux04","status":"running"}]}`))
		case "/api2/json/nodes/pve-01/qemu/101/migrate":
			_, _ = w.Write([]byte(localDisk("101")))
		case "/api2/json/nodes/pve-01/qemu/104/migrate":
			_, _ = w.Write([]byte(localDisk("104")))
		case "/api2/json/nodes/pve-01/qemu/102/migrate":
			_, _ = w.Write([]byte(`{"data":{"running":1,"local_disks":[]}}`))
		default:
			http.Error(w, "refused", http.StatusInternalServerError)
		}
	})

	got := AnalyzeLocalDisks(context.Background(), client, []string{"pve-01"})
	var vmids []int
	for _, c := range got {
		if c.Node == "pve-01" && c.Severity == "warning" {
			vmids = append(vmids, c.VMID)
		}
	}
	if slices.Sort(vmids); !slices.Equal(vmids, want) || len(got) != len(want) {
		t.Errorf("conflicts = %+v, want a warning on pve-01 for each of %v", got, want)
	}
}
