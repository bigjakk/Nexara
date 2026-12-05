package handlers

import "testing"

// The VM route refuses a container (its own route holds view:container).
func TestVMRouteServesRRD(t *testing.T) {
	t.Parallel()
	for guestType, want := range map[string]bool{"qemu": true, "lxc": false} {
		if got := vmRouteServesRRD(guestType); got != want {
			t.Errorf("vmRouteServesRRD(%q) = %v, want %v", guestType, got, want)
		}
	}
}
