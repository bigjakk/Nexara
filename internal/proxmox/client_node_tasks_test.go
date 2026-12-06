package proxmox

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// pagedTasksServer answers a node's task list the way Tasks.pm does: the
// slice from start, at most limit, with total counting every match.
func pagedTasksServer(t *testing.T, all []string) (*httptest.Server, *[]string) {
	t.Helper()
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.RawQuery)
		start, _ := strconv.Atoi(r.URL.Query().Get("start"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		end := min(start+limit, len(all))
		if start > end {
			start = end
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[` + strings.Join(all[start:end], ",") + `],"total":` + strconv.Itoa(len(all)) + `}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

func taskRows(n int) []string {
	rows := make([]string, n)
	for i := range rows {
		rows[i] = `{"upid":"UPID:pve-01:0000000` + strconv.Itoa(i%10) + `:00000001:6700` + strconv.Itoa(1000+i) + `:qmstart:` + strconv.Itoa(100+i) + `:alice@pve:","starttime":` + strconv.Itoa(1700000000+i) + `}`
	}
	return rows
}

// A node that started more tasks than one page holds between two passes loses
// none: GetNodeTasks reads on until a short page (two full pages and a short one).
func TestGetNodeTasksReadsEveryPage(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name         string
		count, pages int
	}{
		{"a short first page", 1, 1},
		{"a last page exactly full is followed by an empty one", 4, 3},
		{"two full pages and a short one", 5, 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv, seen := pagedTasksServer(t, taskRows(tt.count))
			c := newTestClient(t, srv.URL)
			got, err := c.GetNodeTasks(context.Background(), "pve-01", 0, 2)
			if err != nil {
				t.Fatalf("GetNodeTasks: %v", err)
			}
			if len(got) != tt.count || len(*seen) != tt.pages {
				t.Errorf("got %d tasks in %d requests, want %d in %d", len(got), len(*seen), tt.count, tt.pages)
			}
		})
	}
}

// The archive read sends only the filters set, in Proxmox's spelling, and returns
// Proxmox's total beside the page.
func TestListNodeTasksSendsTheFiltersAndTheTotal(t *testing.T) {
	t.Parallel()
	srv, seen := pagedTasksServer(t, taskRows(5))
	c := newTestClient(t, srv.URL)
	vmid, since := 101, int64(1700000000)
	got, total, err := c.ListNodeTasks(context.Background(), "pve-01", NodeTaskQuery{
		Start: 2, Limit: 2, TypeFilter: "qmstart", VMID: &vmid, Errors: true, Since: &since,
		StatusFilter: []string{"error", "warning"}, UserFilter: "alice",
	})
	if err != nil {
		t.Fatalf("ListNodeTasks: %v", err)
	}
	if len(got) != 2 || total != 5 {
		t.Errorf("got %d tasks, total %d; want 2 of 5", len(got), total)
	}
	want := "errors=1&limit=2&since=1700000000&start=2&statusfilter=error%2Cwarning&typefilter=qmstart&userfilter=alice&vmid=101"
	if len(*seen) != 1 || (*seen)[0] != want {
		t.Errorf("query = %v, want [%s]", *seen, want)
	}
}

// A task that ends between two pages moves from the active list to the archive and
// is listed on both: it is returned once.
func TestGetNodeTasksDropsATaskListedOnTwoPages(t *testing.T) {
	t.Parallel()
	rows := taskRows(3)
	pages := [][]string{{rows[0], rows[1]}, {rows[1], rows[2]}}
	var n int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[` + strings.Join(pages[min(n, 1)], ",") + `]}`))
		n++
	}))
	t.Cleanup(srv.Close)
	got, err := newTestClient(t, srv.URL).GetNodeTasks(context.Background(), "pve-01", 0, 2)
	if err != nil || len(got) != 3 {
		t.Fatalf("got %d tasks, %v; want 3 (the repeat dropped)", len(got), err)
	}
}
