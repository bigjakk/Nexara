package handlers

import (
	"testing"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// The lowest limit an operation is configured to, from datacenter.cfg (answered
// parsed, with strings or numbers) and storage.cfg (a property string), each one's
// own key before its default, as pve-storage's get_bandwidth_limit reads them.
func TestLowestBandwidthLimit(t *testing.T) {
	t.Parallel()
	storage := func(bwlimit string) proxmox.StorageConfig {
		return proxmox.StorageConfig{Other: map[string]string{"bwlimit": bwlimit}}
	}
	for _, tt := range []struct {
		name       string
		datacenter any
		storages   []proxmox.StorageConfig
		want       float64
	}{
		{"none configured", nil, []proxmox.StorageConfig{{}}, 0},
		{"the operation's own key before the default", map[string]any{"migration": "5000", "default": "100"}, nil, 5000},
		{"a default answered as a number", map[string]any{"default": 100.0}, nil, 100},
		{"a storage's lower than the datacenter's", map[string]any{"migration": "1000"}, []proxmox.StorageConfig{storage("default=300")}, 300},
		{"0 is no limit", map[string]any{"migration": "0"}, []proxmox.StorageConfig{storage("migration=12.5")}, 12.5},
	} {
		got := lowestBandwidthLimit(&proxmox.ClusterOptions{BWLimit: tt.datacenter}, tt.storages, "migration")
		if got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}
