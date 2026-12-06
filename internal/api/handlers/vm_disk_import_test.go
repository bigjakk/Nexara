package handlers

import (
	"context"
	"testing"

	"github.com/bigjakk/nexara/internal/proxmox"
)

type fakeImportProbe struct {
	config proxmox.VMConfig
	items  []proxmox.StorageContent
}

func (f fakeImportProbe) GetVMConfig(context.Context, string, int) (proxmox.VMConfig, error) {
	return f.config, nil
}

func (f fakeImportProbe) GetStorageContentByType(context.Context, string, string, string) ([]proxmox.StorageContent, error) {
	return f.items, nil
}

func TestPlanDiskImport(t *testing.T) {
	t.Parallel()
	listed := []proxmox.StorageContent{
		{Volid: "store02:import/a.qcow2", Format: "qcow2", Content: "import", Size: 1},
		{Volid: "store02:import/b.ova", Format: "ova", Content: "import", Size: 1},
		{Volid: "store02:import/z.raw", Format: "raw", Content: "import"},
		{Volid: "store02:import/i.raw", Format: "raw", Content: "iso", Size: 1},
	}
	config := proxmox.VMConfig{"digest": testDigest, "scsi0": "store01:vm-101-disk-0", "scsi2": "store01:vm-101-disk-1",
		"boot": "order=scsi1"}
	req := func(mut func(*diskImportRequest)) diskImportRequest {
		r := diskImportRequest{Source: "store02:import/a.qcow2", Storage: "store01", Bus: "scsi"}
		mut(&r)
		return r
	}
	tests := []struct {
		name      string
		req       diskImportRequest
		wantIndex int
		wantCode  int
	}{
		{"lowest free slot skips the boot one", req(func(*diskImportRequest) {}), 3, 0},
		{"named free slot", req(func(r *diskImportRequest) { r.Index, r.HasIndex = 4, true }), 4, 0},
		{"occupied slot", req(func(r *diskImportRequest) { r.Index, r.HasIndex = 2, true }), 0, 409},
		{"boot slot", req(func(r *diskImportRequest) { r.Index, r.HasIndex = 1, true }), 0, 409},
		{"a digest from an older config", req(func(r *diskImportRequest) { r.Digest = "00" }), 0, 409},
		{"listed with no size", req(func(r *diskImportRequest) { r.Source = "store02:import/z.raw" }), 0, 400},
		{"listed under another content type", req(func(r *diskImportRequest) { r.Source = "store02:import/i.raw" }), 0, 400},
		{"not listed", req(func(r *diskImportRequest) { r.Source = "store02:import/c.qcow2" }), 0, 400},
		{"listed but not a disk image", req(func(r *diskImportRequest) { r.Source = "store02:import/b.ova" }), 0, 400},
		{"a path", req(func(r *diskImportRequest) { r.Source = "/var/lib/vz/a.qcow2" }), 0, 400},
		{"another volume type", req(func(r *diskImportRequest) { r.Source = "store02:101/vm-101-disk-0.raw" }), 0, 400},
		{"options naming another volume", req(func(r *diskImportRequest) { r.Options = "cache=none,file=store01:vm-9-disk-0" }), 0, 400},
		{"options with a repeated key", req(func(r *diskImportRequest) { r.Options = "cache=none,cache=writeback" }), 0, 400},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := planDiskImport(context.Background(), fakeImportProbe{config: config, items: listed}, "pve-01", 101, tt.req)
			if tt.wantCode != 0 {
				if err == nil || statusOf(t, err) != tt.wantCode {
					t.Fatalf("err = %v, want status %d", err, tt.wantCode)
				}
				return
			}
			if err != nil || got.Index != tt.wantIndex || got.Digest != testDigest {
				t.Errorf("plan = %+v, %v; want slot %d pinned to the read digest", got, err, tt.wantIndex)
			}
		})
	}
}
