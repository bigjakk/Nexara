package proxmox

import "testing"

func TestUPIDStartTime(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, upid string
		want       int64
		ok         bool
	}{
		{"pve", "UPID:pve-01:0001A2B3:00C0FFEE:6553F100:vzdump:101:alice@pve:", 0x6553F100, true},
		{"pbs, with a task id", "UPID:datastore01:0001A2B3:00C0FFEE:00000001:6553F100:verificationjob:datastore01\\x3av\\x2d1:alice@pbs:", 0x6553F100, true},
		{"empty", "", 0, false},
		{"garbage", "UPID:pve-01:zz", 0, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := UPIDStartTime(tt.upid)
			if got != tt.want || ok != tt.ok {
				t.Errorf("UPIDStartTime(%q) = %d, %v; want %d, %v", tt.upid, got, ok, tt.want, tt.ok)
			}
		})
	}
}
