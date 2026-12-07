package handlers

import (
	"testing"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// A PBS backup's key fingerprint is named only when "encrypted" holds one ("1"
// is encrypted with no key to name), and its verify time comes from the UPID.
func TestNewStorageContentResponse_FingerprintAndVerifiedAt(t *testing.T) {
	t.Parallel()
	const fp = "aa:bb:cc:dd:ee:ff:00:11:22:33:44:55:66:77:88:99"
	for _, tt := range []struct {
		name, encrypted, upid string
		wantFP                string
		wantAt                int64
	}{
		{"fingerprint and a PVE-shaped upid", fp, "UPID:pbs:0001A2B3:00C0FFEE:6553F100:verify:x:alice@pbs:", fp, 0x6553F100},
		{"encrypted without a key", "1", "", "", 0},
		{"not a upid", "0", "garbage", "", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := newStorageContentResponse(proxmox.StorageContent{
				Encrypted:    proxmox.FlexString(tt.encrypted),
				Verification: &proxmox.StorageContentVerification{State: "ok", UPID: tt.upid},
			})
			if got.EncryptionFingerprint != tt.wantFP || got.VerifiedAt != tt.wantAt {
				t.Errorf("fingerprint %q verified_at %d; want %q, %d", got.EncryptionFingerprint, got.VerifiedAt, tt.wantFP, tt.wantAt)
			}
		})
	}
}

// A PBS storage names the registered server with its instance id, but only one
// the caller may view; an empty id never matches a server whose id is not yet known.
func TestViewablePBSServerFor(t *testing.T) {
	t.Parallel()
	a, b := uuid.New(), uuid.New()
	servers := []db.PbsServer{{ID: a, InstanceID: "inst-a"}, {ID: b, InstanceID: "inst-b"}, {InstanceID: ""}}
	for _, tt := range []struct {
		name, instance string
		canView        bool
		want           *uuid.UUID
	}{
		{"match", "inst-b", true, &b},
		{"none registered", "inst-z", true, nil},
		{"not viewable", "inst-a", false, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := viewablePBSServerFor(servers, tt.instance, func(db.PbsServer) (bool, error) { return tt.canView, nil })
			if err != nil || (got == nil) != (tt.want == nil) || (got != nil && *got != *tt.want) {
				t.Errorf("got %v, %v; want %v", got, err, tt.want)
			}
		})
	}
}
