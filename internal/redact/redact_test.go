package redact

import "testing"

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
		{"could not notify via target 'hook01': https://hooks.example.com/services/T000/B000/XXXX failed", "could not notify via target (set)"},
		{"<AWSAccessKeyId>AKIAIOSFODNN7EXAMPLE</AWSAccessKeyId>", "<AWSAccessKeyId>(set)</AWSAccessKeyId>"},
		{"download of 'https://u:p@h.example.com/f?sig=a' done", "download of 'https://(set)@h.example.com/f?(set)' done"},
		// What stays: ordinary vzdump, PBS, apt and ceph lines.
		{"UPID:pve-01:000A1B2C:0123ABCD:67A0B1C2:qmstart:100:alice@pve!tok01:", "UPID:pve-01:000A1B2C:0123ABCD:67A0B1C2:qmstart:100:alice@pve!tok01:"},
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
