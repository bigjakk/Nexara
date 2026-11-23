package proxmox

import (
	"context"
	"testing"
)

func boolPtr(b bool) *bool { return &b }

// What the create forms put on the wire for the keys pve-container and
// qemu-server treat specially: SSH keys go as given (no second escaping), and
// a chosen 0 or false is sent rather than left to Proxmox's default.
func TestCreateGuestFormValues(t *testing.T) {
	t.Parallel()
	const keys = "ssh-ed25519%20AAAA%20user%40example.com"
	const rawKeys = "ssh-ed25519 AAAA user@example.com"
	ct := func(p CreateCTParams) func(*Client) error {
		p.VMID, p.OSTemplate = 101, "store01:vztmpl/linux01.tar.zst"
		return func(c *Client) error { _, err := c.CreateCT(context.Background(), "pve-01", p); return err }
	}
	tests := []struct {
		name string
		call func(*Client) error
		key  string
		want string // "" = key absent
	}{
		{"vm sshkeys forwarded unchanged", func(c *Client) error {
			_, err := c.CreateVM(context.Background(), "pve-01", CreateVMParams{VMID: 100, SSHKeys: keys})
			return err
		}, "sshkeys", keys},
		{"ct ssh-public-keys sent raw", ct(CreateCTParams{SSHKeys: rawKeys}), "ssh-public-keys", rawKeys},
		{"ct unprivileged true", ct(CreateCTParams{Unprivileged: boolPtr(true)}), "unprivileged", "1"},
		{"ct unprivileged false", ct(CreateCTParams{Unprivileged: boolPtr(false)}), "unprivileged", "0"},
		{"ct unprivileged unset", ct(CreateCTParams{}), "unprivileged", ""},
		{"ct swap 0", ct(CreateCTParams{Swap: intPtr(0)}), "swap", "0"},
		{"ct swap unset", ct(CreateCTParams{}), "swap", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			form := requireSentOnce(t, tc.call).form
			if _, present := form[tc.key]; present != (tc.want != "") {
				t.Fatalf("%s present = %v, want %v (form %v)", tc.key, present, tc.want != "", form)
			}
			if got := form.Get(tc.key); got != tc.want {
				t.Errorf("%s = %q, want %q", tc.key, got, tc.want)
			}
		})
	}
}
