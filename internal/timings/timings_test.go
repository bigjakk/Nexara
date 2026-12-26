package timings

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"
)

type logged struct {
	Msg, Work, Name        string
	Count, Failed, Skipped int
	Median                 int64        `json:"median_ms"`
	P95                    int64        `json:"p95_ms"`
	Max                    int64        `json:"max_ms"`
	Named                  []routeTimes `json:"slow_or_failed"`
	MemoryMB               int          `json:"memory_mb"`
}

// TestLog holds what each kind of line says, and that the next ones start over.
func TestLog(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	r := New(slog.New(slog.NewJSONHandler(&out, nil)), nil)
	lines := func() map[string]logged {
		t.Helper()
		out.Reset()
		r.Log()
		got := map[string]logged{}
		for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
			var x logged
			if err := json.Unmarshal([]byte(l), &x); err != nil || x.Msg != "timings" {
				t.Fatalf("line %q: %v", l, err)
			}
			got[x.Work+" "+x.Name] = x
		}
		return got
	}

	for range 95 {
		r.Pass("cluster sync", "cluster01", 800*time.Millisecond, false)
	}
	for range 5 {
		r.Pass("cluster sync", "cluster01", 30*time.Second, true)
	}
	r.Skipped("cluster sync", "cluster01")
	r.Skipped("cluster sync", "cluster02") // still in the pass it began before
	r.Request("GET /fast", 2*time.Millisecond, false)
	r.Request("GET /failed", time.Millisecond, true)
	r.Request("GET /slow", 3*time.Second, false)
	r.Request("GET /slow", 2*time.Millisecond, false)

	got := lines()
	c := got["cluster sync cluster01"]
	if c.Count != 100 || c.Failed != 5 || c.Skipped != 1 || c.Max != 30_000 || c.Median < 800 || c.Median > 1000 || c.P95 != c.Median {
		t.Errorf("cluster01 = %+v, want 100 passes, half of them and 95 in 100 within about 800 ms, 5 failed, 1 skipped", c)
	}
	if c := got["cluster sync cluster02"]; c.Skipped != 1 || c.Count != 0 || c.Max != 0 {
		t.Errorf("cluster02 = %+v, want the skipped pass alone", c)
	}
	q := got["requests "]
	if q.Count != 4 || q.Failed != 1 || q.Max != 3000 || len(q.Named) != 2 || q.Named[0].Route != "GET /failed" ||
		q.Named[1].Route != "GET /slow" || q.Named[1].Count != 2 || q.Named[1].MaxMS != 3000 {
		t.Errorf("requests = %+v, want all 4 counted and the failed route named before the slow one", q)
	}
	if got["process "].MemoryMB == 0 {
		t.Errorf("process = %+v, want its memory", got["process "])
	}

	if again := lines(); len(again) != 1 {
		t.Errorf("a second Log wrote %d lines, want the process alone: the rest starts over", len(again))
	}
	var none *Recorder
	none.Pass("x", "y", time.Second, false) // tests build servers and syncers without one
	none.Log()
}
