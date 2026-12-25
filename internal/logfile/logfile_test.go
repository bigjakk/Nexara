package logfile

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func serverLine(at time.Time, msg string) string {
	return fmt.Sprintf(`{"time":%q,"level":"INFO","msg":%q}`, at.Format(time.RFC3339Nano), msg) + "\n"
}

// logged writes lines to dir's server log as one run of the server does, in segments of
// segmentBytes.
func logged(t *testing.T, dir string, segmentBytes int64, lines ...string) {
	t.Helper()
	l := newLog(dir, serverKind, Options{}, false)
	l.segmentBytes = segmentBytes
	l.start()
	for _, line := range lines {
		l.enqueue([]byte(line))
		l.flush(t.Context()) // so each batch is one line, and segments fill as they would over days
	}
	l.close(t.Context())
}

func copied(t *testing.T, l *Log, since time.Time) string {
	t.Helper()
	var b bytes.Buffer
	if err := l.CopySince(&b, since); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func reader(dir string, k kind) *Log { return &Log{dir: dir, kind: k} }

func TestLog_KeepsEveryLineAcrossRestartsAndSegments(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "logs")
	now := time.Now()
	want := append(make([]string, 0, 202), serverLine(now, "first run"), serverLine(now, "second run"))
	logged(t, dir, 1000, want[0])
	logged(t, dir, 1000, want[1])
	l := reader(dir, serverKind)
	if segs, _ := l.segments(); len(segs) != 1 {
		t.Fatalf("a restart left %d files, want the first one continued", len(segs))
	}
	stranger := filepath.Join(dir, "server-notes.log")
	if err := os.WriteFile(stranger, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := range 200 {
		want = append(want, serverLine(now, fmt.Sprintf("line %03d", i)))
	}
	logged(t, dir, 1000, want[2:]...)

	newLog(dir, serverKind, Options{}, false).tidy() // the ones the last run had not come to
	var got strings.Builder
	for line := range strings.Lines(copied(t, l, time.Time{})) {
		if !strings.Contains(line, closedNote) {
			got.WriteString(line)
		}
	}
	if got.String() != strings.Join(want, "") {
		t.Errorf("want every line once, in order; got:\n%s", got.String())
	}
	segs, _ := l.segments()
	if len(segs) < 10 || segs[len(segs)-1].compressed || slices.ContainsFunc(segs[:len(segs)-1], func(s segment) bool { return !s.compressed }) {
		t.Errorf("%d files, want the lines spread over many, all but the newest compressed: %+v", len(segs), segs)
	}
	if _, err := os.Stat(stranger); err != nil {
		t.Errorf("a file that is not a segment was touched: %v", err)
	}
}

// aged writes one file of a line for each age, oldest first, last written that long ago.
func aged(t *testing.T, dir string, ages ...time.Duration) {
	t.Helper()
	for _, age := range ages {
		at := time.Now().Add(-age)
		path := filepath.Join(dir, "server-"+at.UTC().Format(segmentStamp)+"-00000000.log")
		if err := os.WriteFile(path, []byte(serverLine(at, "from "+age.String())), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
}

// What goes: nothing by default, what the retention says, and of a volume that is nearly full
// the oldest files down to what always stays. The last is said in the log.
func TestLog_TidyRemovesOnlyWhatItMust(t *testing.T) {
	t.Parallel()
	const day = 24 * time.Hour
	for _, tc := range []struct {
		name    string
		keepFor time.Duration
		short   int64 // what the volume lacks
		want    []time.Duration
		says    bool
	}{
		{"by default", 0, 0, []time.Duration{400 * day, 30 * day, 8 * day, day}, false},
		{"a week's retention", 7 * day, 0, []time.Duration{day}, false},
		{"a volume short of a little", 0, 1, []time.Duration{30 * day, 8 * day, day}, true},
		{"a volume short of a lot", 0, 1 << 40, []time.Duration{8 * day, day}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			aged(t, dir, 400*day, 30*day, 8*day, day)
			l := newLog(dir, serverKind, Options{KeepFor: tc.keepFor}, false)
			l.shortBy = func() int64 { return tc.short } // the same each time, as ZFS answers for seconds
			segs, _ := l.segments()
			l.keepAlways = segs[2].size + segs[3].size
			l.tidy()
			l.drain(nil, item{line: []byte(serverLine(time.Now(), "and on"))}) // and what tidy queued
			l.closeSegment()

			got := copied(t, l, time.Time{})
			for _, age := range []time.Duration{400 * day, 30 * day, 8 * day, day} {
				if strings.Contains(got, "from "+age.String()+`"`) != slices.Contains(tc.want, age) {
					t.Errorf("the file of %v ago: want kept %v; log:\n%s", age, slices.Contains(tc.want, age), got)
				}
			}
			if strings.Contains(got, "nearly full") != tc.says || !strings.Contains(got, "and on") {
				t.Errorf("want the log to say why lines went: %v; log:\n%s", tc.says, got)
			}
		})
	}
}

func TestShortage(t *testing.T) {
	t.Parallel()
	const gib = 1 << 30
	for _, tc := range []struct {
		name       string
		free, size uint64
		want       int64
	}{
		{"a big volume with room", 2 * gib, 200 * gib, 0},
		{"a big volume under a gigabyte", gib - 5, 200 * gib, 5},
		{"a small volume with a tenth free", gib / 10, gib, 0},
		{"a small volume with less", gib/10 - 7, gib, 7},
		{"one that does not say", 0, 0, 0},
	} {
		if got := shortage(tc.free, tc.size); got != tc.want {
			t.Errorf("%s: shortage(%d, %d) = %d, want %d", tc.name, tc.free, tc.size, got, tc.want)
		}
	}
	if free, size, err := volume(t.TempDir()); err == nil && free > size {
		t.Errorf("volume = %d free of %d", free, size)
	}
}

// Lines still queued when a process is killed are gone, and so is the count of them. The next
// run cannot say how many, but it says that there may have been some; not after a clean stop.
func TestLog_SaysWhenTheLastRunDidNotCloseIt(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	killed := newLog(dir, serverKind, Options{}, false)
	killed.write([]byte(serverLine(time.Now(), "killed after this")))
	killed.closeSegment() // as the kernel does
	logged(t, dir, fullSegment, serverLine(time.Now(), "second run"))
	logged(t, dir, fullSegment, serverLine(time.Now(), "third run"))
	got := copied(t, killed, time.Time{})
	if strings.Count(got, "did not close this log") != 1 || strings.Index(got, "did not close") > strings.Index(got, "second run") {
		t.Errorf("want one note, before the second run's line:\n%s", got)
	}
}

// With a retention, a file is begun each day, so its oldest line does not stay for as long as
// a quiet log takes to fill it.
func TestLog_BeginsAFileADayWithARetention(t *testing.T) {
	t.Parallel()
	for keepFor, want := range map[time.Duration]int{0: 1, 720 * time.Hour: 2} {
		dir := t.TempDir()
		aged(t, dir, 25*time.Hour) // the file the last run was writing
		l := newLog(dir, serverKind, Options{KeepFor: keepFor}, false)
		l.write([]byte(serverLine(time.Now(), "today")))
		l.closeSegment()
		if segs, _ := l.segments(); len(segs) != want {
			t.Errorf("kept for %v: %d files, want %d", keepFor, len(segs), want)
		}
	}
}

func TestLog_FlushSaysWhenItGaveUp(t *testing.T) {
	t.Parallel()
	l := newLog(t.TempDir(), serverKind, Options{}, false) // whose writer never starts
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if l.flush(ctx) {
		t.Error("flush reported lines written that were not")
	}
}

// A download lists the files and then reads them, and each can be compressed in between; a
// process killed while compressing leaves the original beside the copy. Neither may lose a
// line or give it twice, and a copy keeps its last write, which the time range goes by.
func TestLog_CompressingLosesAndDoublesNothing(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	aged(t, dir, 48*time.Hour)
	l := newLog(dir, serverKind, Options{}, false)
	listed, _ := l.segments()
	original, _ := os.ReadFile(listed[0].path)
	if err := compress(listed[0].path); err != nil {
		t.Fatal(err)
	}
	var late bytes.Buffer
	if err := l.copySegment(&late, listed[0], time.Time{}); err != nil || late.String() != string(original) {
		t.Errorf("a file compressed after it was listed = %q, %v, want its line", late.String(), err)
	}
	if segs, _ := l.segments(); len(segs) != 1 || segs[0].lastWrite.Sub(listed[0].lastWrite).Abs() > time.Second {
		t.Errorf("the copy = %+v, want the original's last write %v", segs, listed[0].lastWrite)
	}

	if err := os.WriteFile(listed[0].path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := copied(t, l, time.Time{}); got != string(original) {
		t.Errorf("a file beside its copy = %q, want its line once", got)
	}
	l.segmentBytes = 1 // so it counts as full, not as the one to go on with
	l.tidy()
	if segs, _ := l.segments(); len(segs) != 1 || !segs[0].compressed || copied(t, l, time.Time{}) != string(original) {
		t.Errorf("after the next tidy: %+v, want the copy alone", segs)
	}
}

// Two replicas on one volume: neither takes over or prunes the file the other writes.
func TestLog_LeavesAnotherReplicasFileAlone(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	first := Open(dir, Options{})
	defer first.Close(t.Context())
	first.Server().enqueue([]byte(serverLine(time.Now(), "from the first replica")))
	first.Flush(t.Context())
	firstFile, _ := first.Server().segments()

	logged(t, dir, 200, slices.Repeat([]string{serverLine(time.Now(), "from the second replica")}, 100)...)

	first.Server().enqueue([]byte(serverLine(time.Now(), "the first again")))
	first.Flush(t.Context())
	own, err := os.ReadFile(firstFile[0].path)
	if err != nil || !bytes.Contains(own, []byte("from the first replica")) || !bytes.Contains(own, []byte("the first again")) ||
		bytes.Contains(own, []byte("second replica")) {
		t.Errorf("the first replica's file = %v:\n%s\nwant its own lines, all of them", err, own)
	}
}

// fatal logs why the process ends and then relies on Close: nothing queued may be lost,
// whichever way the writer's select falls, so it is tried until both ways have come up.
func TestLog_CloseWritesWhatIsQueued(t *testing.T) {
	t.Parallel()
	for range 30 {
		l := newLog(t.TempDir(), serverKind, Options{}, false)
		l.enqueue([]byte(serverLine(time.Now(), "why it ended")))
		close(l.stop)
		l.run()
		if got := copied(t, l, time.Time{}); !strings.Contains(got, "why it ended") {
			t.Fatal("the last line was lost")
		}
	}
}

// Someone who clears the directory of a running server loses the old lines, not the new ones.
func TestLog_GoesOnWhenItsFileIsDeleted(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logs := Open(dir, Options{})
	defer logs.Close(t.Context())
	logs.Server().enqueue([]byte(serverLine(time.Now(), "before")))
	logs.Flush(t.Context())
	segs, _ := logs.Server().segments()
	if len(segs) != 1 || os.Remove(segs[0].path) != nil {
		t.Fatalf("segments = %+v, want one to delete", segs)
	}
	logs.Server().enqueue([]byte(serverLine(time.Now(), "after")))
	logs.Flush(t.Context())
	if got := copied(t, logs.Server(), time.Time{}); !strings.Contains(got, `"after"`) {
		t.Errorf("the line logged after the file was deleted is gone:\n%s", got)
	}
}

func TestCopySince(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	access := func(at time.Time, path string) string {
		return at.Format(AccessTime) + " | 200 | 1ms | 192.0.2.10 | id | - | GET " + path + "\n"
	}
	const crash = "panic: login with password=hunter2\n\ngoroutine 1 [running]:\n"
	const oldCrash = "panic: an older one\n"
	for _, tc := range []struct {
		name          string
		kind          kind
		file          string
		since         time.Time
		want, wantNot []string
	}{
		{"server log from a time on, a crash with the restart after it", serverKind,
			serverLine(at, "older") + oldCrash + serverLine(at, "old") + crash + serverLine(at.Add(time.Hour), "new"), at.Add(time.Minute),
			[]string{"panic: login with password=(set)", "goroutine 1 [running]:", `"new"`}, []string{`"old"`, "hunter2", "an older one"}},
		{"a crash nothing followed, long after the line above it", serverKind,
			serverLine(at, "old") + crash, at.Add(time.Minute), []string{"goroutine 1 [running]:"}, []string{`"old"`}},
		{"access log from a time on", accessKind,
			access(at, "/old") + access(at.Add(time.Hour), "/new"), at.Add(time.Hour), []string{"/new"}, []string{"/old"}},
		{"everything", accessKind, access(at, "/old") + access(at.Add(time.Hour), "/new"), time.Time{}, []string{"/old", "/new"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			name := tc.kind.name + "-20260102T030000.000000Z-00000000.log"
			if err := os.WriteFile(filepath.Join(dir, name), []byte(tc.file), 0o600); err != nil {
				t.Fatal(err)
			}
			got := copied(t, reader(dir, tc.kind), tc.since)
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("missing %q in:\n%s", w, got)
				}
			}
			for _, w := range tc.wantNot {
				if strings.Contains(got, w) {
					t.Errorf("%q should not be in:\n%s", w, got)
				}
			}
		})
	}
}

// One file that cannot be read must not cost the others, nor the rest of the bundle.
func TestCopySince_SaysWhatItCouldNotRead(t *testing.T) {
	t.Parallel()
	notADir := filepath.Join(t.TempDir(), "logs")
	if err := os.WriteFile(notADir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := copied(t, reader(notADir, accessKind), time.Time{}); !strings.Contains(got, "could not be read") {
		t.Errorf("an unreadable directory = %q, want a note", got)
	}
	var removed bytes.Buffer
	if err := reader("", serverKind).copySegment(&removed, segment{path: filepath.Join(t.TempDir(), "x.log")}, time.Time{}); err != nil ||
		!strings.Contains(removed.String(), "was removed while this copy was made") {
		t.Errorf("a file removed after it was listed = %q, %v, want a note", removed.String(), err)
	}

	if os.Getuid() == 0 {
		t.Skip("root reads a file whatever its mode")
	}
	dir := t.TempDir()
	for name, mode := range map[string]os.FileMode{"server-20260102T030000.000000Z-00000000.log": 0, "server-20260102T040000.000000Z-00000000.log": 0o600} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(serverLine(time.Now(), "in "+name)), mode); err != nil {
			t.Fatal(err)
		}
	}
	got := copied(t, reader(dir, serverKind), time.Time{})
	if !strings.Contains(got, "could not be read") || !strings.Contains(got, "in server-20260102T040000") {
		t.Errorf("want a note for the first file and the second one's line:\n%s", got)
	}
}

// Each line goes through slog, so the escaping is the real one. A mask that broke the
// JSON, or stopped at an escaped quote, fails here.
func TestCleanJSON(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		args []any
		want map[string]any // the attributes afterwards
	}{
		{"nothing to mask", []any{"node", "pve-01", "n", 3}, map[string]any{"node": "pve-01", "n": 3.0}},
		{"a secret in a text, and the attribute after it", []any{"error", `login: password="my secret" refused`, "node", "pve-01"},
			map[string]any{"error": "login: password=(set) refused", "node": "pve-01"}},
		{"a URL's credentials", []any{"url", "https://alice:hunter2@192.0.2.1/x?sig=abc"},
			map[string]any{"url": "https://(set)@192.0.2.1/x?(set)"}},
		{"attributes named for a secret, but not an id", []any{"api_token", "abc", "token_id", "alice@pve!t1", "secret_file", "/run/x"},
			map[string]any{"api_token": "(set)", "token_id": "alice@pve!t1", "secret_file": "/run/x"}},
		{"inside a group", []any{slog.Group("cfg", "password", "hunter2", "port", 25)},
			map[string]any{"cfg": map[string]any{"password": "(set)", "port": 25.0}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var line bytes.Buffer
			slog.New(slog.NewJSONHandler(&line, nil)).Info("message", tc.args...)
			cleaned := cleanJSON(line.Bytes())
			var got map[string]any
			if err := json.Unmarshal(cleaned, &got); err != nil {
				t.Fatalf("not JSON any more: %v\n%s", err, cleaned)
			}
			if got["msg"] != "message" || !bytes.HasSuffix(cleaned, []byte("}\n")) {
				t.Errorf("the rest of the line changed: %s", cleaned)
			}
			for k, want := range tc.want {
				if fmt.Sprint(got[k]) != fmt.Sprint(want) {
					t.Errorf("%s = %v, want %v", k, got[k], want)
				}
			}
		})
	}
}

// A directory that cannot be written loses lines, says so once, and is noted in the log
// when writing works again. The writer is driven by hand, so nothing here waits.
func TestLog_CountsWhatItCouldNotWrite(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "logs")
	if err := os.WriteFile(dir, nil, 0o600); err != nil { // a file where the directory goes
		t.Fatal(err)
	}
	var told bytes.Buffer
	l := newLog(dir, serverKind, Options{Logger: slog.New(slog.NewTextHandler(&told, nil))}, false)

	l.write([]byte(serverLine(time.Now(), "lost")))
	l.write([]byte(serverLine(time.Now(), "lost too")))
	if l.Problem() == "" || strings.Count(told.String(), "cannot write") != 1 {
		t.Errorf("problem = %q, told:\n%s\nwant one warning", l.Problem(), told.String())
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	close(l.stop) // the last chance to say so: not one to wait out retryAfter
	l.run()
	if got := copied(t, l, time.Time{}); l.Problem() != "" || !strings.Contains(got, "2 lines were left out") {
		t.Errorf("problem = %q, log:\n%s\nwant the gap noted", l.Problem(), got)
	}
}

const crashDirEnv = "NEXARA_TEST_CRASH_DIR"

// A process that dies of a panic leaves the panic at the end of the server log.
func TestCrashOutputReachesTheServerLog(t *testing.T) {
	if dir := os.Getenv(crashDirEnv); dir != "" {
		logs := Open(dir, Options{CrashOutput: true})
		logs.Server().enqueue([]byte(serverLine(time.Now(), "about to crash")))
		logs.Flush(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); panic("boom") }()
		<-done
		select {}
	}
	// Not parallel: until it execs, the child holds copies of the other tests' locked files.
	dir := t.TempDir()
	child := exec.Command(os.Args[0], "-test.run=^TestCrashOutputReachesTheServerLog$", "-test.count=1")
	child.Env = append(os.Environ(), crashDirEnv+"="+dir)
	if out, err := child.CombinedOutput(); err == nil {
		t.Fatalf("the child did not crash:\n%s", out)
	}
	got := copied(t, reader(dir, serverKind), time.Time{})
	if !strings.Contains(got, "about to crash") || !strings.Contains(got, "panic: boom") {
		t.Errorf("the crash is not in the log:\n%s", got)
	}
}
