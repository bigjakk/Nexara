package collector

import "testing"

// A disk reassignment's task id is "<vmid>-<key>><vmid>-<key>": it files under
// the source guest, where every other guest task's id is the vmid itself.
func TestMapTaskFilesAReassignmentUnderItsSourceGuest(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, id, want string }{
		{"a reassignment", "101-scsi0>102-scsi1", "101"},
		{"a plain move", "101", "101"},
		{"not a reassignment", "101-x>y", "101-x>y"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, got, ok := mapTask("qmmove", tt.id, "pve-01"); !ok || got != tt.want {
				t.Errorf("mapTask(qmmove, %q) = %q, %v; want %q", tt.id, got, ok, tt.want)
			}
		})
	}
}
