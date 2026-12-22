package portal_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/portal"
)

func TestEligibleBackups(t *testing.T) {
	t.Parallel()
	tenure := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	ok := &portal.FactsRow{State: portal.FactsOK, UID: testUID, GuestType: "qemu"}
	n := 0
	cand := func(mod func(*portal.BackupCandidate)) portal.BackupCandidate {
		n++
		c := portal.BackupCandidate{
			Key:     portal.BackupKey{ClusterID: uuid.Nil, Node: "pve-01", Volid: "store01:backup/vzdump-" + string(rune('a'+n)), Ctime: int64(n), Size: 100},
			Storage: "store01", GuestType: "qemu", Time: tenure.Add(time.Duration(n) * time.Hour), Shared: true, Node: "pve-01", Facts: ok,
		}
		mod(&c)
		return c
	}
	in := func(cs ...portal.BackupCandidate) portal.EligibleInput {
		return portal.EligibleInput{GuestType: "qemu", PVEUID: testUID, TenureStarted: tenure, MachineNode: "pve-01", ChosenStorages: map[string]bool{"store01": true}, Candidates: cs}
	}
	tests := []struct {
		name         string
		cs           []portal.BackupCandidate
		shown, check int
		status       portal.BackupStatus
	}{
		{"eligible", []portal.BackupCandidate{cand(func(*portal.BackupCandidate) {})}, 1, 0, portal.BackupAvailable},
		{"failed verification is unavailable", []portal.BackupCandidate{cand(func(c *portal.BackupCandidate) { c.VerifyFailed = true })}, 1, 0, portal.BackupUnavailable},
		{"unchosen storage", []portal.BackupCandidate{cand(func(c *portal.BackupCandidate) { c.Storage = "store09" })}, 0, 0, ""},
		{"node-local backup elsewhere", []portal.BackupCandidate{cand(func(c *portal.BackupCandidate) { c.Shared, c.Node = false, "pve-02" })}, 0, 0, ""},
		{"node-local on the machine's node", []portal.BackupCandidate{cand(func(c *portal.BackupCandidate) { c.Shared = false })}, 1, 0, portal.BackupAvailable},
		{"inventory says container", []portal.BackupCandidate{cand(func(c *portal.BackupCandidate) { c.GuestType = "lxc" })}, 0, 0, ""},
		{"before the tenure plus margin", []portal.BackupCandidate{cand(func(c *portal.BackupCandidate) { c.Time = tenure.Add(portal.BackupClockSkew - time.Second) })}, 0, 0, ""},
		{"at the margin", []portal.BackupCandidate{cand(func(c *portal.BackupCandidate) { c.Time = tenure.Add(portal.BackupClockSkew) })}, 1, 0, portal.BackupAvailable},
		{"no facts yet is only counted", []portal.BackupCandidate{cand(func(c *portal.BackupCandidate) { c.Facts = nil })}, 0, 1, ""},
		{"unreadable", []portal.BackupCandidate{cand(func(c *portal.BackupCandidate) { c.Facts = &portal.FactsRow{State: portal.FactsUnreadable} })}, 0, 0, ""},
		{"timed out", []portal.BackupCandidate{cand(func(c *portal.BackupCandidate) { c.Facts = &portal.FactsRow{State: portal.FactsTimedOut} })}, 0, 0, ""},
		{"another guest's uid", []portal.BackupCandidate{cand(func(c *portal.BackupCandidate) {
			c.Facts = &portal.FactsRow{State: "ok", UID: "bbbbbbbbbbbbbbbbbbbb", GuestType: "qemu"}
		})}, 0, 0, ""},
		{"no uid in the backup", []portal.BackupCandidate{cand(func(c *portal.BackupCandidate) { c.Facts = &portal.FactsRow{State: "ok", GuestType: "qemu"} })}, 0, 0, ""},
		{"facts say container", []portal.BackupCandidate{cand(func(c *portal.BackupCandidate) {
			c.Facts = &portal.FactsRow{State: "ok", UID: testUID, GuestType: "lxc"}
		})}, 0, 0, ""},
		{"template backup", []portal.BackupCandidate{cand(func(c *portal.BackupCandidate) {
			c.Facts = &portal.FactsRow{State: "ok", UID: testUID, GuestType: "qemu", Template: true}
		})}, 0, 0, ""},
	}
	for _, tc := range tests {
		got := portal.EligibleBackups(in(tc.cs...))
		if len(got.Backups) != tc.shown || got.CheckingCount != tc.check || tc.shown == 1 && got.Backups[0].Status != tc.status {
			t.Errorf("%s: shown %d checking %d %+v, want %d and %d (%s)", tc.name, len(got.Backups), got.CheckingCount, got.Backups, tc.shown, tc.check, tc.status)
		}
	}
	t.Run("a container is shown its own kind", func(t *testing.T) {
		ct := func(inventory, facts string) portal.EligibleInput {
			i := in(cand(func(c *portal.BackupCandidate) {
				c.GuestType, c.Facts = inventory, &portal.FactsRow{State: "ok", UID: testUID, GuestType: facts}
			}))
			i.GuestType = "lxc"
			return i
		}
		for _, tt := range []struct {
			inventory, facts string
			want             int
		}{{"lxc", "lxc", 1}, {"qemu", "qemu", 0}, {"lxc", "qemu", 0}, {"qemu", "lxc", 0}} {
			if got := portal.EligibleBackups(ct(tt.inventory, tt.facts)); len(got.Backups) != tt.want {
				t.Errorf("inventory %s, facts %s: %d shown, want %d", tt.inventory, tt.facts, len(got.Backups), tt.want)
			}
		}
		i := ct("", "")
		if i.GuestType = ""; len(portal.EligibleBackups(i).Backups) != 0 {
			t.Error("a record of no known kind is shown backups")
		}
	})
	t.Run("no uid on the record shows nothing", func(t *testing.T) {
		i := in(cand(func(*portal.BackupCandidate) {}))
		i.PVEUID = ""
		i.Candidates[0].Facts = &portal.FactsRow{State: "ok", GuestType: "qemu"}
		i.Candidates = append(i.Candidates, cand(func(c *portal.BackupCandidate) { c.Facts = nil }))
		if got := portal.EligibleBackups(i); len(got.Backups) != 0 || got.CheckingCount != 0 || !got.NoIdentity {
			t.Errorf("%+v", got)
		}
		i.PVEUID = testUID
		i.TenureStarted = time.Time{}
		if got := portal.EligibleBackups(i); len(got.Backups) != 0 || !got.NoIdentity {
			t.Errorf("zero tenure: %+v", got)
		}
	})
	t.Run("newest first, capped, deduplicated", func(t *testing.T) {
		cs := make([]portal.BackupCandidate, 0, portal.MaxListedBackups+6)
		for range portal.MaxListedBackups + 5 {
			cs = append(cs, cand(func(*portal.BackupCandidate) {}))
		}
		cs = append(cs, cs[0])
		got := portal.EligibleBackups(in(cs...)).Backups
		if len(got) != portal.MaxListedBackups || !got[0].Time.After(got[1].Time) {
			t.Errorf("%d listed, first two %v %v", len(got), got[0].Time, got[1].Time)
		}
	})
}
