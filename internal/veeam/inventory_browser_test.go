package veeam

import (
	"context"
	"slices"
	"testing"
)

// The inventory browser is the only API surface that tells two Proxmox
// clusters apart, and its listings are POSTs with the pagination in the body.
func TestProxmoxInventory_ListsRootsAndTheirObjects(t *testing.T) {
	t.Parallel()
	const cluster01 = "a7e1c3d5-2b4f-4a6c-8e0d-1f3b5d7e9a1c"
	f, srv := newFakeVBR(t)
	f.serveFixtureList("/api/v1/inventory", "inventory_roots.json")
	f.serveFixtureList("/api/v1/inventory/"+cluster01, "inventory_cluster01.json")
	c := newTestClient(t, srv, "administrator")
	ctx := context.Background()

	roots, err := c.ProxmoxInventoryRoots(ctx)
	if err != nil {
		t.Fatalf("ProxmoxInventoryRoots: %v", err)
	}
	if len(roots) != 2 {
		t.Fatalf("got %d roots, want the 2 Proxmox ones (the vCenter row dropped): %+v", len(roots), roots)
	}
	root := roots[1]
	if root.Name != "cluster01" || root.Ref() != cluster01 || root.BrowseName() != cluster01 {
		t.Fatalf("root = %+v, want cluster01 keyed and browsed by its clusterId", root)
	}

	objects, err := c.ProxmoxInventory(ctx, root.BrowseName())
	if err != nil {
		t.Fatalf("ProxmoxInventory: %v", err)
	}
	var vms, nodes int
	for _, o := range objects {
		switch o.Type {
		case InventoryTypeVM:
			if _, _, ok := ParseInventoryVMID(o.ObjectID); !ok {
				t.Errorf("VM %s objectId %q did not parse", o.Name, o.ObjectID)
			}
			vms++
		case InventoryTypeNode:
			nodes++
		}
	}
	if vms != 2 || nodes != 2 {
		t.Errorf("got %d VMs and %d nodes, want 2 and 2", vms, nodes)
	}
	for _, want := range []string{"POST /api/v1/inventory", "POST /api/v1/inventory/" + cluster01} {
		if !slices.Contains(f.seen(), want) {
			t.Errorf("requests %v lack %q", f.seen(), want)
		}
	}
}

func TestParseInventoryVMID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in     string
		smbios string
		vmid   int
		ok     bool
	}{
		{"3C9E1A7B-5D2F-4E8A-9B6C-0D4F2A8E6C1B:101", "3c9e1a7b-5d2f-4e8a-9b6c-0d4f2a8e6c1b", 101, true},
		{"3c9e1a7b-5d2f-4e8a-9b6c-0d4f2a8e6c1b", "", 0, false},
		{"3c9e1a7b-5d2f-4e8a-9b6c-0d4f2a8e6c1b:0", "", 0, false},
		{"3c9e1a7b-5d2f-4e8a-9b6c-0d4f2a8e6c1b:abc", "", 0, false},
		{"not-a-uuid:101", "", 0, false},
		{":101", "", 0, false},
		{"", "", 0, false},
	}
	for _, tc := range tests {
		smbios, vmid, ok := ParseInventoryVMID(tc.in)
		if smbios != tc.smbios || vmid != tc.vmid || ok != tc.ok {
			t.Errorf("ParseInventoryVMID(%q) = (%q, %d, %v), want (%q, %d, %v)",
				tc.in, smbios, vmid, ok, tc.smbios, tc.vmid, tc.ok)
		}
	}
}
