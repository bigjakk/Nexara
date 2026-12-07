package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// Which keys are credentials, and what each masker keeps. "keyring" and
// "keystone" name a path and a service, not a secret.
func TestCephConfigMasking(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		want bool
	}{
		{"mgr/influx/password", true}, {"mgr/alerts/smtp_password", true}, {"rgw_keystone_admin_password", true},
		{"rgw_ldap_secret", true}, {"mgr/dashboard/GRAFANA_API_PASSWORD", true}, {"access_key", true},
		{"ssh identity-key", true}, {"mgr/cephadm/ssh_identity_key", true}, {"mgr/x/accesskey", true},
		{"rgw_admin_token", true}, {"mgr/dashboard/key", true},
		{"keyring", false}, {"rgw_keystone_url", false}, {"public_network", false}, {"osd_max_backfills", false},
	} {
		if got := cephSecretName(tt.name); got != tt.want {
			t.Errorf("cephSecretName(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}

	raw := "[global]\n" +
		"  fsid = 0a1b2c3d\n" +
		"  keyring = /etc/pve/priv/$cluster.$name.keyring\n" +
		"[client.rgw.x]\n" +
		"  key = AQDsecret==\n" +
		"  rgw keystone admin password=hunter2\n" +
		"  rgw_ldap_secret = line1 \\\n    line2-of-the-secret\n" +
		"  ldap_uri = ldap://svc:s3cret@192.0.2.9/dc=example\n" +
		"  tls = -----BEGIN PRIVATE KEY-----\nMIIBVgIBADANBgkq\n-----END PRIVATE KEY-----\n" +
		"# note: backup at https://bob:pw@192.0.2.9/x\n" +
		"  public_network = 192.0.2.0/24\n"
	got := maskCephConfigText(raw)
	for _, leak := range []string{"AQDsecret", "hunter2", "line1", "line2-of-the-secret", "s3cret", "MIIBVgIBADANBgkq", "bob:pw", "BEGIN PRIVATE"} {
		if strings.Contains(got, leak) {
			t.Errorf("masked ceph.conf still holds %q:\n%s", leak, got)
		}
	}
	for _, keep := range []string{"fsid = 0a1b2c3d", "keyring = /etc/pve/priv/$cluster.$name.keyring", "public_network = 192.0.2.0/24",
		"ldap://(set)@192.0.2.9/dc=example"} {
		if !strings.Contains(got, keep) {
			t.Errorf("masked ceph.conf lost %q:\n%s", keep, got)
		}
	}
}

// config/db and config/raw hide credentials before the answer leaves; crush is
// passed as it is. The 1/0 can_update_at_runtime is Proxmox's shape (Cfg.pm).
func TestCephConfigRoutesMaskWhatProxmoxSends(t *testing.T) {
	t.Parallel()
	srv := httptest.NewUnstartedServer(nil)
	cephMember(t, srv, map[string]string{
		"/api2/json/nodes/pve-01/ceph/cfg/db": `[{"section":"global","name":"osd_max_backfills","value":"2","level":"advanced",` +
			`"can_update_at_runtime":1,"mask":""},{"section":"mgr","name":"mgr/influx/password","value":"hunter2",` +
			`"level":"advanced","can_update_at_runtime":0,"mask":""},{"section":"mgr","name":"mgr/x/url",` +
			`"value":"https://u:p4ss@192.0.2.9/?token=abc","level":"basic","can_update_at_runtime":1,"mask":"host:pve-02"}]`,
		"/api2/json/nodes/pve-01/ceph/cfg/raw": `"[global]\n\tkey = AQDsecret==\n\tfsid = f1\n"`,
		"/api2/json/nodes/pve-01/ceph/crush":   `"# begin crush map\ndevice 0 osd.0\n"`,
	})
	srv.Start()
	app, clusterID := cephReadApp(t, srv.URL, []db.Node{{Name: "pve-01", Status: "online"}}, nil)
	base := "/api/v1/clusters/" + clusterID.String() + "/ceph"
	for _, tt := range []struct {
		route   string
		want    []string
		notWant []string
	}{
		{"/config/db", []string{`"name":"osd_max_backfills","value":"2","level":"advanced","can_update_at_runtime":true,"masked":false`,
			`"name":"mgr/influx/password","value":"","level":"advanced","can_update_at_runtime":false,"masked":true`,
			`"value":"https://(set)@192.0.2.9/?(set)"`, `"mask":"host:pve-02"`}, []string{"hunter2", "p4ss", "abc"}},
		{"/config/raw", []string{`key = (set)\n`, `fsid = f1`}, []string{"AQDsecret"}},
		{"/crush", []string{`device 0 osd.0`}, nil},
	} {
		status, body := cephCall(t, app, http.MethodGet, base+tt.route)
		if status != http.StatusOK {
			t.Errorf("GET %s = %d %s", tt.route, status, body)
		}
		for _, w := range tt.want {
			if !strings.Contains(body, w) {
				t.Errorf("GET %s = %s, want it to hold %s", tt.route, body, w)
			}
		}
		for _, n := range tt.notWant {
			if strings.Contains(body, n) {
				t.Errorf("GET %s leaked %q: %s", tt.route, n, body)
			}
		}
	}
}
