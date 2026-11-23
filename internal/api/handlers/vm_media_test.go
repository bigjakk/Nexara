package handlers

import (
	"errors"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/proxmox"
)

func TestMediaTarget(t *testing.T) {
	t.Parallel()
	const ci = "store01:vm-101-cloudinit,media=cdrom"
	tests := []struct {
		name       string
		config     proxmox.VMConfig
		device     string
		eject      bool
		wantKey    string
		wantValue  string
		wantStatus int
	}{
		{"cloud-init only on ide2", proxmox.VMConfig{"ide2": ci}, "", false, "", "", 409},
		{"cloud-init on ide2, CD on ide3", proxmox.VMConfig{"ide2": ci, "ide3": "local:iso/a.iso,media=cdrom,size=100M"}, "", false, "ide3", "local:iso/b.iso,media=cdrom,size=100M", 0},
		{"two CDs, no device", proxmox.VMConfig{"ide2": "none,media=cdrom", "sata0": "none,media=cdrom"}, "", false, "", "", 409},
		{"device names the cloud-init drive", proxmox.VMConfig{"ide2": ci, "ide3": "none,media=cdrom"}, "ide2", false, "", "", 409},
		{"disk on ide2, no CD", proxmox.VMConfig{"ide2": "store01:vm-101-disk-1,size=8G"}, "", false, "", "", 409},
		{"eject from a slot that holds nothing", proxmox.VMConfig{"ide2": ci}, "ide3", true, "", "", 0},
		{"device is not a drive slot", proxmox.VMConfig{}, "net0", false, "", "", 400},
		{"volume= alias of cloud-init", proxmox.VMConfig{"ide2": "volume=store01:vm-101-cloudinit,media=cdrom"}, "", false, "", "", 409},
		{"empty config", proxmox.VMConfig{}, "", false, "ide2", "local:iso/b.iso,media=cdrom", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			volid := "local:iso/b.iso"
			if tt.eject {
				volid = "none"
			}
			key, value, err := mediaTarget(tt.config, tt.device, volid)
			if tt.wantStatus != 0 {
				var fe *fiber.Error
				if !errors.As(err, &fe) || fe.Code != tt.wantStatus {
					t.Fatalf("err = %v, want status %d", err, tt.wantStatus)
				}
				return
			}
			if err != nil || key != tt.wantKey || value != tt.wantValue {
				t.Errorf("got (%q, %q, %v), want (%q, %q)", key, value, err, tt.wantKey, tt.wantValue)
			}
		})
	}
}
