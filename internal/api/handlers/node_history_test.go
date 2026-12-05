package handlers

import (
	"context"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// A directory destroy (Proxmox's dirremove task) is the node's storage work, as
// its create (dircreate) is; it fell under Other.
func TestNodeHistoryFilesADirectoryDestroyUnderStorage(t *testing.T) {
	t.Parallel()
	if got := categoryOf(NodeHistory(), "audit", "delete_directory", "node", "dirremove"); got != "storage" {
		t.Errorf("a directory destroy is filed under %q, want storage", got)
	}
}

// A node's firewall option changes (firewall_options / node/<node>) are read by
// its History, and filed with its network rows.
func TestNodeHistoryReadsTheNodesFirewallOptions(t *testing.T) {
	t.Parallel()
	props := apischema.Properties{"node_name": {Type: apischema.String}}
	if err := props.Compile(); err != nil {
		t.Fatal(err)
	}
	params, err := props.Validate(map[string]any{"node_name": "pve-01"})
	if err != nil {
		t.Fatal(err)
	}
	sel, err := NodeHistory().Select(context.Background(), HistoryRequest{Params: params})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, o := range sel.Objects {
		found = found || o.ResourceType == "firewall_options" && o.Value == "node/pve-01"
	}
	if !found {
		t.Errorf("selection %+v lacks firewall_options node/pve-01", sel.Objects)
	}
	if got := categoryOf(NodeHistory(), "audit", "firewall_options_updated", "firewall_options", ""); got != "network" {
		t.Errorf("filed under %q, want network", got)
	}
}
