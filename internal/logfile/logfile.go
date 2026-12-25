// Package logfile keeps what Nexara logs in files on its data volume, beside the
// container's output: the server log (slog's JSON lines) and the access log. A
// container's own log goes with the container, which every upgrade replaces; these
// files outlive it, so the support bundle (Admin > Logs) can hand them out.
//
// Every line is kept unless Options.KeepFor sets a limit: a log is a series of segments,
// and one that is full is compressed. Only a volume that is nearly full loses its oldest
// segments, and the log says so. Writing never blocks and never fails: a line is copied to
// a bounded queue, and the log's own goroutine masks its secrets and writes it. A slow, full
// or missing disk costs lines in the files, which are counted, never a request.
package logfile

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// queueDepth is how many lines of one log may wait for its writer.
	queueDepth = 4096
	// maxLine is the longest line a file keeps; a longer one leaves a note.
	maxLine = 64 << 10
	// maxBatch is the most the writer gathers before it writes.
	maxBatch = 256 << 10
	// fullSegment is when a segment is full: few enough bytes to compress while lines wait
	// in the queue.
	fullSegment = 8 << 20
	// tidyEvery is how often old segments are looked at, besides when a new one begins.
	tidyEvery = time.Hour
	// lowSpace is what a volume that is not nearly full has free, or a tenth of a smaller one.
	lowSpace = 1 << 30
	// keepAlways is how much of a log, its newest, a nearly full volume never costs.
	keepAlways = 50 << 20
	// longestSegment is how long one segment is written when a retention is set, so that a
	// line outlives it by no more.
	longestSegment = 24 * time.Hour

	// closedNote is a log's last line when the process stopped in good order. The next run
	// says so when it is not there.
	closedNote = "log file closed"
	// retryAfter is how long the writer leaves a file it could not open or write to.
	retryAfter = 10 * time.Second
	// segmentStamp is the time in a segment's name, UTC. The names sort by it, so it is
	// finer than a burst can fill segments.
	segmentStamp = "20060102T150405.000000Z"
)

// Options configures Open.
type Options struct {
	// KeepFor is how long a line is kept; 0 keeps every line.
	KeepFor time.Duration
	// Logger is told when the files cannot be written, and when they can again. It
	// must not write to them itself.
	Logger *slog.Logger
	// CrashOutput has the Go runtime write an unrecovered panic to the server log too.
	// It is process-wide, so only the server's own process sets it.
	CrashOutput bool
}

// Logs is one process's two logs. A nil *Logs keeps none, and every method takes it.
type Logs struct {
	server, access *Log
}

// Open starts keeping both logs under dir. A dir that cannot be written is no error here:
// opts.Logger is told, Problem says why, and the writer keeps trying.
func Open(dir string, opts Options) *Logs {
	l := &Logs{
		server: newLog(dir, serverKind, opts, opts.CrashOutput),
		access: newLog(dir, accessKind, opts, false),
	}
	l.server.start()
	l.access.start()
	return l
}

// Server is the server log: Nexara's own lines, as slog writes them.
func (l *Logs) Server() *Log {
	if l == nil {
		return nil
	}
	return l.server
}

// Access is the access log: one line per HTTP request.
func (l *Logs) Access() *Log {
	if l == nil {
		return nil
	}
	return l.access
}

// Flush waits until every line queued so far is written, and reports false when ctx ends
// first.
func (l *Logs) Flush(ctx context.Context) bool {
	server, access := l.Server().flush(ctx), l.Access().flush(ctx)
	return server && access
}

// Close writes what is queued, until ctx ends, and stops both writers. A line written
// afterwards is dropped.
func (l *Logs) Close(ctx context.Context) {
	l.Server().close(ctx)
	l.Access().close(ctx)
}

// Tee is a writer that gives each line to out and then to log. What out answers is its
// own affair: the log gets the line either way.
func Tee(out io.Writer, log *Log) io.Writer {
	if log == nil {
		return out
	}
	return tee{out: out, log: log}
}

type tee struct {
	out io.Writer
	log *Log
}

func (t tee) Write(p []byte) (int, error) {
	n, err := t.out.Write(p)
	t.log.enqueue(p)
	return n, err
}

// Log is one log's files. A nil *Log keeps nothing.
type Log struct {
	dir          string
	kind         kind
	keepFor      time.Duration
	segmentBytes int64
	keepAlways   int64
	shortBy      func() int64 // what the volume lacks to not be nearly full
	logger       *slog.Logger
	crashOutput  bool

	queue    chan item
	stop     chan struct{}
	stopOnce sync.Once
	stopped  chan struct{} // the writer has
	tidyDue  chan struct{}
	tidied   chan struct{} // the tidier has stopped
	dropped  atomic.Uint64
	problem  atomic.Pointer[string]
	current  atomic.Pointer[string] // the open segment's path, which the tidier leaves alone

	// The rest is the writer goroutine's.
	file    *os.File
	size    int64
	begun   time.Time
	noted   uint64    // how many of dropped the log has a note of
	notes   []byte    // what the log is to say of itself with the next line
	resumed bool      // the first segment of this run has been opened
	retryAt time.Time // no attempt to open a file before this
}

// item is a line to write, or a barrier: written is closed once every line queued
// ahead of it is on disk.
type item struct {
	line    []byte
	written chan struct{}
}

func newLog(dir string, k kind, opts Options, crashOutput bool) *Log {
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &Log{
		dir: dir, kind: k, logger: logger, crashOutput: crashOutput,
		keepFor: opts.KeepFor, segmentBytes: fullSegment, keepAlways: keepAlways,
		shortBy: func() int64 {
			free, size, err := volume(dir)
			if err != nil {
				return 0
			}
			return shortage(free, size)
		},
		queue: make(chan item, queueDepth), stop: make(chan struct{}), stopped: make(chan struct{}),
		tidyDue: make(chan struct{}, 1), tidied: make(chan struct{}),
	}
}

func (l *Log) start() {
	go l.run()
	go l.tidier()
}

// shortage is how many bytes a volume lacks to not be nearly full.
func shortage(free, size uint64) int64 {
	want := min(size/10, lowSpace)
	if free >= want {
		return 0
	}
	return int64(want - free) //nolint:gosec // at most lowSpace
}

// enqueue hands a line to the writer without waiting. The caller may reuse p.
func (l *Log) enqueue(p []byte) {
	if l == nil {
		return
	}
	var line []byte
	if len(p) > maxLine {
		line = l.kind.note(time.Now(), slog.LevelWarn, fmt.Sprintf("a line of %d bytes was left out of the log file", len(p)))
	} else {
		line = slices.Clone(p)
	}
	select {
	case l.queue <- item{line: line}:
	default:
		l.dropped.Add(1)
	}
}

func (l *Log) flush(ctx context.Context) bool {
	if l == nil {
		return true
	}
	it := item{written: make(chan struct{})}
	select {
	case l.queue <- it:
	case <-l.stopped:
		return true
	case <-ctx.Done():
		return false
	}
	select {
	case <-it.written:
	case <-l.stopped:
	case <-ctx.Done():
		return false
	}
	return true
}

func (l *Log) close(ctx context.Context) {
	if l == nil {
		return
	}
	l.stopOnce.Do(func() { close(l.stop) })
	for _, done := range []chan struct{}{l.stopped, l.tidied} {
		select {
		case <-done:
		case <-ctx.Done():
			return // a file half compressed is started over by the next run
		}
	}
}

// Problem is why the log is not being written, "" while it is.
func (l *Log) Problem() string {
	if l == nil {
		return ""
	}
	if p := l.problem.Load(); p != nil {
		return *p
	}
	return ""
}

// run is the writer: the only goroutine that touches the open segment.
func (l *Log) run() {
	defer close(l.stopped)
	var batch []byte
	for {
		select {
		case it := <-l.queue:
			batch = l.drain(batch[:0], it)
		case <-l.stop:
			l.retryAt = time.Time{} // the last chance, so the volume may be back
			l.drain(batch[:0], item{})
			l.write(l.kind.note(time.Now(), slog.LevelInfo, closedNote))
			l.closeSegment()
			return
		}
	}
}

// tidier looks at the older segments in a goroutine of its own, since compressing one would
// keep new lines waiting.
func (l *Log) tidier() {
	defer close(l.tidied)
	hourly := time.NewTicker(tidyEvery)
	defer hourly.Stop()
	for {
		select {
		case <-l.tidyDue:
		case <-hourly.C:
		case <-l.stop:
			return
		}
		l.tidy()
	}
}

// drain writes it and everything queued behind it, in batches, and returns the buffer.
func (l *Log) drain(batch []byte, it item) []byte {
	for {
		if it.line != nil {
			batch = append(batch, l.kind.clean(it.line)...)
		}
		if it.written != nil || int64(len(batch)) >= min(maxBatch, l.segmentBytes) {
			l.write(batch)
			batch = batch[:0]
		}
		if it.written != nil {
			close(it.written)
		}
		select {
		case it = <-l.queue:
		default:
			l.write(batch)
			return batch
		}
	}
}

// write appends b, whole lines, to the current segment, opening the next one when it is
// full, behind what the log has to say of itself: the lines dropped since the last write,
// and the segments removed.
func (l *Log) write(b []byte) {
	if len(b) == 0 {
		return
	}
	if l.file != nil && (l.size >= l.segmentBytes || l.tooLong(l.begun) || gone(l.file)) {
		l.closeSegment()
	}
	if l.file == nil {
		if time.Now().Before(l.retryAt) {
			l.dropped.Add(countLines(b))
			return
		}
		if err := l.openSegment(); err != nil {
			l.fail(b, err)
			return
		}
	}
	missed := l.dropped.Load() - l.noted
	notes := l.notes
	if missed > 0 {
		notes = append(notes, l.kind.note(time.Now(), slog.LevelWarn, fmt.Sprintf("%d lines were left out of the log file", missed))...)
	}
	if len(notes) > 0 {
		b = append(slices.Clone(notes), b...)
	}
	n, err := l.file.Write(b)
	l.size += int64(n)
	if err != nil {
		l.closeSegment() // the next open ends a half-written line
		l.fail(b[n:], err)
		return
	}
	l.noted += missed
	l.notes = nil
	if l.problem.Swap(nil) != nil {
		l.logger.Info("log files: writing again", "log", l.kind.name)
	}
}

// tooLong reports whether a segment begun then has been written for as long as the retention
// lets one be.
func (l *Log) tooLong(begun time.Time) bool {
	return l.keepFor > 0 && time.Since(begun) > longestSegment
}

// gone reports whether f is no longer the file of its name: it was deleted, and what is
// written to it would go with it.
func gone(f *os.File) bool {
	named, err := os.Stat(f.Name()) //nolint:gosec // a segment this package named
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	open, err := f.Stat()
	return err == nil && !os.SameFile(open, named)
}

// take locks a segment for this process to write. It is refused one that another replica is
// writing, or was compressing and has removed since f was opened.
func take(f *os.File) bool {
	return !errors.Is(tryLock(f), errLocked) && !gone(f)
}

// fail counts the lines of b as dropped and leaves the files alone for a while. The
// problem is logged when it starts, not for every line.
func (l *Log) fail(b []byte, err error) {
	l.dropped.Add(countLines(b))
	l.retryAt = time.Now().Add(retryAfter)
	msg := err.Error()
	if l.problem.Swap(&msg) == nil {
		l.logger.Warn("log files: cannot write, so Admin > Logs will miss lines", "log", l.kind.name, "error", err)
	}
}

func countLines(b []byte) uint64 {
	return uint64(bytes.Count(b, []byte{'\n'})) //nolint:gosec // never negative
}

// segment is one file of a log: <log>-<UTC start>-<random>.log, or .log.gz once nobody
// writes it.
type segment struct {
	path       string
	begun      time.Time
	lastWrite  time.Time
	size       int64
	compressed bool
}

// segments lists the log's files, oldest first. A file that is not one of its own is
// left out, so nothing here ever reads or removes it.
func (l *Log) segments() ([]segment, error) {
	entries, err := l.list()
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list the log files: %w", err)
	}
	var out []segment
	for _, e := range entries {
		name, compressed := strings.CutSuffix(e.Name(), ".gz")
		rest, isOurs := strings.CutPrefix(name, l.kind.name+"-")
		stamp, _, hasID := strings.Cut(rest, "-")
		begun, err := time.Parse(segmentStamp, stamp)
		if !isOurs || !hasID || err != nil || filepath.Ext(name) != ".log" || !e.Type().IsRegular() {
			continue
		}
		path := filepath.Join(l.dir, e.Name())
		info, err := e.Info()
		if err != nil && !compressed { // compressed since it was listed
			path, compressed = path+".gz", true
			info, err = os.Stat(path) //nolint:gosec // under DATA_DIR, not user input
		}
		if err != nil {
			continue // removed since it was listed
		}
		// Next to the file it was made from, which is whole, a compressed one is not read.
		if n := len(out); n > 0 && strings.TrimSuffix(out[n-1].path, ".gz")+".gz" == path {
			continue
		}
		out = append(out, segment{path: path, begun: begun, lastWrite: info.ModTime(), size: info.Size(), compressed: compressed})
	}
	return out, nil
}

// list reads the directory, sorted by name, and so by start. A listing is no snapshot: a file
// renamed while it is read, as a compressed one is, can be missed under both names. So it is
// read again when the directory changed meanwhile.
func (l *Log) list() (entries []os.DirEntry, err error) {
	for range 10 {
		before, statErr := os.Stat(l.dir) //nolint:gosec // under DATA_DIR, not user input
		if entries, err = os.ReadDir(l.dir); err != nil || statErr != nil {
			return entries, errors.Join(statErr, err)
		}
		if after, err := os.Stat(l.dir); err != nil || after.ModTime().Equal(before.ModTime()) { //nolint:gosec // under DATA_DIR, not user input
			break
		}
	}
	return entries, nil
}

// openSegment goes on with the newest segment when no other replica is writing it and it
// has room, so a restart adds no file, and begins a new one otherwise. It then tidies the
// older ones.
func (l *Log) openSegment() error {
	if err := os.MkdirAll(l.dir, 0o700); err != nil { //nolint:gosec // under DATA_DIR, not user input
		return fmt.Errorf("create the log directory: %w", err)
	}
	segs, err := l.segments()
	if err != nil {
		return err
	}
	inOrder := true
	if n := len(segs); n > 0 && !segs[n-1].compressed && !l.tooLong(segs[n-1].begun) {
		l.file, l.size, inOrder = reopen(segs[n-1], l.segmentBytes)
		l.begun = segs[n-1].begun
	}
	for range 5 { // another replica can only take a new file in the instant before it is locked
		if l.file != nil {
			break
		}
		var id [4]byte
		_, _ = rand.Read(id[:]) // never fails (crypto/rand)
		now := time.Now()
		name := fmt.Sprintf("%s-%s-%s.log", l.kind.name, now.UTC().Format(segmentStamp), hex.EncodeToString(id[:]))
		f, err := os.OpenFile(filepath.Join(l.dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY|os.O_APPEND, 0o600) //nolint:gosec // under DATA_DIR, not user input
		if err != nil {
			return fmt.Errorf("create a log file: %w", err)
		}
		if take(f) {
			l.file, l.size, l.begun = f, 0, now
		} else {
			_ = f.Close()
		}
	}
	if l.file == nil {
		return errors.New("create a log file: another replica took each one")
	}
	path := l.file.Name()
	l.current.Store(&path)
	if !l.resumed && !inOrder {
		l.notes = append(l.notes, l.kind.note(time.Now(), slog.LevelWarn, "Nexara did not close this log when it last stopped, so lines after the one above may be missing")...)
	}
	l.resumed = true
	if l.crashOutput {
		if err := debug.SetCrashOutput(l.file, debug.CrashOptions{}); err != nil {
			l.logger.Warn("log files: a crash will only be in the container's output", "error", err)
		}
	}
	select {
	case l.tidyDue <- struct{}{}:
	default: // it is due already
	}
	return nil
}

// reopen opens s for more lines, or returns no file when it is full or another replica's.
// inOrder is false when the run that wrote it did not close it.
func reopen(s segment, segmentBytes int64) (f *os.File, size int64, inOrder bool) {
	if s.size >= segmentBytes {
		return nil, 0, true
	}
	f, err := os.OpenFile(s.path, os.O_RDWR|os.O_APPEND, 0o600) //nolint:gosec // a segment this package named
	if err != nil {
		return nil, 0, true
	}
	info, err := f.Stat()
	if err != nil || !take(f) {
		_ = f.Close()
		return nil, 0, true
	}
	size = info.Size()
	tail := make([]byte, min(size, 512))
	if _, err := f.ReadAt(tail, size-int64(len(tail))); err != nil || len(tail) == 0 {
		return f, size, len(tail) == 0
	}
	if tail[len(tail)-1] != '\n' { // killed half-way through a line; end it
		n, _ := f.WriteString("\n")
		size += int64(n)
	}
	last := bytes.TrimRight(tail, "\n")
	return f, size, bytes.Contains(last[bytes.LastIndexByte(last, '\n')+1:], []byte(closedNote))
}

func (l *Log) closeSegment() {
	if l.file == nil {
		return
	}
	if l.crashOutput {
		_ = debug.SetCrashOutput(nil, debug.CrashOptions{}) // its copy of the descriptor holds the lock too
	}
	_ = l.file.Close()
	l.file, l.size = nil, 0
	l.current.Store(nil)
}

// tidy removes the segments older than the retention and, while the volume is nearly full,
// the oldest ones; then it compresses those nobody writes any more. This replica's open
// segment is left alone, and another's is locked. The newest stays as it is until it is full:
// the next run goes on with it.
func (l *Log) tidy() {
	segs, err := l.segments()
	if err != nil {
		return // the next write says why
	}
	newest := ""
	if n := len(segs); n > 0 && segs[n-1].size < l.segmentBytes && !l.tooLong(segs[n-1].begun) {
		newest = segs[n-1].path
	}
	slices.SortStableFunc(segs, func(a, b segment) int { return a.lastWrite.Compare(b.lastWrite) })
	var total int64
	for _, s := range segs {
		total += s.size
	}
	var removedTo time.Time
	// Asked once: some file systems (ZFS, btrfs) show what was freed only seconds later.
	short := l.shortBy()
	for _, s := range segs {
		if open := l.current.Load(); open != nil && *open == s.path {
			continue // not left to the lock, which some network volumes do not have
		}
		tooOld := l.keepFor > 0 && time.Since(s.lastWrite) > l.keepFor
		noRoom := !tooOld && short > 0 && total-s.size >= l.keepAlways
		if (tooOld || noRoom) && removeUnlocked(s.path) {
			total -= s.size
			short -= s.size
			if noRoom {
				removedTo = s.lastWrite
			}
			continue
		}
		if s.compressed || s.path == newest {
			continue
		}
		if err := compress(s.path); err != nil && !errors.Is(err, errLocked) {
			l.logger.Warn("log files: could not compress one", "file", filepath.Base(s.path), "error", err)
		}
	}
	if !removedTo.IsZero() {
		msg := "the log up to " + removedTo.UTC().Format(time.RFC3339) + " was removed, because the data volume is nearly full"
		l.enqueue(l.kind.note(time.Now(), slog.LevelWarn, msg))
		l.logger.Warn("log files: "+msg, "log", l.kind.name)
	}
}

// compress puts a gzip of the segment at path in its place. The segment goes only once the
// whole of it is on disk under its new name, so a crash on the way loses nothing: the next
// tidy starts it over.
func compress(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0) //nolint:gosec // a segment this package named; NFS locks only a file open for writing
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := tryLock(f); errors.Is(err, errLocked) {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600) //nolint:gosec // beside the segment
	if err != nil {
		return err
	}
	zw := gzip.NewWriter(out)
	_, err = io.Copy(zw, f)
	err = errors.Join(err, zw.Close(), out.Sync(), out.Close())
	if err == nil {
		err = os.Chtimes(tmp, info.ModTime(), info.ModTime()) // its last write, not this one
	}
	if err == nil {
		err = os.Rename(tmp, path+".gz")
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Remove(path)
}

func removeUnlocked(path string) bool {
	f, err := os.OpenFile(path, os.O_RDWR, 0) //nolint:gosec // a segment this package named; NFS locks only a file open for writing
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	defer func() { _ = f.Close() }()
	if errors.Is(tryLock(f), errLocked) {
		return false
	}
	return os.Remove(path) == nil
}

// Kept is what a log has on disk.
type Kept struct {
	Bytes int64
	// Since is when the oldest file was begun; zero when there is none.
	Since time.Time
}

// NearlyFull reports whether the volume has so little room left that the oldest segments go.
func (l *Logs) NearlyFull() bool { return l != nil && l.server.shortBy() > 0 }

// Kept reads the size and age of what the log has on disk, every replica's that shares
// the volume included.
func (l *Log) Kept() (Kept, error) {
	if l == nil {
		return Kept{}, nil
	}
	segs, err := l.segments()
	if err != nil || len(segs) == 0 {
		return Kept{}, err
	}
	k := Kept{Since: segs[0].begun}
	for _, s := range segs {
		k.Bytes += s.size
	}
	return k, nil
}

// CopySince writes the lines logged since the given time to w, oldest file first; a zero
// time is everything kept. Call Logs.Flush first to have the latest. A file that cannot be
// read leaves a note in its place: the error is only ever w's.
func (l *Log) CopySince(w io.Writer, since time.Time) error {
	if l == nil {
		return nil
	}
	segs, err := l.segments()
	if err != nil {
		return l.noteUnread(w, err)
	}
	for _, s := range segs {
		if s.lastWrite.Before(since) {
			continue
		}
		if err := l.copySegment(w, s, since); err != nil {
			return err
		}
	}
	return nil
}

func (l *Log) noteUnread(w io.Writer, err error) error {
	msg := "a log file could not be read: " + err.Error()
	if errors.Is(err, fs.ErrNotExist) {
		msg = "a log file was removed while this copy was made: " + err.Error()
	}
	_, werr := w.Write(l.kind.note(time.Now(), slog.LevelWarn, msg))
	return werr
}

// copySegment copies s from its first line at or after since. A line with no time of its own,
// a crash's, is as old as the dated line after it, or the file's last write: the process
// logged nothing between the two, and the line above it can be from long before.
func (l *Log) copySegment(w io.Writer, s segment, since time.Time) error {
	f, err := os.Open(s.path)
	if errors.Is(err, fs.ErrNotExist) && !s.compressed { // compressed since it was listed
		s.path, s.compressed = s.path+".gz", true
		f, err = os.Open(s.path)
	}
	if err != nil {
		return l.noteUnread(w, err)
	}
	defer func() { _ = f.Close() }()
	// As long as it was when listed: a busy log must not keep the copy from ending.
	content := io.LimitReader(f, s.size)
	if s.compressed {
		if content, err = gzip.NewReader(f); err != nil {
			return l.noteUnread(w, fmt.Errorf("%s: %w", filepath.Base(s.path), err))
		}
	}
	r := bufio.NewReaderSize(content, 2*maxLine)
	copying := since.IsZero()
	var undated []byte // the ones since the last dated line, while not copying yet
	for {
		line, err := r.ReadSlice('\n')
		if len(line) > 0 {
			at, dated := l.kind.timeOf(line)
			switch {
			case copying:
			case !dated:
				undated = append(undated, l.kind.onRead(line)...)
			case at.Before(since):
				undated = undated[:0]
			default:
				copying = true
				if _, werr := w.Write(undated); werr != nil {
					return werr
				}
			}
			if copying {
				if _, werr := w.Write(l.kind.onRead(line)); werr != nil {
					return werr
				}
			}
		}
		if err == nil || errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if !copying {
			if _, werr := w.Write(undated); werr != nil {
				return werr
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		return l.noteUnread(w, fmt.Errorf("%s: %w", filepath.Base(s.path), err))
	}
}
