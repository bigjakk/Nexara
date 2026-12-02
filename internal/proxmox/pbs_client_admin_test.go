package proxmox

import (
	"context"
	"testing"
)

// PBS's APTUpdateInfo is Proxmox VE's with ExtraInfo and no CurrentState, and its
// version list answers "unknown" for a package it could not read: the decode keeps
// what the Package versions window prints.
func TestPBSClient_GetAptVersionsKeepsExtraInfo(t *testing.T) {
	t.Parallel()
	srv := pbsTestServer(t, map[string]interface{}{
		"/nodes/localhost/apt/versions": []map[string]any{
			{
				"Package": "proxmox-backup", "Title": "t", "Description": "d", "Origin": "Proxmox",
				"Priority": "optional", "Section": "admin", "Arch": "all", "Version": "4.2.14",
				"OldVersion": "4.2.14", "ExtraInfo": "running kernel: 6.17.2-1-pve",
			},
			{
				"Package": "proxmox-offline-mirror-helper", "Title": "unknown", "Description": "unknown",
				"Origin": "unknown", "Priority": "unknown", "Section": "unknown", "Arch": "unknown",
				"Version": "unknown",
			},
		},
	})
	defer srv.Close()
	got, err := pbsTestClient(srv).GetAptVersions(context.Background())
	if err != nil {
		t.Fatalf("GetAptVersions: %v", err)
	}
	if len(got) != 2 || got[0].ExtraInfo != "running kernel: 6.17.2-1-pve" || got[0].OldVersion != "4.2.14" ||
		got[1].OldVersion != "" {
		t.Errorf("versions = %+v", got)
	}
}
