package redact

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestURLs holds where each part of a URL ends: userinfo at the last "@" before
// the authority does (so a password holding "@" or a space goes whole, an "@" in
// a path is none), the query and fragment at what ends the URL in a text.
func TestURLs(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ in, want string }{
		{"https://user01:p@ss@host.example.com:8443/a", "https://(set)@host.example.com:8443/a"},
		{"https://user01:pa ss@host.example.com", "https://(set)@host.example.com"},
		{"https://TOKEN@host.example.com/a", "https://(set)@host.example.com/a"},
		{"https://host.example.com/a@b?c=d@e", "https://host.example.com/a@b?(set)"},
		{"from ftp://a:b@one.example.com to s3://c@two.example.com", "from ftp://(set)@one.example.com to s3://(set)@two.example.com"},
		{"user01@example.com", "user01@example.com"},
		{"https://bucket.example.com/f.iso?X-Amz-Signature=abc&X-Amz-Credential=def", "https://bucket.example.com/f.iso?(set)"},
		{"downloading https://h.example.com/f?sig=abc to /var/lib/vz/f", "downloading https://h.example.com/f?(set) to /var/lib/vz/f"},
		{"download of 'https://h.example.com/f?sig=abc' finished", "download of 'https://h.example.com/f?(set)' finished"},
		{"https://h.example.com/p?a=1#access_token=abc", "https://h.example.com/p?(set)#(set)"},
		{"https://h.example.com/p#key", "https://h.example.com/p#(set)"},
		{"https://u:p@h.example.com/p?next=https://i.example.com/?tok=1", "https://(set)@h.example.com/p?(set)"},
		{"https://h.example.com/p? and https://h.example.com/q#", "https://h.example.com/p? and https://h.example.com/q#"},
		{"what? #1 of 2", "what? #1 of 2"},
	} {
		got := URLs(tt.in)
		if got != tt.want {
			t.Errorf("URLs(%q) = %q, want %q", tt.in, got, tt.want)
		}
		if again := URLs(got); again != got {
			t.Errorf("URLs(%q) a second time = %q, want it unchanged", got, again)
		}
	}
}

// TestTargetURL holds what is left of a webhook's URL: its scheme and host.
func TestTargetURL(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ in, want string }{
		{"https://hooks.example.com/services/T000/B000/XXXX", "https://hooks.example.com/(set)"},
		{"https://api.example.com/bot123:ABC/sendMessage", "https://api.example.com/(set)"},
		{"https://user01:***@hooks.example.com:8443?token=abc", "https://(set)@hooks.example.com:8443/(set)"},
		{"https://hooks.example.com/", "https://hooks.example.com/"},
		{"https://hooks.example.com", "https://hooks.example.com"},
		{"hooks.example.com/services/T000", "(set)"},
	} {
		if got := TargetURL(tt.in); got != tt.want {
			t.Errorf("TargetURL(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// TestText holds what a task log line loses (a credential) and keeps (a UPID,
// a volume id, a path, a percentage, prose that merely names a token).
func TestText(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ in, want string }{
		{"Authorization: PVEAPIToken=alice@pve!tok01=0a1b2c3d-0000-1111-2222-333344445555", "Authorization: PVEAPIToken=(set)"},
		{"header PBSAPIToken=nexara@pbs!token01:abcdef0123", "header PBSAPIToken=(set)"},
		{"header PBSAPIToken nexara@pbs!token01:abcdef0123 sent", "header PBSAPIToken (set) sent"},
		{"sent Authorization: Bearer abcDEF123456.xyz", "sent Authorization: Bearer (set)"},
		{"login failed: password=hunter2 retrying", "login failed: password=(set) retrying"},
		{"password=ab;cd,ef&gh next", "password=(set) next"},
		{`password="a b c" next`, "password=(set) next"},
		{`body {"secret": "abc 123", "id": 4}`, `body {"secret": (set), "id": 4}`},
		{"access_token=abc client_secret: def smtp_password=ghi", "access_token=(set) client_secret: (set) smtp_password=(set)"},
		{"PBS_PASSWORD=abc aws_secret_access_key=def SecretAccessKey: ghi api_token=jkl", "PBS_PASSWORD=(set) aws_secret_access_key=(set) SecretAccessKey: (set) api_token=(set)"},
		{"running --password hunter2 --verbose", "running --password (set) --verbose"},
		{"stdout: auth(key=AQBabcdefghijklmnop==) done", "stdout: auth(key=(set)) done"},
		{"could not notify via target 'hook01': https://hooks.example.com/services/T000/B000/XXXX failed", "could not notify via target 'hook01' (set)"},
		{`password="unterminated value here`, "password=(set)"},
		{`password="p\"ss word" next`, "password=(set) next"},
		{"running --password 'two words' --verbose", "running --password (set) --verbose"},
		{"run --token-profile p1 now", "run --token-profile (set) now"},
		{"hookscript: nexara@pve!token01=11111111-2222-3333-4444-555555555555 done", "hookscript: nexara@pve!token01=(set) done"},
		{"auth nexara@pbs!ci:abcdef0123 ok", "auth nexara@pbs!ci:(set) ok"},
		{"hook: alice@pve!token01= 0a1b2c3d", "hook: alice@pve!token01= (set)"},
		{"nexara@pve!ci= 0a1b2c3d", "nexara@pve!ci= (set)"},
		{`nexara@pve!ci="0a1b2c3d"`, `nexara@pve!ci="(set)"`},
		{"nexara@pve!token01: 11111111-2222-3333-4444-555555555555", "nexara@pve!token01: (set)"},
		{`{"alice@pve!token01": "abc123"}`, `{"alice@pve!token01": (set)}`},
		{"Error!password: hunter2", "Error!password: (set)"},
		{`'password' => 'x y'`, `'password' => (set)`},
		{"<password>hunter2</password>", "<password>(set)</password>"},
		{"cookie PVEAuthCookie=PVE%3Aroot%40pam%3A65A1B2C3%3A%3Aabc", "cookie PVEAuthCookie=(set)"},
		{"ticket PVE:root@pam:65A1B2C3::c2lnbmF0dXJl ok", "ticket (set) ok"},
		{"PVE:alice@example.com@oidc:65A1B2C3::c2ln and PVEVNC:65A1B2C3::c2ln", "(set) and (set)"},
		{"connect https://h.example.com:8006 ticket PVE:root@pam:65A1B2C3::c2ln", "connect https://h.example.com:8006 ticket (set)"},
		{`{"url":"https://h.example.com:8006","x":"PVE:root@pam:65A1B2C3::c2ln"}`, `{"url":"https://h.example.com:8006","x":"(set)"}`},
		{"get https://alice:my_password=x@h.example.com/f.iso and https://alice:Xyz123secret:abc@h.example.com/f",
			"get https://(set)@h.example.com/f.iso and https://(set)@h.example.com/f"},
		{`alice@pve!tok01 : 0a1b2c3d-1111-2222-3333-444455556666 alice@pve!tok01 :"x"`, `alice@pve!tok01 : (set) alice@pve!tok01 :"(set)"`},
		{"UPID:pve-01:000A1B2C:0123ABCD:67A0B1C2:qmstart:100:password: hunter2", "UPID:pve-01:000A1B2C:0123ABCD:67A0B1C2:qmstart:100:password: (set)"},
		{"UPID:pve-01:000A1B2C:0123ABCD:67A0B1C2:qmstart:100:alice@pve!ci=0a1b2c3d", "UPID:pve-01:000A1B2C:0123ABCD:67A0B1C2:qmstart:100:alice@pve!ci=(set)"},
		{"UPID:pve-01:000A1B2C:0123ABCD:67A0B1C2:qmstart:100:alice@pve!tok01:,bob@pbs!token02:0a1b2c3d", "UPID:pve-01:000A1B2C:0123ABCD:67A0B1C2:qmstart:100:alice@pve!tok01:,bob@pbs!token02:(set)"},
		{"nexara@pbs!0ci:0a1b2c3d", "nexara@pbs!0ci:(set)"},
		{`{"nexara@pve!ci": "0a1b2c3d"} x@pve!tok=abc$X`, `{"nexara@pve!ci": "(set)"} x@pve!tok=(set)`},
		{"nexara@pve!ci: 11111111-2222-3333-4444-555555555555", "nexara@pve!ci: (set)"},
		{"UPID:pve-01:000A1B2C:0123ABCD:67A0B1C2:qmstart:100:alice@pve!token01:0a1b2c3d", "UPID:pve-01:000A1B2C:0123ABCD:67A0B1C2:qmstart:100:alice@pve!token01:(set)"},
		{`{\"password\":\"hunter2\"}`, `{\"password\":(set)}`},
		{`{"https://h.example.com/token": "abc"} Get "https://h.example.com/token": EOF token: abc`, `{"https://h.example.com/token": (set)} Get "https://h.example.com/token": EOF token: (set)`},
		{`<Password type="x">hunter2</Password> <ns:password>x</ns:password>`, `<Password type="x">(set)</Password> <ns:password>(set)</ns:password>`},
		{"Authorization: Basic YWxpY2U6aHVudGVyMg==", "Authorization: Basic (set)"},
		{"run --api_key abc --x", "run --api_key (set) --x"},
		{"key = AQBabcdefghijklmnopqrstuvwxyzABCDEFGHI==", "key = (set)"},
		{"[client.admin]\n\tkey = notTheUsualShape==\nkey: c2VjcmV0\nkey = \"two words here\"", "[client.admin]\n\tkey = (set)\nkey: (set)\nkey = (set)"},
		{`<password type=x>hunter2</password>`, `<password type=x>(set)</password>`},
		{"token.js:hunter2 password.go:12hunter2 password.js = 123456", "token.js:(set) password.go:(set) password.js = (set)"},
		{"secretfile=/etc/ceph/x.secret,secret=abc next", "secretfile=/etc/ceph/x.secret,secret=(set) next"},
		{"<AWSAccessKeyId>AKIAIOSFODNN7EXAMPLE</AWSAccessKeyId>", "<AWSAccessKeyId>(set)</AWSAccessKeyId>"},
		{"download of 'https://u:p@h.example.com/f?sig=a' done", "download of 'https://(set)@h.example.com/f?(set)' done"},
		// What stays: ordinary vzdump, PBS, apt and ceph lines.
		{"UPID:pve-01:000A1B2C:0123ABCD:67A0B1C2:qmstart:100:alice@pve!tok01:", "UPID:pve-01:000A1B2C:0123ABCD:67A0B1C2:qmstart:100:alice@pve!tok01:"},
		{"UPID:pve-01:000A1B2C:0123ABCD:67A0B1C2:qmstart:100:alice@pve!token01: started", "UPID:pve-01:000A1B2C:0123ABCD:67A0B1C2:qmstart:100:alice@pve!token01: started"},
		{"UPID:pve-01:000A1B2C:0123ABCD:67A0B1C2:qmstart:100:alice@pve!token01:) done", "UPID:pve-01:000A1B2C:0123ABCD:67A0B1C2:qmstart:100:alice@pve!token01:) done"},
		{"mount -o name=admin,secretfile=/etc/ceph/admin.secret,conf=/etc/ceph/ceph.conf,fs=cephfs", "mount -o name=admin,secretfile=/etc/ceph/admin.secret,conf=/etc/ceph/ceph.conf,fs=cephfs"},
		{"running --password-file /root/pbs.pw --verbose", "running --password-file /root/pbs.pw --verbose"},
		{"transferred 1.2 GiB of 4.0 GiB (30.00%) to store01:vm-100-disk-0 at /var/lib/vz/dump", "transferred 1.2 GiB of 4.0 GiB (30.00%) to store01:vm-100-disk-0 at /var/lib/vz/dump"},
		{"TASK OK; created API token alice@pve!tok01; no password was set; the token expires", "TASK OK; created API token alice@pve!tok01; no password was set; the token expires"},
		{"INFO: starting new backup job: vzdump 100 --mode snapshot --storage store01 --compress zstd", "INFO: starting new backup job: vzdump 100 --mode snapshot --storage store01 --compress zstd"},
		{"INFO: Starting Backup of VM 100 (qemu)", "INFO: Starting Backup of VM 100 (qemu)"},
		{"INFO: creating Proxmox Backup Server archive 'vm/100/2026-12-01T00:00:00Z'", "INFO: creating Proxmox Backup Server archive 'vm/100/2026-12-01T00:00:00Z'"},
		{"INFO: using fingerprint AA:BB:CC:DD, key encryption disabled, keyfile /etc/pve/priv/store01.enc", "INFO: using fingerprint AA:BB:CC:DD, key encryption disabled, keyfile /etc/pve/priv/store01.enc"},
		{"Get:1 http://deb.example.com/debian trixie InRelease [43.3 kB]", "Get:1 http://deb.example.com/debian trixie InRelease [43.3 kB]"},
		{"adding secret key to keyring for osd.3", "adding secret key to keyring for osd.3"},
		{"pg 1.2f is active+clean, 128 pgs, token bucket full", "pg 1.2f is active+clean, 128 pgs, token bucket full"},
		{"Bearer of bad news", "Bearer of bad news"},
		{"PVE::Storage::Plugin::activate_storage failed", "PVE::Storage::Plugin::activate_storage failed"},
		{"\t/build/internal/auth/token.go:33 +0x25\n\tpassword_lockout.go:761", "\t/build/internal/auth/token.go:33 +0x25\n\tpassword_lockout.go:761"},
		{"at P (https://nexara.example.com/assets/APIKeysPage-ab12.js:1:2345)", "at P (https://nexara.example.com/assets/APIKeysPage-ab12.js:1:2345)"},
		{"token alice@pve!tok01: permission denied", "token alice@pve!tok01: permission denied"},
		{`veeam: Post "https://vbr01.example.com:9419/api/oauth2/token": EOF`, `veeam: Post "https://vbr01.example.com:9419/api/oauth2/token": EOF`},
		{"<token bucket> rate 5/s", "<token bucket> rate 5/s"},
		{"UPID:pve-01:000A1B2C:0123ABCD:67A0B1C2:qmstart:100:alice@pve!ci: 11111111-2222-3333-4444-555555555555", "UPID:pve-01:000A1B2C:0123ABCD:67A0B1C2:qmstart:100:alice@pve!ci: 11111111-2222-3333-4444-555555555555"},
		{"upid=UPID:pve-01:000A1B2C:0123ABCD:67A0B1C2:qmstart:100:alice@pve!token01: started (UPID:pve-01:000A1B2C:0123ABCD:67A0B1C2:qmstart:100:alice@pve!token01:) done",
			"upid=UPID:pve-01:000A1B2C:0123ABCD:67A0B1C2:qmstart:100:alice@pve!token01: started (UPID:pve-01:000A1B2C:0123ABCD:67A0B1C2:qmstart:100:alice@pve!token01:) done"},
	} {
		got := Text(tt.in)
		if got != tt.want {
			t.Errorf("Text(%q) = %q, want %q", tt.in, got, tt.want)
		}
		if again := Text(got); again != got {
			t.Errorf("Text(%q) a second time = %q, want it unchanged", got, again)
		}
	}
}

// TestGuard_TheMaskLeavesLogTextsAlone: the server log's files are masked by Text, messages and
// errors alike. Of "decrypt token: cipher: message authentication failed" they kept
// "decrypt token: (set) message authentication failed", the reason's first word taken for the
// token. Say what became of it before the colon: "token not decrypted: ...".
func TestGuard_TheMaskLeavesLogTextsAlone(t *testing.T) {
	t.Parallel()
	const writers = " Debug Info Warn Error Errorf New NewError InternalError "
	seen := 0
	for _, root := range []string{"../../internal", "../../cmd"} {
		if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, ".sql.go") {
				return err
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			check := func(n ast.Node) bool { // the parts of a "…"+what+"…" too
				if text, ok := n.(*ast.BasicLit); ok && text.Kind == token.STRING {
					seen++
					s, _ := strconv.Unquote(text.Value)
					// Not the example of a DATABASE_URL, masked as a real one is, nor what a command prints.
					if Text(s) != s && !strings.HasPrefix(s, "postgres://user:password@") && !strings.HasPrefix(s, "Usage: ") {
						t.Errorf("%s: the log keeps %q as %q", fset.Position(text.Pos()), s, Text(s))
					}
				}
				return true
			}
			ast.Inspect(file, func(n ast.Node) bool {
				var name string
				switch n := n.(type) {
				case *ast.GenDecl:
					if n.Tok == token.CONST { // a text handed over by name
						ast.Inspect(n, check)
					}
					return true
				case *ast.CallExpr:
					switch fn := n.Fun.(type) {
					case *ast.SelectorExpr:
						name = fn.Sel.Name
					case *ast.Ident:
						name = fn.Name
					}
				}
				if name != "" && strings.Contains(writers, " "+name+" ") {
					ast.Inspect(n, check)
				}
				return true
			})
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if seen < 9000 {
		t.Errorf("only %d texts were seen, of over 10000: the guard no longer finds them", seen)
	}
}
