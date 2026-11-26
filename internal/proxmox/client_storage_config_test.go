package proxmox

import (
	"encoding/json"
	"testing"
)

// The keys the storage forms edit are modelled, so they reach the dialog as
// values and never as read-only "other" settings.
func TestStorageConfig_ModelsTheKeysTheFormsEdit(t *testing.T) {
	t.Parallel()
	raw := json.RawMessage(`{"storage":"store01","type":"lvm","snapshot-as-volume-chain":1,` +
		`"managed-multipath":1,"on-volume-remove":"discard=1","max-protected-backups":"-1","subsysnqn":"x"}`)
	var cfg StorageConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.SnapshotAsVolumeChain != 1 || cfg.ManagedMultipath != 1 || cfg.OnVolumeRemove != "discard=1" ||
		cfg.MaxProtectedBackups == nil || *cfg.MaxProtectedBackups != -1 {
		t.Errorf("decoded %+v", cfg)
	}
	other := unmodelledKeys(raw)
	if len(other) != 1 || other["subsysnqn"] != "x" {
		t.Errorf("other = %v, want only subsysnqn", other)
	}
}
