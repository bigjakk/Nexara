package collector

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/veeam"
)

func pgUUID(id uuid.UUID) pgtype.UUID { return pgtype.UUID{Bytes: id, Valid: true} }

// A new root is mapped once, at INSERT. The rule must never hand back what an
// unmap revoked, never guess between clusters, and never trust names alone.
func TestInitialVeeamClusterMapping(t *testing.T) {
	t.Parallel()
	a, b := uuid.New(), uuid.New()
	byAddress := func(id uuid.UUID) []db.IdentifyVeeamClusterRow {
		return []db.IdentifyVeeamClusterRow{{ID: id, ByAddress: true}}
	}
	byName := func(ids ...uuid.UUID) []db.IdentifyVeeamClusterRow {
		rows := make([]db.IdentifyVeeamClusterRow, len(ids))
		for i, id := range ids {
			rows[i] = db.IdentifyVeeamClusterRow{ID: id}
		}
		return rows
	}
	// guestsOn: 3 of the root's 4 guests are cluster id's, by VMID and name.
	guestsOn := func(e mappingEvidence, id uuid.UUID) mappingEvidence {
		e.suggested, e.matches, e.guests = pgUUID(id), 3, 4
		return e
	}
	mappedTo := func(ids ...uuid.UUID) mappingHistory { return mappingHistory{placeholders: true, mapped: ids} }
	unmapped := mappingHistory{placeholders: true, unmapped: true}
	two, one := mappingEvidence{rootCount: 2}, mappingEvidence{rootCount: 1}
	tests := []struct {
		name    string
		ev      mappingEvidence
		history mappingHistory
		want    pgtype.UUID
	}{
		{"identity confirmed by an address", mappingEvidence{rootCount: 2, identity: byAddress(a)}, mappingHistory{}, pgUUID(a)},
		{"identity by names alone", mappingEvidence{rootCount: 2, identity: byName(a)}, mappingHistory{}, pgtype.UUID{}},
		{"identity by names, the guests agree", guestsOn(mappingEvidence{rootCount: 2, identity: byName(a)}, a), mappingHistory{}, pgUUID(a)},
		{"identity names two clusters", mappingEvidence{rootCount: 2, identity: byName(a, b)}, mappingHistory{}, pgtype.UUID{}},
		{"an unmapped old platform beats identity", mappingEvidence{rootCount: 1, identity: byAddress(a)}, unmapped, pgtype.UUID{}},
		{"mapped history, identity names another", mappingEvidence{rootCount: 1, identity: byAddress(b)}, mappedTo(a), pgUUID(b)},
		{"mapped history, one root inherits", one, mappedTo(a), pgUUID(a)},
		{"mapped history, one root listed, another on record", mappingEvidence{rootCount: 1, hadRealRow: true}, mappedTo(a), pgtype.UUID{}},
		{"mapped history, two roots, the guests are its", guestsOn(two, a), mappedTo(a), pgUUID(a)},
		{"mapped history, two roots, no evidence", two, mappedTo(a), pgtype.UUID{}},
		{"no history, one cluster, one root, its guests", guestsOn(mappingEvidence{rootCount: 1, active: []uuid.UUID{a}}, a), mappingHistory{}, pgUUID(a)},
		{"no history, one cluster, one root, not its guests", mappingEvidence{rootCount: 1, active: []uuid.UUID{a}}, mappingHistory{}, pgtype.UUID{}},
	}
	for _, tc := range tests {
		if got := initialVeeamClusterMapping(tc.ev, tc.history); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

// Placement is what attributes a guest's backups to a cluster, so a wrong move
// shows one cluster's backups to another's users.
func TestPlaceVeeamObject(t *testing.T) {
	t.Parallel()
	rootA, rootB, holder, platform := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	pc := placementContext{
		inventoryRead: true,
		placeholders:  map[uuid.UUID]uuid.UUID{platform: holder},
		isPlaceholder: map[uuid.UUID]bool{holder: true},
	}
	unread := pc
	unread.inventoryRead = false
	single := pc
	single.singleRoot = rootA
	tests := []struct {
		name    string
		current pgtype.UUID
		ev      objectEvidence
		pc      placementContext
		want    uuid.UUID
		moved   bool
	}{
		{"licence moves between real clusters", pgUUID(rootA), objectEvidence{licence: rootB}, pc, rootB, true},
		{"inventory places a new object", pgtype.UUID{}, objectEvidence{inventory: rootA}, pc, rootA, true},
		{"inventory moves one off a placeholder", pgUUID(holder), objectEvidence{inventory: rootB}, pc, rootB, true},
		{"inventory never moves between real clusters", pgUUID(rootA), objectEvidence{inventory: rootB}, pc, rootA, false},
		{"no evidence keeps the placement", pgUUID(holder), objectEvidence{}, pc, holder, false},
		{"a new object on a one-root server", pgtype.UUID{}, objectEvidence{}, single, rootA, true},
		{"a new object, inventory unreadable: its placeholder", pgtype.UUID{}, objectEvidence{}, unread, holder, true},
		{"a new object, several roots, no evidence", pgtype.UUID{}, objectEvidence{}, pc, uuid.Nil, false},
	}
	for _, tc := range tests {
		got, moved := placeVeeamObject(tc.current, pgUUID(platform), tc.ev, tc.pc)
		if got != tc.want || moved != tc.moved {
			t.Errorf("%s: got (%v, %v), want (%v, %v)", tc.name, got, moved, tc.want, tc.moved)
		}
	}
}

func TestBestSuggestion(t *testing.T) {
	t.Parallel()
	a, b := uuid.New(), uuid.New()
	if got, n := bestSuggestion([]db.MatchVeeamInventoryGuestsRow{{ClusterID: a, Matches: 4}, {ClusterID: b, Matches: 1}}); got != pgUUID(a) || n != 4 {
		t.Errorf("clear winner: got (%v, %d)", got, n)
	}
	if got, _ := bestSuggestion([]db.MatchVeeamInventoryGuestsRow{{ClusterID: a, Matches: 2}, {ClusterID: b, Matches: 2}}); got.Valid {
		t.Errorf("a tie suggested %v", got)
	}
}

// Two Proxmox clusters on one Veeam server share a platformId: each backup must
// land on its own cluster's row — one by the licence, one by its smbios uuid.
func TestVeeamSync_PlacesBackupsInTheirVeeamCluster(t *testing.T) {
	t.Parallel()
	const (
		refA, refB       = "a7e1c3d5-2b4f-4a6c-8e0d-1f3b5d7e9a1c", "5d2b7c41-8e9a-4f30-b6d2-0c1e3a5f7b92"
		smbiosA, smbiosB = "3c9e1a7b-5d2f-4e8a-9b6c-0d4f2a8e6c1b", "8f2d6b4a-1c3e-4d5f-a7b9-2e4c6a8d0f3e"
	)
	objA, objB := uuid.New(), uuid.New()
	vm := func(root, smbios, vmid, name string) veeam.InventoryObject {
		return veeam.InventoryObject{Type: veeam.InventoryTypeVM, Name: name, ObjectID: smbios + ":" + vmid, ClusterID: root, Platform: "Proxmox"}
	}
	root := func(ref, name string) veeam.InventoryObject {
		return veeam.InventoryObject{Type: "Cluster", Name: name, ObjectID: ref, HostName: ref, ClusterID: ref, Platform: "Proxmox"}
	}
	server := testVeeamServer(t)
	platform := pgUUID(uuid.MustParse(testPlatformID))
	q := &fakeVeeamQueries{
		servers: []db.VeeamServer{server},
		existingObjects: []db.VeeamBackupObject{
			{ID: uuid.New(), VeeamObjectID: objA, SmbiosUuid: smbiosA, PlatformID: platform, Name: "linux01"},
			{ID: uuid.New(), VeeamObjectID: objB, SmbiosUuid: smbiosB, PlatformID: platform, Name: "linux02"},
		},
	}
	c := &fakeVeeamClient{
		inventoryRoots: []veeam.InventoryObject{root(refA, "cluster01"), root(refB, "cluster02")},
		// cluster02's listing does not hold linux02, so it can only be placed
		// by the licence, and linux01, which the licence omits, by its smbios.
		inventory: map[string][]veeam.InventoryObject{
			refA: {{Type: veeam.InventoryTypeNode, Name: "pve-01.example.com", ClusterID: refA, Platform: "Proxmox"},
				vm(refA, smbiosA, "101", "linux01")},
			refB: {{Type: veeam.InventoryTypeNode, Name: "192.0.2.11", ClusterID: refB, Platform: "Proxmox"},
				vm(refB, "0b1c2d3e-4f50-4a61-8b72-9c83d4e5f601", "103", "linux03")},
		},
	}
	c.license = &veeam.License{}
	c.license.Summary.Workload = []veeam.LicenseWorkload{{PlatformType: veeam.ProxmoxPlatformName, InstanceID: objB.String(), HostName: "cluster02"}}
	syncer := newVeeamTestSyncer(t, q, c)

	syncer.SyncInventory(context.Background())

	q.mu.Lock()
	defer q.mu.Unlock()
	rowOf := map[string]uuid.UUID{}
	for _, r := range q.veeamClusters {
		rowOf[r.VeeamRef] = r.ID
	}
	if len(rowOf) != 2 {
		t.Fatalf("Veeam clusters recorded = %+v, want both roots", q.veeamClusters)
	}
	if got := q.placements[q.existingObjects[0].ID]; got != rowOf[refA] {
		t.Errorf("linux01 placed on %v, want cluster01's row %v (its smbios is in that inventory)", got, rowOf[refA])
	}
	if got := q.placements[q.existingObjects[1].ID]; got != rowOf[refB] {
		t.Errorf("linux02 placed on %v, want cluster02's row %v (the licence names it)", got, rowOf[refB])
	}
	if len(q.derived) != 1 || q.derived[0].SingleRoot.Valid {
		t.Errorf("job derivation = %+v, want one run with no single root on a two-root server", q.derived)
	}
	if q.inventorySweeps != 1 {
		t.Errorf("unlisted inventories swept %d times, want once per pass that lists a root", q.inventorySweeps)
	}
}

// A root's first mapping is decided once, so it is recorded only from a
// listing that can decide it; and the one-root shortcut, which hands every job
// to that root, needs a server that has never had another cluster on record.
func TestVeeamSync_ClusterEvidenceGuards(t *testing.T) {
	t.Parallel()
	const refA, refB = "a7e1c3d5-2b4f-4a6c-8e0d-1f3b5d7e9a1c", "5d2b7c41-8e9a-4f30-b6d2-0c1e3a5f7b92"
	root := func(ref, name string) veeam.InventoryObject {
		return veeam.InventoryObject{Type: "Cluster", Name: name, ObjectID: ref, HostName: ref, ClusterID: ref, Platform: "Proxmox"}
	}
	node := func(ref string) veeam.InventoryObject {
		return veeam.InventoryObject{Type: veeam.InventoryTypeNode, Name: "pve-01.example.com", ClusterID: ref, Platform: "Proxmox"}
	}
	recorded := func(ref string) db.VeeamCluster { return db.VeeamCluster{ID: uuid.New(), VeeamRef: ref} }
	standalone := veeam.InventoryObject{Type: veeam.InventoryTypeNode, Name: "pve-01", ObjectID: refA, Platform: "Proxmox"}
	vm := veeam.InventoryObject{Type: veeam.InventoryTypeVM, Name: "linux01", ObjectID: "3c9e1a7b-5d2f-4e8a-9b6c-0d4f2a8e6c1b:101", ClusterID: refA, Platform: "Proxmox"}
	for _, tc := range []struct {
		name       string
		standalone bool // refA is a host Veeam lists without a cluster
		stored     []db.VeeamCluster
		listing    []veeam.InventoryObject
		matchErr   error
		recorded   bool // was refA's row upserted
		singleRoot bool
	}{
		{"an empty first listing is not recorded", false, nil, nil, nil, false, false},
		{"a first listing with no guest is not recorded", false, nil, []veeam.InventoryObject{node(refA)}, nil, false, false},
		{"a failed read the first mapping needs", false, nil, []veeam.InventoryObject{node(refA), vm}, errors.New("db down"), false, false},
		{"one root, nothing else ever on record", false, []db.VeeamCluster{recorded(refA)}, []veeam.InventoryObject{node(refA)}, nil, true, true},
		{"one root listed, a second on record", false, []db.VeeamCluster{recorded(refA), recorded(refB)}, []veeam.InventoryObject{node(refA)}, nil, true, false},
		{"a cluster listed without nodes keeps its row as it was", false, []db.VeeamCluster{recorded(refA)}, nil, nil, false, true},
		{"a standalone host need not list a node", true, nil, []veeam.InventoryObject{vm}, nil, true, true},
		{"a standalone host's empty listing keeps its row as it was", true, []db.VeeamCluster{recorded(refA)}, nil, nil, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			q := &fakeVeeamQueries{servers: []db.VeeamServer{testVeeamServer(t)}, veeamClusters: tc.stored, matchErr: tc.matchErr}
			listed := root(refA, "cluster01")
			if tc.standalone {
				listed = standalone
			}
			c := &fakeVeeamClient{
				inventoryRoots: []veeam.InventoryObject{listed},
				inventory:      map[string][]veeam.InventoryObject{refA: tc.listing},
			}
			newVeeamTestSyncer(t, q, c).SyncInventory(context.Background())

			q.mu.Lock()
			defer q.mu.Unlock()
			if got := len(q.clusterUpserts) == 1; got != tc.recorded {
				t.Errorf("recorded = %v (%+v), want %v", got, q.clusterUpserts, tc.recorded)
			}
			if len(q.derived) != 1 || q.derived[0].SingleRoot.Valid != tc.singleRoot {
				t.Errorf("job derivation = %+v, want single root %v", q.derived, tc.singleRoot)
			}
		})
	}
}
