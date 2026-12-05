package proxmox

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

// The 13 alias and IP set calls take a scope: the cluster's /cluster/firewall
// tree or a guest's own /nodes/{node}/{qemu|lxc}/{vmid}/firewall one, with the
// same sub-paths (pve-firewall serves one module under both).
func TestFirewallSetCallsFollowTheirScope(t *testing.T) {
	ctx := context.Background()
	comment := "c"
	cidr := "192.0.2.10"
	for _, tt := range []struct {
		name, method, suffix string
		call                 func(c *Client, s FirewallScope) error
	}{
		{"alias list", http.MethodGet, "aliases", func(c *Client, s FirewallScope) error {
			_, err := c.GetFirewallAliasesIn(ctx, s)
			return err
		}},
		{"alias create", http.MethodPost, "aliases", func(c *Client, s FirewallScope) error {
			return c.CreateFirewallAliasIn(ctx, s, FirewallAliasParams{Name: "alias01", CIDR: cidr})
		}},
		{"alias get", http.MethodGet, "aliases/alias01", func(c *Client, s FirewallScope) error {
			_, err := c.GetFirewallAliasIn(ctx, s, "alias01")
			return err
		}},
		{"alias update", http.MethodPut, "aliases/alias01", func(c *Client, s FirewallScope) error {
			return c.UpdateFirewallAliasIn(ctx, s, "alias01", FirewallAliasUpdate{Comment: &comment})
		}},
		{"alias delete", http.MethodDelete, "aliases/alias01", func(c *Client, s FirewallScope) error {
			return c.DeleteFirewallAliasIn(ctx, s, "alias01", "")
		}},
		{"set list", http.MethodGet, "ipset", func(c *Client, s FirewallScope) error {
			_, err := c.GetFirewallIPSetsIn(ctx, s)
			return err
		}},
		{"set create", http.MethodPost, "ipset", func(c *Client, s FirewallScope) error {
			return c.CreateFirewallIPSetIn(ctx, s, "set01", "")
		}},
		{"set update", http.MethodPost, "ipset", func(c *Client, s FirewallScope) error {
			return c.UpdateFirewallIPSetIn(ctx, s, "set01", FirewallIPSetUpdate{Comment: &comment})
		}},
		{"set delete", http.MethodDelete, "ipset/set01", func(c *Client, s FirewallScope) error {
			return c.DeleteFirewallIPSetIn(ctx, s, "set01", false)
		}},
		{"entries list", http.MethodGet, "ipset/set01", func(c *Client, s FirewallScope) error {
			_, err := c.GetFirewallIPSetEntriesIn(ctx, s, "set01")
			return err
		}},
		{"entry add", http.MethodPost, "ipset/set01", func(c *Client, s FirewallScope) error {
			return c.AddFirewallIPSetEntryIn(ctx, s, "set01", FirewallIPSetEntryParams{CIDR: cidr})
		}},
		{"entry update", http.MethodPut, "ipset/set01/192.0.2.0/24", func(c *Client, s FirewallScope) error {
			return c.UpdateFirewallIPSetEntryIn(ctx, s, "set01", "192.0.2.0/24", FirewallIPSetEntryUpdate{Comment: "c"})
		}},
		{"entry delete", http.MethodDelete, "ipset/set01/192.0.2.0/24", func(c *Client, s FirewallScope) error {
			return c.DeleteFirewallIPSetEntryIn(ctx, s, "set01", "192.0.2.0/24", "")
		}},
	} {
		for _, scope := range []struct {
			name   string
			scope  FirewallScope
			prefix string
		}{
			{"cluster", ClusterFirewallScope(), "/api2/json/cluster/firewall/"},
			{"qemu", GuestFirewallScope("pve-01", "qemu", 101), "/api2/json/nodes/pve-01/qemu/101/firewall/"},
			{"lxc", GuestFirewallScope("pve-01", "lxc", 101), "/api2/json/nodes/pve-01/lxc/101/firewall/"},
		} {
			t.Run(tt.name+"/"+scope.name, func(t *testing.T) {
				srv, seen := newFWDigestCaptureServer(t)
				if err := tt.call(newTestClient(t, srv.URL), scope.scope); err != nil {
					t.Fatalf("call: %v", err)
				}
				if len(*seen) != 1 {
					t.Fatalf("issued %d requests, want 1", len(*seen))
				}
				if got := (*seen)[0]; got.method != tt.method || got.path != scope.prefix+tt.suffix {
					t.Fatalf("sent %s %s, want %s %s", got.method, got.path, tt.method, scope.prefix+tt.suffix)
				}
			})
		}
	}
}

// A guest scope of an unknown type is refused before anything is sent, never
// defaulted to the VM tree.
func TestFirewallSetCallRefusesAnUnknownGuestType(t *testing.T) {
	srv, seen := newFWDigestCaptureServer(t)
	_, err := newTestClient(t, srv.URL).GetFirewallAliasesIn(context.Background(), GuestFirewallScope("pve-01", "vm", 101))
	if !errors.Is(err, ErrUnknownGuestType) || len(*seen) != 0 {
		t.Fatalf("err = %v, requests = %d; want ErrUnknownGuestType and none", err, len(*seen))
	}
}
