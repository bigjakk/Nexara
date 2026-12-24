package portalrestore

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/portalrestore/restoretest"
	"github.com/bigjakk/nexara/internal/proxmox"
)

const testUID = "aaaaaaaaaaaaaaaaaaaa"

var t0 = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

func guestConfig() proxmox.VMConfig {
	return proxmox.VMConfig{"memory": "2048", "scsi0": "store01:vm-100-disk-0,size=32G",
		"meta": "creation-qemu=9.0.0,ctime=1700000000,uid=" + testUID, "description": "provider note", "tags": "prod"}
}

// containerConfig is guestConfig for a container: two volumes, both in the backup.
func containerConfig() proxmox.VMConfig {
	return proxmox.VMConfig{"memory": "1024", "rootfs": "store01:subvol-100-disk-0,size=8G",
		"mp0":  "store01:subvol-100-disk-1,mp=/srv,backup=1,size=4G",
		"meta": "ctime=1700000000,uid=" + testUID, "description": "provider note", "tags": "prod"}
}

// beforeFirewall is the provider's firewall as it was before the restore.
func beforeFirewall() *Firewall {
	return &Firewall{
		Options: map[string]string{"enable": "1", "policy_in": "DROP"},
		Rules: []FirewallRule{{Type: "in", Action: "ACCEPT", Proto: "tcp", Dport: "22", Enable: 1, Comment: "ssh"},
			{Type: "in", Action: "DROP", Enable: 1}},
		Aliases: []FirewallAlias{{Name: "alias01", CIDR: "192.0.2.5"}, {Name: "alias03", CIDR: "192.0.2.8"}},
		IPSets:  []FirewallIPSet{{Name: "set01", Comment: "office", Entries: []FirewallEntry{{CIDR: "192.0.2.0/24", Comment: "lan"}, {CIDR: "alias03"}}}},
	}
}

type world struct {
	t    *testing.T
	db   *fakeDB
	node *restoretest.Node
	eng  *Engine
	now  time.Time
	row  db.ListOpenPortalRestoresRow
}

func newWorld(t *testing.T, status string) *world { return newWorldOf(t, status, "qemu") }

// newWorldOf builds a restore row whose task ended, over a guest that the restore left with the
// backup's firewall, and no description or tags.
func newWorldOf(t *testing.T, status, guestType string) *world {
	t.Helper()
	b := Before{Description: "provider note", Tags: "prod", Digest: "d0", Firewall: beforeFirewall()}
	cfg := guestConfig()
	if guestType == "lxc" {
		cfg = containerConfig()
		b.Volumes = ContainerVolumes(cfg)
	}
	b.Facts = portal.FactsFromLive(cfg, guestType)
	before, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, now: t0, db: &fakeDB{attention: map[uuid.UUID]bool{}, nodeName: "pve-01"}}
	delete(cfg, "description")
	delete(cfg, "tags")
	w.node = restoretest.NewNode(cfg)
	w.node.Container = guestType == "lxc"
	w.node.Resources = []proxmox.ClusterResource{{Type: "node", Node: "pve-01"}, {Type: "node", Node: "pve-02"}, {Type: "lxc", Node: "pve-02", VMID: 101}}
	w.node.Options = map[string]string{"enable": "0"}
	w.node.Rules = []proxmox.FirewallRule{{Type: "in", Action: "ACCEPT", Enable: 1}}
	w.node.Aliases = []proxmox.FirewallAlias{{Name: "alias01", CIDR: "192.0.2.99"}, {Name: "alias02", CIDR: "192.0.2.7"}}
	w.node.Sets = map[string][]proxmox.FirewallIPSetEntry{
		"set01":   {{CIDR: "192.0.2.0/24", Comment: "other"}, {CIDR: "192.0.2.9"}},
		"extra01": nil,
	}
	w.node.Comments = map[string]string{"set01": "elsewhere"}
	w.row = db.ListOpenPortalRestoresRow{ID: uuid.New(), MachineID: uuid.New(), State: "running", Upid: "UPID:pve-01:1:2:3:qmrestore:100:alice@pve:",
		Node: "pve-01", Volid: "store01:backup/vzdump-qemu-100.vma.zst", BackupTime: t0.Add(-time.Hour), TaskStatus: status,
		TaskEndedAt: pgtype.Timestamptz{Time: t0, Valid: true}, Before: before, CreatedAt: t0.Add(-time.Minute), UpdatedAt: t0.Add(-time.Minute),
		ClusterID: uuid.New(), Vmid: 100, GuestType: guestType, PveUid: testUID}
	w.eng = New(w.db, func(context.Context, uuid.UUID) (Client, error) { return w.node, nil }, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	w.eng.now = func() time.Time { return w.now }
	return w
}

func (w *world) run() *db.ListOpenPortalRestoresRow {
	w.t.Helper()
	w.db.rows = []db.ListOpenPortalRestoresRow{w.row}
	w.eng.Run(context.Background())
	if len(w.db.rows) == 0 {
		return &db.ListOpenPortalRestoresRow{}
	}
	return &w.db.rows[0]
}

func (w *world) firewall() Firewall {
	w.t.Helper()
	fw, err := ReadFirewall(context.Background(), w.node, w.db.nodeName, w.row.GuestType, 100)
	if err != nil {
		w.t.Fatal(err)
	}
	return fw
}

func TestSuccessPutsBackTheProvidersNotesAndFirewall(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"qemu", "lxc"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			successPutsBack(t, kind)
		})
	}
}

func successPutsBack(t *testing.T, kind string) {
	t.Helper()
	w := newWorldOf(t, "completed", kind)
	got := w.run()
	if got.State != "done" || got.Outcome != OutcomeRestored {
		t.Fatalf("state %s / %s, want done / restored", got.State, got.Outcome)
	}
	if !w.firewall().Equal(*beforeFirewall()) {
		t.Errorf("firewall after = %+v, want before's, rules in order", w.firewall())
	}
	if w.node.Cfg["description"] != "provider note" || w.node.Cfg["tags"] != "prod" {
		t.Errorf("description and tags = %v / %v, want put back", w.node.Cfg["description"], w.node.Cfg["tags"])
	}
	if want := []string{"portal_restore_firewall_restored", "portal_restore_done"}; !slices.Equal(w.db.actions(), want) {
		t.Errorf("audit actions = %v, want %v", w.db.actions(), want)
	}
	for _, a := range w.db.audit {
		if a.UserID.Bytes != [16]byte{15: 1} || strings.Contains(string(a.Details), "UPID") {
			t.Errorf("audit row %s: system actor and no UPID expected, got user %v, details %s", a.Action, a.UserID, a.Details)
		}
	}
	if w.db.attention[w.row.MachineID] {
		t.Error("a clean restore flagged the machine")
	}
	// Run again: nothing is left to do, and nothing is written twice.
	n := w.node.Writes
	w.db.rows[0].State = "finalizing"
	w.eng.Run(context.Background())
	if w.node.Writes != n {
		t.Errorf("a firewall that already matched was written again (%d writes)", w.node.Writes-n)
	}
}

// The restore brought back a CD-ROM drive the provider had removed: it goes again, and is no difference to flag.
func TestSuccessPutsBackTheProvidersCDROMDrives(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "completed")
	var b Before
	if err := json.Unmarshal(w.row.Before, &b); err != nil {
		t.Fatal(err)
	}
	b.CDROMs = &portal.CDROMs{Drives: map[string]string{"ide2": "none,media=cdrom"}}
	w.row.Before, _ = json.Marshal(b)
	w.node.Cfg["ide2"], w.node.Cfg["ide3"] = "store01:iso/a.iso,media=cdrom", "store01:iso/b.iso,media=cdrom"
	got := w.run()
	if got.Outcome != OutcomeRestored || w.db.attention[w.row.MachineID] {
		t.Errorf("outcome %s, attention %v; want restored, not flagged", got.Outcome, w.db.attention[w.row.MachineID])
	}
	if _, there := w.node.Cfg["ide3"]; there || w.node.Cfg["ide2"] != "none,media=cdrom" {
		t.Errorf("drives after: ide2 %v, ide3 %v; want the provider's", w.node.Cfg["ide2"], w.node.Cfg["ide3"])
	}
}

// The restore must have kept the record's guest: a different uid is finalize_failed and nothing is
// written to that guest.
func TestSuccessOnAnotherGuestWritesNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "completed")
	w.node.Cfg["meta"] = "creation-qemu=9.0.0,uid=bbbbbbbbbbbbbbbbbbbb"
	got := w.run()
	if got.State != "failed" || got.Outcome != OutcomeFinalizeFailed || !w.db.attention[w.row.MachineID] {
		t.Fatalf("state %s / %s, attention %v; want failed / finalize_failed, flagged", got.State, got.Outcome, w.db.attention[w.row.MachineID])
	}
	if w.node.Writes != 0 || len(w.node.SetCfgs) != 0 {
		t.Errorf("wrote to a guest that is not the record's: %d firewall writes, %d config writes", w.node.Writes, len(w.node.SetCfgs))
	}
}

func TestSettingsThatDifferAreFlaggedButTheRestoreCounts(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "completed")
	w.node.Cfg["memory"] = "4096"
	got := w.run()
	if got.State != "done" || got.Outcome != OutcomeRestored || !w.db.attention[w.row.MachineID] {
		t.Fatalf("state %s / %s, attention %v; want done / restored, flagged", got.State, got.Outcome, w.db.attention[w.row.MachineID])
	}
	if d := string(w.db.audit[len(w.db.audit)-1].Details); !strings.Contains(d, `"settings_changed":["memory"]`) {
		t.Errorf("audit details = %s, want the changed setting named", d)
	}
}

func TestFailedTaskOutcomes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		cfg       func(proxmox.VMConfig) proxmox.VMConfig
		outcome   string
		attention bool
	}{
		{"unchanged", func(c proxmox.VMConfig) proxmox.VMConfig { return c }, OutcomeUnchanged, false},
		{"empty", func(proxmox.VMConfig) proxmox.VMConfig { return proxmox.VMConfig{"memory": "128"} }, OutcomeEmpty, true},
		{"locked", func(c proxmox.VMConfig) proxmox.VMConfig { c["lock"] = "create"; return c }, OutcomeLocked, true},
		{"something else", func(c proxmox.VMConfig) proxmox.VMConfig { c["memory"] = "512"; return c }, OutcomeUnknown, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "failed")
			full := guestConfig()
			w.node.Cfg = tc.cfg(full)
			got := w.run()
			if got.State != "failed" || got.Outcome != tc.outcome || w.db.attention[w.row.MachineID] != tc.attention {
				t.Errorf("state %s / %s, attention %v; want failed / %s, %v", got.State, got.Outcome, w.db.attention[w.row.MachineID], tc.outcome, tc.attention)
			}
			if !w.firewall().Equal(*beforeFirewall()) {
				t.Error("the firewall was not put back on a guest that still exists")
			}
			if len(w.node.SetCfgs) != 0 {
				t.Error("a failed restore had the description and tags written")
			}
		})
	}
}

// A container's failed restore can have removed it. Only the node's own "no such file" with a whole
// listing that has no such guest says so; every other answer is asked again, and then nobody knows.
func TestFailedContainerOutcomes(t *testing.T) {
	t.Parallel()
	listed := func(node string) func(*world) {
		return func(w *world) {
			w.node.Gone = true
			w.node.Resources = append(w.node.Resources, proxmox.ClusterResource{Type: "lxc", Node: node, VMID: 100, Status: "unknown"})
		}
	}
	for _, tc := range []struct {
		name    string
		found   func(*world)
		again   bool // the first pass settles nothing
		outcome string
		written bool // the firewall is put back
	}{
		{"gone", func(w *world) { w.node.Gone = true }, false, OutcomeGone, false},
		{"gone, the listing failed", func(w *world) { w.node.Gone, w.node.FailList = true, errors.New("timeout") }, true, OutcomeUnknown, false},
		{"gone, the listing is empty", func(w *world) { w.node.Gone, w.node.Resources = true, nil }, true, OutcomeUnknown, false},
		{"gone, still listed on its node", listed("pve-01"), true, OutcomeUnknown, false},
		{"gone, listed on a node that does not have it either", listed("pve-02"), true, OutcomeUnknown, false},
		{"the configuration could not be read", func(w *world) {
			w.node.FailCfg = &proxmox.APIError{StatusCode: 500, Message: "unable to read the configuration\n"}
		}, true, OutcomeUnknown, false},
		{"moved to another node", func(w *world) {
			listed("pve-02")(w)
			w.node.Gone, w.node.At, w.db.nodeName = false, "pve-02", "pve-01"
		}, false, OutcomeUnchanged, true},
		{"unchanged", func(*world) {}, false, OutcomeUnchanged, true},
		{"its clean-up left a volume", func(w *world) { w.node.Cfg = proxmox.VMConfig{"lock": "create"} }, false, OutcomeLocked, true},
		{"new volumes under the same settings", func(w *world) {
			w.node.Cfg["mp0"] = "store01:subvol-100-disk-3,mp=/srv,backup=1,size=4G"
		}, false, OutcomeUnknown, true},
		{"a VM, which a failed restore never removes", func(w *world) { w.row.GuestType, w.node.Gone = "qemu", true }, true, OutcomeUnknown, false},
		{"what a VM's failed restore leaves", func(w *world) { w.node.Cfg = proxmox.VMConfig{"memory": "128"} }, false, OutcomeUnknown, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorldOf(t, "failed", "lxc")
			w.row.State = "finalizing"
			tc.found(w)
			got := w.run()
			if tc.again {
				if got.State != "finalizing" || len(w.db.audit) != 0 {
					t.Fatalf("the first pass settled it: %s / %s", got.State, got.Outcome)
				}
				w.now = w.now.Add(finalizeDeadline + time.Minute)
				got = w.run()
			}
			flagged := tc.outcome != OutcomeUnchanged
			if got.State != "failed" || got.Outcome != tc.outcome || w.db.attention[w.row.MachineID] != flagged {
				t.Errorf("state %s / %s, attention %v; want failed / %s, %v", got.State, got.Outcome, w.db.attention[w.row.MachineID], tc.outcome, flagged)
			}
			if (w.node.Writes > 0) != tc.written || w.db.fwOK[w.row.MachineID] != tc.written || len(w.node.SetCfgs) != 0 {
				t.Errorf("firewall writes %d, verified %v, configuration writes %d; want the firewall put back: %v",
					w.node.Writes, w.db.fwOK[w.row.MachineID], len(w.node.SetCfgs), tc.written)
			}
		})
	}
}

func TestFirewallThatStaffChangedIsFlaggedNotWritten(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "completed")
	w.db.fwChanges = 1
	got := w.run()
	if got.State != "failed" || got.Outcome != OutcomeFinalizeFailed || !w.db.attention[w.row.MachineID] || w.node.Writes != 0 {
		t.Errorf("state %s / %s, attention %v, writes %d; want failed / finalize_failed, flagged, 0 writes",
			got.State, got.Outcome, w.db.attention[w.row.MachineID], w.node.Writes)
	}
}

// A failing write is retried with backoff and gives up after the deadline.
func TestFirewallWritesRetryThenGiveUp(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "completed")
	w.node.FailFW = errors.New("pve says no")
	w.row.State = "finalizing"
	if got := w.run(); got.State != "finalizing" {
		t.Fatalf("state after the first failure = %s, want finalizing", got.State)
	}
	n := w.node.Writes
	w.db.rows[0].UpdatedAt = w.now
	w.eng.Run(context.Background())
	if w.node.Writes != n {
		t.Error("the row was tried again before its backoff ran out")
	}
	w.now = w.now.Add(finalizeDeadline + time.Minute)
	w.row.UpdatedAt = t0
	got := w.run()
	if got.State != "failed" || got.Outcome != OutcomeFinalizeFailed || !w.db.attention[w.row.MachineID] {
		t.Errorf("after the deadline: %s / %s, attention %v; want failed / finalize_failed, flagged", got.State, got.Outcome, w.db.attention[w.row.MachineID])
	}
}

// The firewall goes back before the notes are written, so a notes write that keeps failing cannot
// starve it; and a row records whether its firewall was verified equal to before (what lets the
// customer retry over a placeholder).
func TestFirewallComesBeforeTheNotesAndIsRecordedVerified(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "completed")
	w.node.FailSet = errors.New("pve says no")
	w.row.State = "finalizing"
	if got := w.run(); got.State != "finalizing" || !w.firewall().Equal(*beforeFirewall()) {
		t.Fatalf("state %s, firewall back = %v; want finalizing with the firewall already put back", got.State, w.firewall().Equal(*beforeFirewall()))
	}
	w2 := newWorld(t, "failed")
	if got := w2.run(); got.State != "failed" || !w2.db.fwOK[w2.row.MachineID] {
		t.Errorf("a failed restore whose firewall was put back: %s, firewall_ok %v; want it recorded", got.State, w2.db.fwOK[w2.row.MachineID])
	}
	w3 := newWorld(t, "failed")
	w3.node.FailFW = errors.New("pve says no")
	w3.row.State = "finalizing"
	w3.now = w3.now.Add(finalizeDeadline + time.Minute)
	if got := w3.run(); got.State != "failed" || w3.db.fwOK[w3.row.MachineID] || !w3.db.attention[w3.row.MachineID] {
		t.Errorf("a firewall that could not be put back: %s, firewall_ok %v, flagged %v; want not verified and flagged", got.State, w3.db.fwOK[w3.row.MachineID], w3.db.attention[w3.row.MachineID])
	}
}

// The notes are written against the digest of the configuration they were compared with; a
// refusal for a change in between is flagged, never retried over staff's edit.
func TestNotesAreWrittenWithTheDigestAndAConflictIsFlagged(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "completed")
	w.node.Cfg["digest"] = "dg1"
	if got := w.run(); got.State != "done" || len(w.node.SetCfgs) != 1 || w.node.SetCfgs[0]["digest"] != "dg1" {
		t.Fatalf("state %s, writes %v; want done with the digest sent", got.State, w.node.SetCfgs)
	}
	for kind, refusal := range map[string]string{
		"lxc": "detected modified configuration - file changed by other user? Try again.", "qemu": "checksum mismatch (file change by other user?)",
	} {
		c := newWorldOf(t, "completed", kind)
		c.node.Cfg["digest"] = "dg1"
		c.node.FailSet = errors.New(refusal)
		c.row.State = "finalizing"
		if got := c.run(); got.State != "failed" || got.Outcome != OutcomeFinalizeFailed || !c.db.attention[c.row.MachineID] || !c.db.fwOK[c.row.MachineID] || len(c.node.SetCfgs) != 1 {
			t.Errorf("%s, a conflict: %s / %s, flagged %v, one write expected, got %d", kind, got.State, got.Outcome, c.db.attention[c.row.MachineID], len(c.node.SetCfgs))
		}
	}
}

// A before from an older Nexara hashed the boot order with the CD-ROM drives in it: no difference.
func TestSettingsDiffAcrossLayoutsLeavesOutTheBootOrder(t *testing.T) {
	t.Parallel()
	now := portal.BackupFacts{Version: portal.FactsVersion, Settings: map[string]string{"boot": "a", "memory": "1"}}
	before := portal.BackupFacts{Version: portal.FactsVersion - 1, Settings: map[string]string{"boot": "b", "memory": "2"}}
	if got := SettingsDiff(now, before); !slices.Equal(got, []string{"memory"}) {
		t.Errorf("differs in %v, want memory alone", got)
	}
}

func TestLostAndStaleRows(t *testing.T) {
	t.Parallel()
	t.Run("a dispatching row with no UPID past 10 minutes is failed_unknown and flagged", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name    string
			age     time.Duration
			upid    string
			want    string
			flagged bool
		}{
			{"lost", 11 * time.Minute, "", "failed", true},
			{"young", 9 * time.Minute, "", "dispatching", false},
			{"has a task: never adopted or settled here", 11 * time.Minute, "UPID:pve-01:1:2:3:qmrestore:100:alice@pve:", "dispatching", false},
		} {
			w := newWorld(t, "")
			w.row.State, w.row.Upid, w.row.TaskEndedAt = "dispatching", tc.upid, pgtype.Timestamptz{}
			w.row.UpdatedAt = t0.Add(-tc.age)
			got := w.run()
			if got.State != tc.want || w.db.attention[w.row.MachineID] != tc.flagged || (tc.want == "failed" && got.Outcome != OutcomeUnknown) {
				t.Errorf("%s: state %s / %s, flagged %v; want %s, flagged %v", tc.name, got.State, got.Outcome, w.db.attention[w.row.MachineID], tc.want, tc.flagged)
			}
		}
	})

	for _, tc := range []struct {
		name     string
		age      time.Duration
		detached bool
		taskStat string
		exit     string
		polls    bool
		want     string
	}{
		{"a young attached row is left to the hook", time.Minute, false, "stopped", "OK", false, "running"},
		{"a stale row whose task stopped is finalized", 16 * time.Minute, false, "stopped", "OK", true, "done"},
		{"a detached row is polled at once and finalized", time.Minute, true, "stopped", "OK", true, "done"},
		{"a stale row whose task failed is classified", 16 * time.Minute, false, "stopped", "restore failed", true, "failed"},
		{"a stale row whose task still runs waits", 16 * time.Minute, false, "running", "", true, "running"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "")
			w.row.TaskEndedAt, w.row.CreatedAt = pgtype.Timestamptz{}, t0.Add(-tc.age)
			w.row.DetachedAt = pgtype.Timestamptz{Time: t0, Valid: tc.detached}
			w.node.TaskStat, w.node.Exit = tc.taskStat, tc.exit
			if tc.want == "failed" {
				w.node.Cfg = guestConfig() // as before: failed_unchanged
			}
			got := w.run()
			if got.State != tc.want || slices.Contains(w.node.Calls, "task") != tc.polls {
				t.Errorf("state %s, polled %v; want %s, polled %v", got.State, w.node.Calls, tc.want, tc.polls)
			}
		})
	}
}

func TestStaleClaimIsSwept(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "")
	w.row.State, w.row.CreatedAt = "checking", t0.Add(-time.Hour)
	w.run()
	if len(w.db.rows) != 0 {
		t.Error("a claim no request could still be working on was kept")
	}
	w = newWorld(t, "")
	w.row.State, w.row.CreatedAt = "checking", t0.Add(-time.Minute)
	if w.run().State != "checking" {
		t.Error("a fresh claim was swept")
	}
}
