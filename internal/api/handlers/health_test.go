package handlers

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

func TestCephIssues(t *testing.T) {
	t.Parallel()

	mustJSON := func(items []proxmox.CephHealthCheckItem) []byte {
		b, err := json.Marshal(items)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		return b
	}

	t.Run("healthy status yields no issues", func(t *testing.T) {
		t.Parallel()
		if got := cephIssues("HEALTH_OK", nil); got != nil {
			t.Errorf("HEALTH_OK = %+v, want nil", got)
		}
		if got := cephIssues("", nil); got != nil {
			t.Errorf("empty = %+v, want nil", got)
		}
	})

	t.Run("one issue per check, severity mapped", func(t *testing.T) {
		t.Parallel()
		checks := mustJSON([]proxmox.CephHealthCheckItem{
			{Type: "MON_DISK_LOW", Severity: "HEALTH_WARN", Message: "mon pve1 is low on available space"},
			{Type: "OSD_DOWN", Severity: "HEALTH_ERR", Message: "1 osds down"},
		})
		got := cephIssues("HEALTH_WARN", checks)
		if len(got) != 2 {
			t.Fatalf("got %d issues, want 2", len(got))
		}
		for _, iss := range got {
			if iss.Type != "ceph" || iss.Scope != "cluster" {
				t.Errorf("unexpected issue shape: %+v", iss)
			}
		}
		if got[0].Severity != healthSevWarn || got[0].Detail != "mon pve1 is low on available space" {
			t.Errorf("check[0] = %+v", got[0])
		}
		if got[1].Severity != healthSevErr {
			t.Errorf("check[1] severity = %q, want err", got[1].Severity)
		}
	})

	t.Run("status without checks still surfaces the status", func(t *testing.T) {
		t.Parallel()
		got := cephIssues("HEALTH_ERR", nil)
		if len(got) != 1 || got[0].Severity != healthSevErr {
			t.Fatalf("got %+v, want one err issue", got)
		}
	})
}

func TestSortIssues(t *testing.T) {
	t.Parallel()
	items := []healthIssueResponse{
		{Severity: healthSevWarn, Summary: "Storage near full"},
		{Severity: healthSevErr, Summary: "Node offline", Target: "pve2"},
		{Severity: healthSevErr, Summary: "Node offline", Target: "pve1"},
		{Severity: healthSevWarn, Summary: "Failed tasks"},
	}
	sortIssues(items)

	// Errors first.
	if items[0].Severity != healthSevErr || items[1].Severity != healthSevErr {
		t.Fatalf("errors should sort first, got %+v", items)
	}
	// Within errors, alphabetical by target (pve1 before pve2).
	if items[0].Target != "pve1" || items[1].Target != "pve2" {
		t.Errorf("error order by target wrong: %q, %q", items[0].Target, items[1].Target)
	}
	// Within warnings, alphabetical by summary ("Failed tasks" before "Storage near full").
	if items[2].Summary != "Failed tasks" || items[3].Summary != "Storage near full" {
		t.Errorf("warn order by summary wrong: %q, %q", items[2].Summary, items[3].Summary)
	}
}

// The cluster_name_changed issue carries its two names as fields, which the
// "Accept new name" button sends, so the client need not parse Detail; other
// issue types leave them out of the JSON.
func TestClusterNameChangedIssueNamesBothNames(t *testing.T) {
	t.Parallel()
	got, _ := json.Marshal(clusterNameChangedIssue(db.ListClusterCorosyncNameMismatchesRow{
		ID: uuid.New(), CorosyncName: "cluster01", CorosyncNameReported: "cluster02"}))
	var issue map[string]any
	_ = json.Unmarshal(got, &issue)
	if issue["recorded_name"] != "cluster01" || issue["reported_name"] != "cluster02" {
		t.Errorf("issue %s, want recorded_name cluster01 and reported_name cluster02", got)
	}
	if other, _ := json.Marshal(healthIssueResponse{Type: "node_offline"}); strings.Contains(string(other), "_name") {
		t.Errorf("another issue type carries the name fields: %s", other)
	}
}

// A cluster's API token warns in fewer than 14 days and is an error once
// Proxmox would call it expired (verify_token: expire < now, whole seconds).
func TestTokenExpiryIssue(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		expires time.Time
		want    string // the severity, "" for no issue
	}{
		{"14 days left", now.Add(tokenExpiryWarning), ""},
		{"a second fewer", now.Add(tokenExpiryWarning - time.Second), healthSevWarn},
		{"its last second", now, healthSevWarn},
		{"a second past", now.Add(-time.Second), healthSevErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			iss, ok := tokenExpiryIssue("nexara@pve!nexara", tc.expires, now)
			if got := map[bool]string{true: iss.Severity}[ok]; got != tc.want {
				t.Fatalf("severity %q (issue %+v), want %q", got, iss, tc.want)
			}
			if ok && (iss.Type != "token_expiry" || !strings.Contains(iss.Detail, "nexara@pve!nexara")) {
				t.Errorf("issue %+v, want a token_expiry issue naming the token", iss)
			}
		})
	}
}
