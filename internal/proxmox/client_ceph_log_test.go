package proxmox

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

// The newest page is start = total-limit, found by a one-line read first; an
// explicit start is sent as it is. Shape: Ceph.pm log, {n, t} with the file's
// line count as the envelope's total.
func TestGetCephLogPages(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name         string
		start, limit int
		wantQueries  []string
	}{
		{"newest", -1, 50, []string{"limit=1", "limit=50&start=70"}},
		{"newest of a log shorter than a page", -1, 500, []string{"limit=1", "limit=500"}},
		{"explicit", 20, 50, []string{"limit=50&start=20"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var queries []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api2/json/nodes/pve-01/ceph/log" {
					t.Errorf("path = %s", r.URL.Path)
				}
				queries = append(queries, r.URL.RawQuery)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":[{"n":71,"t":"cluster 192.0.2.1 line"}],"total":120}`))
			}))
			t.Cleanup(srv.Close)
			c, err := NewClient(ClientConfig{BaseURL: srv.URL, TokenID: "nexara@pve!api", TokenSecret: "secret"})
			if err != nil {
				t.Fatal(err)
			}
			lines, total, err := c.GetCephLog(context.Background(), "pve-01", tt.start, tt.limit)
			if err != nil || total != 120 || len(lines) != 1 || lines[0].N != 71 {
				t.Fatalf("lines %v total %d err %v", lines, total, err)
			}
			if !reflect.DeepEqual(queries, tt.wantQueries) {
				t.Errorf("queries = %v, want %v", queries, tt.wantQueries)
			}
		})
	}
	if _, _, err := (&Client{}).GetCephLog(context.Background(), "pve 01/..", 0, 1); err == nil {
		t.Error("a bad node name must be refused before any request")
	}
}
