package handlers

import (
	"context"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// A VNet's firewall rows (filed at vnet/<vnet>) are read by that VNet's History.
func TestSDNVNetHistoryReadsItsFirewallRows(t *testing.T) {
	t.Parallel()
	props := apischema.Properties{"vnet": {Type: apischema.String}}
	if err := props.Compile(); err != nil {
		t.Fatal(err)
	}
	params, err := props.Validate(map[string]any{"vnet": "vnet01"})
	if err != nil {
		t.Fatal(err)
	}
	sel, err := SDNVNetHistory().Select(context.Background(), HistoryRequest{Params: params})
	if err != nil {
		t.Fatal(err)
	}
	for _, typ := range []string{"firewall_rule", "firewall_options"} {
		found := false
		for _, o := range sel.Objects {
			found = found || o.ResourceType == typ && o.Value == "vnet/vnet01"
		}
		if !found {
			t.Errorf("selection %+v lacks %s vnet/vnet01", sel.Objects, typ)
		}
	}
}
