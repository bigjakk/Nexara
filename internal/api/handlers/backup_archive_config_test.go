package handlers

import "testing"

// Only a line whose key is one of the masked keys loses its value; a key that
// merely contains the word, and any other line, is left as it is. A raw LXC key
// is read as pve-container reads it, before ":" or "=": a container's env is in
// its config file, and so in its backup, as lxc.environment.runtime lines, and
// a hand-written one as lxc.environment or lxc.environment.hooks lines.
func TestMaskArchiveConfig(t *testing.T) {
	t.Parallel()
	keys := append([]string{"cipassword"}, containerEnvKeys...)
	for _, tc := range []struct{ in, want string }{
		{"cipassword: Passw0rd", "cipassword: **********"},
		{"name: linux07\ncipassword: $5$abc$def\nostype: l26", "name: linux07\ncipassword: **********\nostype: l26"},
		{"hostname: linux02\nenv: DB_PASSWORD=Passw0rd", "hostname: linux02\nenv: **********"},
		{"lxc.environment.runtime: DB_PASSWORD=Passw0rd\nlxc.environment.runtime = DB_USER=app\n" +
			"lxc.environment.runtime=TERM=linux\nlxc.environment.runtime\v= DB_HOST=db01",
			"lxc.environment.runtime: **********\nlxc.environment.runtime: **********\n" +
				"lxc.environment.runtime: **********\nlxc.environment.runtime: **********"},
		{"lxc.environment: API_TOKEN=s3cret\nlxc.environment.hooks = HOOK_TOKEN=s3cret\nlxc.environment.runtimes: kept",
			"lxc.environment: **********\nlxc.environment.hooks: **********\nlxc.environment.runtimes: kept"},
		{"#notes about cipassword: kept\ndescription: cipassword: kept", "#notes about cipassword: kept\ndescription: cipassword: kept"},
	} {
		if got := maskArchiveConfig(tc.in, keys); got != tc.want {
			t.Errorf("maskArchiveConfig(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
