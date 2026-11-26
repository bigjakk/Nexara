package pbstie

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// Whether a snapshot is this cluster's: its datastore and namespace must be read
// by a pbs storage the server is tied to or nothing contradicts; a storage reads
// its own namespace alone. The tie rules themselves are handlers.TestRestoreStorage's.
func TestClusterReadsDatastore(t *testing.T) {
	t.Parallel()
	here, there := uuid.New(), uuid.New()
	server := db.PbsServer{ID: uuid.New(), Name: "pbs01", ApiUrl: "https://pbs01.example.com:8007"}
	pbs02 := db.PbsServer{ID: uuid.New(), Name: "pbs02", ApiUrl: "https://pbs02.example.com:8007"}
	cfg := func(srv, datastore, namespace string, port int) proxmox.StorageConfig {
		return proxmox.StorageConfig{Storage: "store01", Type: "pbs", Server: srv, Datastore: datastore,
			Namespace: namespace, Port: proxmox.FlexInt(port)}
	}
	tests := []struct {
		name     string
		cfg      proxmox.StorageConfig
		want     bool
		attached uuid.UUID // the server's cluster; zero for a standalone one
		ns       string    // the snapshot's namespace; "" the root
	}{
		{"tied by address", cfg("pbs01.example.com", "datastore01", "", 0), true, uuid.Nil, ""},
		{"another datastore", cfg("pbs01.example.com", "datastore02", "", 0), false, uuid.Nil, ""},
		{"a namespace that is not the snapshot's", cfg("pbs01.example.com", "datastore01", "tenant", 0), false, uuid.Nil, ""},
		{"the snapshot's namespace", cfg("pbs01.example.com", "datastore01", "ns01", 0), true, uuid.Nil, "ns01"},
		{"the root, for a namespaced snapshot", cfg("pbs01.example.com", "datastore01", "", 0), false, uuid.Nil, "ns01"},
		{"another Nexara server's storage", cfg("pbs02.example.com", "datastore01", "", 0), false, uuid.Nil, ""},
		{"the same host on another port", cfg("pbs01.example.com", "datastore01", "", 8008), false, uuid.Nil, ""},
		{"a name nothing ties to any server", cfg("pbs-alias.example.com", "datastore01", "", 0), true, uuid.Nil, ""},
		{"the same, the server attached to this cluster", cfg("pbs-alias.example.com", "datastore01", "", 0), true, here, ""},
		// Most likely an unregistered PBS with a datastore of the same name.
		{"the same, the server attached to another cluster", cfg("pbs-alias.example.com", "datastore01", "", 0), false, there, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := server
			if tt.attached != uuid.Nil {
				srv.ClusterID = pgtype.UUID{Bytes: tt.attached, Valid: true}
			}
			others := []db.PbsServer{srv, pbs02}
			if got := ClusterReadsDatastore(StoragesOf([]proxmox.StorageConfig{tt.cfg}), here, srv, others, "datastore01", tt.ns); got != tt.want {
				t.Errorf("ClusterReadsDatastore = %v, want %v", got, tt.want)
			}
		})
	}
}
