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

// PBS says Enabled and a standard repository's status as booleans where Proxmox VE
// sends numbers; the browser reads 1 and 0 from both.
func TestPBSClient_GetAptRepositoriesReadsBooleansAsFlags(t *testing.T) {
	t.Parallel()
	srv := pbsTestServer(t, map[string]interface{}{
		"/nodes/localhost/apt/repositories": map[string]any{
			"digest": "d",
			"files": []map[string]any{{
				"path": "/etc/apt/sources.list", "file-type": "list",
				"repositories": []map[string]any{{"Enabled": true}, {"Enabled": false}},
			}},
			"standard-repos": []map[string]any{
				{"handle": "enterprise", "name": "Enterprise", "status": true},
				{"handle": "test", "name": "Test"},
			},
		},
	})
	defer srv.Close()
	got, err := pbsTestClient(srv).GetAptRepositories(context.Background())
	if err != nil {
		t.Fatalf("GetAptRepositories: %v", err)
	}
	repos := got.Files[0].Repositories
	if repos[0].Enabled != 1 || repos[1].Enabled != 0 || got.StandardRepos[0].Status != 1 || got.StandardRepos[1].Status != 0 {
		t.Errorf("flags = %v %v %v %v, want 1 0 1 0", repos[0].Enabled, repos[1].Enabled,
			got.StandardRepos[0].Status, got.StandardRepos[1].Status)
	}
}
