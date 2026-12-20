package main

import (
	"bytes"
	"strings"
	"testing"
)

// TestRunSubcommand_RefusesWhatIsNoSubcommand: a first argument that names no subcommand
// is answered with the usage and exit 2 instead of starting a second server, and
// reset-password's own usage errors before it reads any configuration.
func TestRunSubcommand_RefusesWhatIsNoSubcommand(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		args   []string
		code   int
		stderr string
	}{
		{[]string{"serve"}, 2, "nexara: unknown command \"serve\"\n\nUsage: nexara [command]"},
		{[]string{"--port=8080"}, 2, "Usage: nexara [command]"},
		{[]string{"reset-password"}, 2, "give exactly one email address"},
		{[]string{"reset-password", "alice@example.com", "bob@example.com"}, 2, "give exactly one email address"},
		{[]string{"reset-password", "--disable-2fa", "-h"}, 0, "Usage: nexara reset-password"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			if code := runSubcommand(tc.args[0], tc.args[1:], &stdout, &stderr); code != tc.code {
				t.Errorf("exit %d, want %d", code, tc.code)
			}
			if !strings.Contains(stderr.String(), tc.stderr) || stdout.Len() != 0 {
				t.Errorf("stdout %q, stderr %q: want nothing on stdout and %q on stderr", stdout.String(), stderr.String(), tc.stderr)
			}
		})
	}
}
