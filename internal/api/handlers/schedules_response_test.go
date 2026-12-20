package handlers

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// A schedule's last run names the Proxmox task it started, which the scheduler
// stores: the listing passes it on, and null before a run has one.
func TestScheduleResponseCarriesTheLastTask(t *testing.T) {
	t.Parallel()
	const upid = "UPID:pve-01:0000A1B2:0000C3D4:6540A1B2:qmstart:101:root@pam:"
	for _, tt := range []struct {
		stored pgtype.Text
		want   string
	}{
		{pgtype.Text{String: upid, Valid: true}, `"last_upid":"` + upid + `"`},
		{pgtype.Text{}, `"last_upid":null`},
	} {
		b, _ := json.Marshal(toScheduleResponse(db.ScheduledTask{LastUpid: tt.stored}))
		if !strings.Contains(string(b), tt.want) {
			t.Errorf("answered %s, want it to hold %s", b, tt.want)
		}
	}
}
