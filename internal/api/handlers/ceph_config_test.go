package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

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
		{"rgw_admin_token", true}, {"mgr/dashboard/key", true}, {"mgr/x/pass", true}, {"x_pw", true},
		{"smtp-pwd", true}, {"wg_psk", true}, {"svc_creds", true}, {"bearer", true}, {"x_jwt", true},
		{"session_cookie", true}, {"totp_otp", true}, {"rgw_s3_keys", true}, {"keydata", true},
		{"keyring", false}, {"rgw_keystone_url", false}, {"public_network", false}, {"osd_max_backfills", false},
	} {
		if got := cephSecretName(tt.name); got != tt.want {
			t.Errorf("cephSecretName(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}

	// A value is hidden by its name, its shape or the keys inside a JSON value.
	const cephx = "AQ" + "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx" + "=="
	for _, tt := range []struct{ name, value, want string }{
		{"mgr/dashboard/MULTICLUSTER_CONFIG", `{"config":{"c1":{"url":"https://192.0.2.1","token":"abc"}}}`, ""},
		{"mgr/dashboard/MULTICLUSTER_CONFIG", `[{"prometheus_access_info":{"user":"u","password":"p"}}]`, ""},
		{"mgr/dashboard/MULTICLUSTER_CONFIG", `{"config":{"c1":{"url":"https://192.0.2.1"}}}`, `{"config":{"c1":{"url":"https://192.0.2.1"}}}`},
		{"some_option", cephx, ""},
		{"some_option", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ4In0.sig", ""},
		{"some_option", "LS0tLS1CRUdJTiBQUklWQVRF", ""},
		{"http_proxy", "alice:pw1@192.0.2.9:3128", "(set)@192.0.2.9:3128"},
		{"contact", "alice@example.com", "alice@example.com"},
	} {
		if got, _ := maskCephConfigValue(tt.name, tt.value); got != tt.want {
			t.Errorf("maskCephConfigValue(%q, %q) = %q, want %q", tt.name, tt.value, got, tt.want)
		}
	}

	raw := "[global]\n" +
		"  fsid = 0a1b2c3d\n" +
		"  keyring = /etc/pve/priv/$cluster.$name.keyring\n" +
		"[client.rgw.x]\n" +
		"\tkey = AQDsecret==\n" +
		"\trgw keystone admin password=hunter2\n" +
		"  rgw_ldap_secret = line1 \\\n    line2-of-the-secret\n" +
		"  plain_opt = first \\\r  " + cephx + "\r\n" +
		"  ldap_uri = ldap://svc:s3cret@192.0.2.9/dc=example\n" +
		"  tls = -----BEGIN PRIVATE KEY-----\nMIIBVgIBADANBgkq\n-----END PRIVATE KEY-----\n" +
		"#key = " + cephx + "\n" +
		"; rgw keystone admin password = commented-pw\n" +
		"  timeout = 5 # old " + cephx + "\n" +
		"[client." + cephx + "]\n" +
		"# note: backup at https://bob:pw@192.0.2.9/x\n" +
		"  http_proxy = carol:pw2@192.0.2.9:3128\n" +
		"  opt_a = 1\r  smtp_password = cr-secret\n" +
		"  public_network = 192.0.2.0/24\n"
	got := maskCephConfigText(raw)
	for _, leak := range []string{"AQDsecret", "hunter2", "line1", "line2-of-the-secret", "s3cret", "MIIBVgIBADANBgkq",
		"bob:pw", "BEGIN PRIVATE", "commented-pw", "AQxxxx", "carol:pw2", "cr-secret"} {
		if strings.Contains(got, leak) {
			t.Errorf("masked ceph.conf still holds %q:\n%s", leak, got)
		}
	}
	for _, keep := range []string{"fsid = 0a1b2c3d", "keyring = /etc/pve/priv/$cluster.$name.keyring", "public_network = 192.0.2.0/24",
		"ldap://(set)@192.0.2.9/dc=example", "\tkey = (set)", "\trgw keystone admin password=(set)", "#key = (set)",
		"timeout = 5 # old (set)", "http_proxy = (set)@192.0.2.9:3128"} {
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
			`"value":"https://u:p4ss@192.0.2.9/?token=abc","level":"basic","can_update_at_runtime":1,"mask":"host:pve-02"},` +
			`{"section":"mgr","name":"mgr/dashboard/MULTICLUSTER_CONFIG","value":"{\"c\":{\"token\":\"tok123\"}}",` +
			`"level":"advanced","can_update_at_runtime":0,"mask":""}]`,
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
			`"value":"https://(set)@192.0.2.9/?(set)"`, `"mask":"host:pve-02"`}, []string{"hunter2", "p4ss", "abc", "tok123"}},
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

// The log is read from the node asked for, else from the first member with
// Ceph; a node without Ceph is a 409 with the not-installed slug.
func TestCephLogRoute(t *testing.T) {
	t.Parallel()
	srv := httptest.NewUnstartedServer(nil)
	cephMember(t, srv, map[string]string{
		"/api2/json/nodes/pve-01/ceph/log": cephNotInstalled,
		"/api2/json/nodes/pve-02/ceph/log": `[{"n":1,"t":"cluster [INF] overall HEALTH_OK"}]`,
		"/api2/json/nodes/pve-03/ceph/log": `[{"n":7,"t":"a node with no monitor"}]`,
		"/api2/json/nodes/pve-03/ceph/mon": `[{"name":"pve-02","host":"pve-02","state":"running"}]`,
	})
	srv.Start()
	nodes := []db.Node{{Name: "pve-03", Status: "online"}, {Name: "pve-01", Status: "online"}, {Name: "pve-02", Status: "online"}}
	app, clusterID := cephReadApp(t, srv.URL, nodes, nil)
	base := "/api/v1/clusters/" + clusterID.String() + "/ceph/log"
	for _, tt := range []struct {
		name, query string
		status      int
		want        string
	}{
		{"asked node", "?node=pve-02&start=0&limit=10", 200, `"node":"pve-02","lines":[{"n":1,"t":"cluster [INF] overall HEALTH_OK"}]`},
		{"node running a monitor", "?start=0&limit=10", 200, `"node":"pve-02"`},
		{"node without Ceph", "?node=pve-01&start=0&limit=10", 409, "runs no Ceph"},
	} {
		status, body := cephCall(t, app, http.MethodGet, base+tt.query)
		if status != tt.status || !strings.Contains(body, tt.want) {
			t.Errorf("%s: GET %s = %d %s, want %d holding %s", tt.name, tt.query, status, body, tt.status, tt.want)
		}
	}
}

// The two configuration reads are audited once on success and never echo a 5xx's
// text from Proxmox; a 409 passes as it is.
func TestCephConfigReadAuditAndErrors(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, route, reply string
		status             int
		audits             int
	}{
		{"raw", "/config/raw", `"[global]\n"`, 200, 1},
		{"db", "/config/db", `[]`, 200, 1},
		{"not installed", "/config/db", cephNotInstalled, 409, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewUnstartedServer(nil)
			cephMember(t, srv, map[string]string{"/api2/json/nodes/pve-01/ceph/cfg/" + tt.route[len("/config/"):]: tt.reply})
			srv.Start()
			captured := &captureDBTX{}
			nodes := []db.Node{{Name: "pve-01", Status: "online"}}
			app, clusterID := cephReadAppWith(t, srv.URL, nodes, nil, func(h *CephHandler) {
				h.queries = db.New(cephAuditDBTX{cephNodesDBTX{nodes: nodes}, captured})
			})
			status, body := cephCall(t, app, http.MethodGet, "/api/v1/clusters/"+clusterID.String()+"/ceph"+tt.route)
			audits := captured.auditInserts(t)
			if status != tt.status || len(audits) != tt.audits {
				t.Fatalf("status %d %s, audits %d; want %d and %d", status, body, len(audits), tt.status, tt.audits)
			}
			if tt.audits == 1 && (audits[0].Action != "read_config" || audits[0].ResourceType != "ceph") {
				t.Errorf("audit = %+v", audits[0])
			}
		})
	}

	// A 5xx carrying a value in its text is replaced by a fixed sentence.
	err := cephConfigReadError(fiber.NewError(fiber.StatusBadGateway, "boom mgr/x/password=hunter2"))
	if fe, ok := err.(*fiber.Error); !ok || strings.Contains(fe.Message, "hunter2") || fe.Code != 502 {
		t.Errorf("a 5xx kept Proxmox's text: %v", err)
	}
	if err := cephConfigReadError(fiber.NewError(fiber.StatusForbidden, "denied")); err.Error() != "denied" {
		t.Errorf("a 403 was changed: %v", err)
	}
}
