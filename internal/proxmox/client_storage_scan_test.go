package proxmox

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
)

// The wire form of each scan: always a GET (Proxmox takes no other), the
// parameters in the query, and a parameter that is not set not sent.
func TestStorageScans_WireForms(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		call func(*Client) error
		path string
		want url.Values
	}{
		{"nfs", func(c *Client) error { _, err := c.ScanNFS(ctx, "pve-01", "192.0.2.30"); return err },
			"/api2/json/nodes/pve-01/scan/nfs", url.Values{"server": {"192.0.2.30"}}},
		{"cifs, a guest share", func(c *Client) error {
			_, err := c.ScanCIFS(ctx, "pve-01", CIFSScan{Server: "nas01.example.com"})
			return err
		}, "/api2/json/nodes/pve-01/scan/cifs", url.Values{"server": {"nas01.example.com"}}},
		{"cifs, with a login", func(c *Client) error {
			_, err := c.ScanCIFS(ctx, "pve-01", CIFSScan{Server: "nas01", Username: "alice", Password: "p w&d", Domain: "realm01"})
			return err
		}, "/api2/json/nodes/pve-01/scan/cifs",
			url.Values{"server": {"nas01"}, "username": {"alice"}, "password": {"p w&d"}, "domain": {"realm01"}}},
		{"lvm", func(c *Client) error { _, err := c.ScanLVM(ctx, "pve-01"); return err },
			"/api2/json/nodes/pve-01/scan/lvm", url.Values{}},
		{"lvmthin", func(c *Client) error { _, err := c.ScanLVMThin(ctx, "pve-01", "vg_data"); return err },
			"/api2/json/nodes/pve-01/scan/lvmthin", url.Values{"vg": {"vg_data"}}},
		{"zfs", func(c *Client) error { _, err := c.ScanZFS(ctx, "pve-01"); return err },
			"/api2/json/nodes/pve-01/scan/zfs", url.Values{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := requireSentOnce(t, tc.call)
			if got.method != http.MethodGet || got.path != tc.path || !maps.EqualFunc(got.query, tc.want, slices.Equal) || len(got.form) != 0 {
				t.Errorf("sent %s %s query %v form %v, want GET %s query %v", got.method, got.path, got.query, got.form, tc.path, tc.want)
			}
		})
	}
}

func TestStorageScans_RefuseBadInputUnsent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		call func(*Client) error
	}{
		{"nfs: no server", func(c *Client) error { _, err := c.ScanNFS(ctx, "pve-01", ""); return err }},
		{"nfs: a path in the server", func(c *Client) error { _, err := c.ScanNFS(ctx, "pve-01", "192.0.2.30/x"); return err }},
		{"a dot-segment node", func(c *Client) error { _, err := c.ScanZFS(ctx, ".."); return err }},
		{"lvmthin: a vg Proxmox's pattern refuses", func(c *Client) error { _, err := c.ScanLVMThin(ctx, "pve-01", "-vg"); return err }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			requireRefusedUnsent(t, tc.call, ErrInvalidInput)
		})
	}
}

// A scan's password rides in the query, so an error that repeats the request
// (Proxmox echoing a parameter; net/http quoting the URL of a failed dial) must
// not carry it, whatever characters it holds.
func TestStorageScans_ErrorsLackThePassword(t *testing.T) {
	t.Parallel()
	const password = "s3cr&t p@ss"
	scan := func(c *Client) error {
		_, err := c.ScanCIFS(context.Background(), "pve-01", CIFSScan{Server: "nas01", Username: "alice", Password: password})
		return err
	}
	check := func(t *testing.T, err error) {
		t.Helper()
		if err == nil {
			t.Fatal("scan succeeded, want an error")
		}
		for _, leak := range []string{password, url.QueryEscape(password)} {
			if strings.Contains(err.Error(), leak) {
				t.Errorf("error carries the password: %v", err)
			}
		}
	}
	t.Run("Proxmox echoes it", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"mount error: bad password ` + password + ` for alice\n"}`))
		}))
		t.Cleanup(srv.Close)
		check(t, scan(newTestClient(t, srv.URL)))
	})
	t.Run("nothing answers", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.NotFoundHandler())
		c := newTestClient(t, srv.URL)
		srv.Close()
		err := scan(c)
		check(t, err)
		if !errors.Is(err, ErrConnectionFailed) {
			t.Errorf("err = %v, want ErrConnectionFailed", err)
		}
	})
}
