package handlers

import (
	"net/http"
	"testing"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// An Edit sends the digest of the read its form came from, and Proxmox's
// refusal of a stale one is a 409, not a gateway error.
func TestStorageUpdate_PinsTheDigestAndAnswers409WhenStale(t *testing.T) {
	t.Parallel()
	h := newStorageKeyHarnessFor(t, "dir")

	ok := h.do(t, http.MethodPut, `{"params":{"content":"iso"},"digest":"abc123"}`)
	if ok.status != http.StatusOK || len(ok.proxmox) != 1 || ok.proxmox[0].form.Get("digest") != "abc123" {
		t.Fatalf("status %d, proxmox calls %+v; want 200 carrying digest=abc123", ok.status, ok.proxmox)
	}

	stale := h.do(t, http.MethodPut, `{"params":{"content":"iso"},"digest":"`+storageStaleDigest+`"}`)
	if stale.status != http.StatusConflict {
		t.Errorf("a stale digest answered %d, want 409 (%s)", stale.status, stale.body)
	}
}

// Only a pbs storage has a key or fingerprint of its own on the config read.
func TestNewStorageConfigResponse_BlanksPBSOnlyKeysForOtherTypes(t *testing.T) {
	t.Parallel()
	cfg := proxmox.StorageConfig{EncryptionKey: "fp", MasterPubkey: "1", FingerprintPBS: "AA:BB"}
	for typ, want := range map[string]bool{"pbs": true, "esxi": false, "dir": false} {
		cfg.Type = typ
		got := newStorageConfigResponse(cfg)
		for name, v := range map[string]string{"encryption-key": got.EncryptionKey, "master-pubkey": got.MasterPubkey, "fingerprint": got.FingerprintPBS} {
			if (v != "") != want {
				t.Errorf("%s: %s kept = %v, want %v", typ, name, v != "", want)
			}
		}
	}
}
