package handlers

import "testing"

// A directory destroy (Proxmox's dirremove task) is the node's storage work, as
// its create (dircreate) is; it fell under Other.
func TestNodeHistoryFilesADirectoryDestroyUnderStorage(t *testing.T) {
	t.Parallel()
	if got := categoryOf(NodeHistory(), "audit", "delete_directory", "node", "dirremove"); got != "storage" {
		t.Errorf("a directory destroy is filed under %q, want storage", got)
	}
}
