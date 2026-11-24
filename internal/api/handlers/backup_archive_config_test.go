package handlers

import "testing"

// Only a line whose key is one of the masked keys loses its value; a key that
// merely contains the word, and any other line, is left as it is.
func TestMaskArchiveConfig(t *testing.T) {
	t.Parallel()
	keys := []string{"cipassword", "env"}
	for _, tc := range []struct{ in, want string }{
		{"cipassword: Passw0rd", "cipassword: **********"},
		{"name: linux07\ncipassword: $5$abc$def\nostype: l26", "name: linux07\ncipassword: **********\nostype: l26"},
		{"hostname: linux02\nenv: DB_PASSWORD=Passw0rd", "hostname: linux02\nenv: **********"},
		{"#notes about cipassword: kept\ndescription: cipassword: kept", "#notes about cipassword: kept\ndescription: cipassword: kept"},
	} {
		if got := maskArchiveConfig(tc.in, keys); got != tc.want {
			t.Errorf("maskArchiveConfig(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
