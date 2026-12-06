package proxmox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestParseBlockJobs pins the readings of QEMU's `info block-jobs` lines
// (block/monitor/block-hmp-cmds.c hmp_info_block_jobs), and that a line of
// any other shape is kept rather than dropped.
func TestParseBlockJobs(t *testing.T) {
	t.Parallel()
	mirror := BlockJob{Type: "mirror", Device: "mirror-scsi0", Completed: 1073741824, Total: 34359738368}
	for _, tt := range []struct {
		name string
		out  string
		want BlockJobs
	}{
		{"none", "No active jobs\n", BlockJobs{Jobs: []BlockJob{}, Unparsed: []string{}}},
		{"empty", "", BlockJobs{Jobs: []BlockJob{}, Unparsed: []string{}}},
		{"mirror", "Type mirror, device mirror-scsi0: Completed 1073741824 of 34359738368 bytes, speed limit 0 bytes/s\n",
			BlockJobs{Jobs: []BlockJob{mirror}, Unparsed: []string{}}},
		{"several, CRLF", "Type mirror, device mirror-scsi0: Completed 1073741824 of 34359738368 bytes, speed limit 0 bytes/s\r\n" +
			"Streaming device drive-virtio1: Completed 5 of 10 bytes, speed limit 1048576 bytes/s\r\n" +
			"Type backup, device drive-scsi1: Completed 0 of 20 bytes, speed limit 0 bytes/s\r\n",
			BlockJobs{Jobs: []BlockJob{mirror,
				{Type: "stream", Device: "drive-virtio1", Completed: 5, Total: 10, SpeedLimit: 1048576},
				{Type: "backup", Device: "drive-scsi1", Total: 20}}, Unparsed: []string{}}},
		{"unknown line", "A line QEMU has never printed\n",
			BlockJobs{Jobs: []BlockJob{}, Unparsed: []string{"A line QEMU has never printed"}}},
	} {
		if got := parseBlockJobs(tt.out); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: parseBlockJobs = %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

// TestGetBlockJobsSendsTheFixedCommand pins the one request GetBlockJobs
// makes: the VM's monitor, with `info block-jobs` and nothing else.
func TestGetBlockJobsSendsTheFixedCommand(t *testing.T) {
	t.Parallel()
	got := requireSentOnce(t, func(c *Client) error {
		_, err := c.GetBlockJobs(context.Background(), "pve-01", 101)
		return err
	})
	if got.method != "POST" || got.path != "/api2/json/nodes/pve-01/qemu/101/monitor" ||
		len(got.form) != 1 || got.form.Get("command") != "info block-jobs" {
		t.Errorf("sent %+v, want one POST of command=info block-jobs to the VM's monitor", got)
	}
}

// TestGetBlockJobsReadsPVEsErrorText pins how a failure comes back: qemu-server
// answers it with 200 and "ERROR: ..." text, which must read as the refusal it
// is — a stopped VM as not running — and never as a line QEMU printed.
func TestGetBlockJobsReadsPVEsErrorText(t *testing.T) {
	t.Parallel()
	srv, _ := newRecordingServer(t, `{"data":"ERROR: VM 101 not running\n"}`)
	_, err := newTestClient(t, srv.URL).GetBlockJobs(context.Background(), "pve-01", 101)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || !IsGuestNotRunningError(err) {
		t.Errorf("err = %v, want an *APIError that reads as not running", err)
	}
}

// RunMonitorCommand (which sends a caller's command) is called only by the
// monitor handler, and postMonitor (which sends it unchecked) only here: the
// class table is the one way in. Calls elsewhere are what this fails on.
func TestMonitorCallersAreTheHandlerAlone(t *testing.T) {
	t.Parallel()
	allowed := map[string]string{
		".RunMonitorCommand(": filepath.Join("internal", "api", "handlers", "monitor.go"),
		"postMonitor(":        filepath.Join("internal", "proxmox", "client_monitor.go"),
	}
	seen := 0
	err := filepath.WalkDir(filepath.Join("..", ".."), func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", ".git", "frontend", "wt":
				return filepath.SkipDir
			}
			// A nested checkout (a worktree copy) has its own .git.
			if _, err := os.Stat(filepath.Join(path, ".git")); err == nil && path != filepath.Join("..", "..") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(filepath.Join("..", ".."), path)
		for call, home := range allowed {
			if strings.Contains(string(src), call) {
				seen++
				if rel != home {
					t.Errorf("%s calls %s, which only %s may", rel, call, home)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen < 2 {
		t.Errorf("found %d of the two call sites, so this guard read nothing", seen)
	}
}

// RunMonitorCommand sends a help/info or Sys.Modify command verbatim and
// refuses a root-only, unlisted or malformed one unsent, in Proxmox's words;
// "x/4x" is a name of its own, which Proxmox lists nowhere.
func TestRunMonitorCommandSendsOnlyListedClasses(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		command string
		want    string // the refusal; empty = sent
	}{
		{"info version", ""},
		{"  stop", ""},
		{"system_reset", ""},
		{"migrate -d exec:cat", "root-only command 'migrate'"},
		{"device_add usb-host", "root-only command 'device_add'"},
		{"x/4x 0", "command 'x/4x' non-existent or not assigned a required permission yet, limiting to root user"},
		{"frobnicate", "command 'frobnicate' non-existent or not assigned a required permission yet, limiting to root user"},
		{"stop\ndevice_add x", "the monitor command must be one line of text"},
		{"gpa2hpa 0", "root-only command 'gpa2hpa'"},
		{"stop\u00a0x", "command 'stop\u00a0x' non-existent or not assigned a required permission yet, limiting to root user"},
		{"   ", "no command specified"},
	} {
		srv, seen := newRecordingServer(t, `{"data":"QEMU 9.2\n"}`)
		out, err := newTestClient(t, srv.URL).RunMonitorCommand(context.Background(), "pve-01", 101, tt.command)
		var refused *MonitorRefusedError
		switch {
		case tt.want == "" && (err != nil || out != "QEMU 9.2\n" || len(*seen) != 1 || (*seen)[0].form.Get("command") != tt.command):
			t.Errorf("%q: out=%q err=%v sent=%d, want one send of the command", tt.command, out, err, len(*seen))
		case tt.want != "" && (!errors.As(err, &refused) || refused.Message != tt.want || len(*seen) != 0):
			t.Errorf("%q: err=%v sent=%d, want %q unsent", tt.command, err, len(*seen), tt.want)
		}
	}
}

// ClassifyHMPCommand reads the class table as transcribed from qemu-server's
// HMPPerms.pm: its 119 names, 3 help/info, 68 Sys.Modify and 48 root-only.
func TestHMPClassCounts(t *testing.T) {
	t.Parallel()
	counts := map[HMPClass]int{}
	for _, class := range hmpCommandPerms {
		counts[class]++
	}
	if counts[HMPNone] != 3 || counts[HMPModify] != 68 || counts[HMPRoot] != 48 || len(hmpCommandPerms) != 119 {
		t.Errorf("class counts = %v, want 3 none, 68 modify, 48 root", counts)
	}
}

// An answer over 1 MiB comes back cut, with its marker; a key that is not QEMU's
// spelling never reaches Proxmox, and the refusal does not repeat it.
func TestMonitorOutputIsBoundedAndKeysAreShapeChecked(t *testing.T) {
	t.Parallel()
	srv, _ := newRecordingServer(t, `{"data":"`+strings.Repeat("a", 2<<20)+`"}`)
	out, err := newTestClient(t, srv.URL).RunMonitorCommand(context.Background(), "pve-01", 101, "info registers")
	if err != nil || len(out) > 1<<20+32 || !strings.HasSuffix(out, "(cut at 1 MiB)\n") {
		t.Errorf("len=%d err=%v tail=%q, want a cut answer with the marker", len(out), err, out[max(0, len(out)-20):])
	}
	for _, key := range []string{"ctrl-alt-delete 5000", "a\nstop", "", "pa55 word"} {
		srv, seen := newRecordingServer(t, `{"data":null}`)
		err := newTestClient(t, srv.URL).SendKey(context.Background(), "pve-01", 101, key)
		if !errors.Is(err, ErrInvalidInput) || len(*seen) != 0 || (key != "" && strings.Contains(err.Error(), key[:4])) {
			t.Errorf("key %q: err=%v sent=%d, want a refusal without the key, unsent", key, err, len(*seen))
		}
	}
}
