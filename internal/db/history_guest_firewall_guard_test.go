package db

import (
	"os"
	"strings"
	"testing"
)

// A tab's History reads whole types, and a guest's aliases and IP sets are filed
// under vm/<vmid>/ in the cluster's own types: the whole-type arm must leave
// them out, or the cluster's Firewall History lists every guest's rows.
func TestListHistoryWholeTypeLeavesGuestFirewallRowsOut(t *testing.T) {
	t.Parallel()
	src, err := os.ReadFile("../../queries/history.sql")
	if err != nil {
		t.Fatal(err)
	}
	flat := strings.Join(strings.Fields(string(src)), " ")
	want := "AND NOT (o.resource_type IN ('firewall_alias', 'firewall_ipset', 'firewall_ipset_entry') AND b.resource_id ~ '^vm/[0-9]+/')"
	if !strings.Contains(flat, want) {
		t.Fatal("ListHistory's whole-type audit arm no longer excludes a guest's firewall rows")
	}
}
