// Package timings notes in the server log how long Nexara's own work takes: the collection
// passes, which grow with what is managed, and the requests, by route. A pass that overruns
// its interval otherwise only makes the next one be left out, and pages go stale with nothing
// to say why. It writes once an hour, and when a support bundle is made; nothing is sent.
package timings

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"math"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// every is how often Run writes.
	every = time.Hour
	// slow is how long a request takes for its route to be named.
	slow = time.Second
	// mostRoutes bounds how many are.
	mostRoutes = 10
)

// Recorder gathers what took how long since it last wrote. A nil *Recorder records nothing,
// and every method takes it.
type Recorder struct {
	logger *slog.Logger
	pool   *pgxpool.Pool // nil in tests

	mu     sync.Mutex
	since  time.Time
	runs   map[run]*tally
	waits  int64 // the pool's counters when it last wrote
	waited time.Duration
}

// run is a kind of work and what it was for: "cluster sync" of a cluster, a request of a route.
type run struct{ work, name string }

const request = "request"

// New makes a Recorder that writes to logger.
func New(logger *slog.Logger, pool *pgxpool.Pool) *Recorder {
	return &Recorder{logger: logger, pool: pool, since: time.Now(), runs: map[run]*tally{}}
}

// Pass records one run of a repeated piece of work.
func (r *Recorder) Pass(work, name string, took time.Duration, failed bool) {
	r.record(run{work, name}, func(t *tally) { t.add(took, failed) })
}

// Skipped records a run that was due and left out, because the last one had not ended.
func (r *Recorder) Skipped(work, name string) {
	r.record(run{work, name}, func(t *tally) { t.skipped++ })
}

// Request records one answered request. The route is its declared path, never the one asked
// for, so that there are only as many as Nexara has.
func (r *Recorder) Request(route string, took time.Duration, failed bool) {
	r.record(run{request, route}, func(t *tally) { t.add(took, failed) })
}

func (r *Recorder) record(what run, note func(*tally)) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.runs[what]
	if t == nil {
		t = &tally{}
		r.runs[what] = t
	}
	note(t)
}

// Run writes once an hour until ctx ends. The process writes the rest itself as it stops.
func (r *Recorder) Run(ctx context.Context) {
	hourly := time.NewTicker(every)
	defer hourly.Stop()
	for {
		select {
		case <-hourly.C:
			r.Log()
		case <-ctx.Done():
			return
		}
	}
}

// Log writes what was recorded since it last did, and starts over: a line for each kind of
// pass, one for the requests and one for the process.
func (r *Recorder) Log() {
	if r == nil {
		return
	}
	// Taken out first: whoever records meanwhile must not wait for the log.
	r.mu.Lock()
	runs, over, process := r.runs, time.Since(r.since), r.process()
	r.runs, r.since = map[run]*tally{}, time.Now()
	r.mu.Unlock()

	line := func(work string, attrs ...any) {
		r.logger.Info("timings", append([]any{"work", work, "over", over.Round(time.Second).String()}, attrs...)...)
	}
	requests := map[string]*tally{}
	for _, what := range slices.SortedFunc(maps.Keys(runs), func(a, b run) int {
		return cmp.Or(cmp.Compare(a.work, b.work), cmp.Compare(a.name, b.name))
	}) {
		if t := runs[what]; what.work == request {
			requests[what.name] = t
		} else {
			line(what.work, append([]any{"name", what.name, "skipped", t.skipped}, t.attrs()...)...)
		}
	}
	if len(requests) > 0 {
		all, named := byRoute(requests)
		line("requests", append(all.attrs(), "slow_or_failed", named)...)
	}
	line("process", process...)
}

// routeTimes is a route in the requests' line.
type routeTimes struct {
	Route    string `json:"route"`
	Count    int    `json:"count"`
	Failed   int    `json:"failed"`
	MedianMS int64  `json:"median_ms"`
	P95MS    int64  `json:"p95_ms"`
	MaxMS    int64  `json:"max_ms"`
}

// byRoute is every request together, and the routes to look at: those a request of which was
// slow or failed, the most failures first, then the slowest.
func byRoute(requests map[string]*tally) (all *tally, named []routeTimes) {
	all, named = &tally{}, []routeTimes{}
	for route, t := range requests {
		all.merge(t)
		if t.longest >= slow || t.failed > 0 {
			named = append(named, routeTimes{route, t.count, t.failed, t.within(0.5), t.within(0.95), t.longest.Milliseconds()})
		}
	}
	slices.SortFunc(named, func(a, b routeTimes) int {
		return cmp.Or(cmp.Compare(b.Failed, a.Failed), cmp.Compare(b.MaxMS, a.MaxMS), cmp.Compare(a.Route, b.Route))
	})
	return all, named[:min(len(named), mostRoutes)]
}

// process is what says whether Nexara itself is short of something: its memory, its
// goroutines, and the times work had to wait for a database connection. The caller holds mu.
func (r *Recorder) process() []any {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	out := []any{"memory_mb", (m.Sys - m.HeapReleased) >> 20, "goroutines", runtime.NumGoroutine()}
	if r.pool != nil {
		s := r.pool.Stat()
		out = append(out, "db_connections_in_use", s.AcquiredConns(), "db_connections_max", s.MaxConns(),
			"db_waits", s.EmptyAcquireCount()-r.waits, "db_waited_ms", (s.EmptyAcquireWaitTime() - r.waited).Milliseconds())
		r.waits, r.waited = s.EmptyAcquireCount(), s.EmptyAcquireWaitTime()
	}
	return out
}

// tally is how long the runs of one thing took. They are counted by how long, in buckets each
// a quarter wider than the one before, so that an hour of requests takes no more room than one.
type tally struct {
	count, failed, skipped int
	longest                time.Duration
	buckets                [64]int // the i-th ends at widen^i ms; the last, at 21 minutes, holds the rest
}

const widen = 1.25

func (t *tally) add(took time.Duration, failed bool) {
	i := 0
	if ms := took.Seconds() * 1000; ms > 1 {
		i = min(int(math.Ceil(math.Log(ms)/math.Log(widen))), len(t.buckets)-1)
	}
	t.buckets[i]++
	t.count++
	t.longest = max(t.longest, took)
	if failed {
		t.failed++
	}
}

func (t *tally) merge(o *tally) {
	for i, n := range o.buckets {
		t.buckets[i] += n
	}
	t.count += o.count
	t.failed += o.failed
	t.longest = max(t.longest, o.longest)
}

// within is the milliseconds that a share of the runs took at most, up to a quarter too many.
func (t *tally) within(share float64) int64 {
	left := int(math.Ceil(share * float64(t.count)))
	for i, n := range t.buckets {
		if left -= n; left <= 0 {
			return min(int64(math.Pow(widen, float64(i))), t.longest.Milliseconds())
		}
	}
	return t.longest.Milliseconds()
}

func (t *tally) attrs() []any {
	return []any{"count", t.count, "failed", t.failed, "median_ms", t.within(0.5), "p95_ms", t.within(0.95), "max_ms", t.longest.Milliseconds()}
}
