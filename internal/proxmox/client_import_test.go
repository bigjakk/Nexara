package proxmox

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"strconv"
	"testing"
)

// TestGetImportMetadata_StripsStoragePrefix locks in the fix for the PVE "unable to parse
// directory volume name" failure: the import-metadata endpoint is storage-scoped by its URL
// path, so the volume query param must be the storage-RELATIVE volname, not the full volid.
// Callers pass the full volid (as the content API lists it); the client must strip the
// "<storage>:" prefix before the request.
func TestGetImportMetadata_StripsStoragePrefix(t *testing.T) {
	var gotVolume string
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes/pve1/storage/nas/import-metadata": func(w http.ResponseWriter, r *http.Request) {
			gotVolume = r.URL.Query().Get("volume")
			jsonResponse(w, map[string]any{"type": "vm", "source": "import/x.ova"})
		},
	})
	defer srv.Close()

	c := newTestClient(t, srv.URL)
	// Caller passes the full volid, exactly as the content listing returns it.
	if _, err := c.GetImportMetadata(context.Background(), "pve1", "nas", "nas:import/x.ova"); err != nil {
		t.Fatalf("GetImportMetadata: %v", err)
	}
	if gotVolume != "import/x.ova" {
		t.Errorf("volume sent to PVE = %q, want %q (storage prefix must be stripped)", gotVolume, "import/x.ova")
	}

	// An already-relative volname must pass through unchanged.
	if _, err := c.GetImportMetadata(context.Background(), "pve1", "nas", "import/x.ova"); err != nil {
		t.Fatalf("GetImportMetadata (relative): %v", err)
	}
	if gotVolume != "import/x.ova" {
		t.Errorf("relative volume mangled: got %q", gotVolume)
	}
}

func sampleMetadata() *ImportMetadata {
	return &ImportMetadata{
		Type:   "vm",
		Source: "esxi",
		CreateArgs: map[string]json.RawMessage{
			"name":    json.RawMessage(`"web01"`),
			"cores":   json.RawMessage(`4`),
			"sockets": json.RawMessage(`2`),
			"memory":  json.RawMessage(`8192`),
			"ostype":  json.RawMessage(`"l26"`),
			"bios":    json.RawMessage(`"ovmf"`),
			"scsihw":  json.RawMessage(`"virtio-scsi-pci"`),
			"smbios1": json.RawMessage(`"uuid=abc-123"`),
		},
		Disks: map[string]json.RawMessage{
			"scsi0":    json.RawMessage(`{"volid":"esxi:ha/ds/web01/web01.vmdk","size":42949672960,"image-format":"vmdk"}`),
			"scsi1":    json.RawMessage(`"esxi:ha/ds/web01/web01_1.vmdk"`),
			"efidisk0": json.RawMessage(`{"volid":"esxi:ha/ds/web01/web01.nvram"}`),
		},
		Net: map[string]json.RawMessage{
			"net0": json.RawMessage(`{"model":"vmxnet3","macaddr":"AA:BB:CC:DD:EE:FF"}`),
		},
	}
}

func TestBuildImportCreateParams_MapsTypedFieldsAndDisks(t *testing.T) {
	meta := sampleMetadata()
	p := BuildImportCreateParams(meta, ImportCreateOptions{
		VMID:           200,
		TargetStorage:  "local-lvm",
		WorkingStorage: "local",
		Bridge:         "vmbr0",
		DiskFormat:     "qcow2",
		StartAfter:     true,
		LiveImport:     true,
	})

	if p.VMID != 200 {
		t.Errorf("VMID = %d, want 200", p.VMID)
	}
	if p.Name != "web01" {
		t.Errorf("Name = %q, want web01", p.Name)
	}
	if p.Cores != 4 || p.Sockets != 2 || p.Memory != 8192 {
		t.Errorf("cores/sockets/memory = %d/%d/%d, want 4/2/8192", p.Cores, p.Sockets, p.Memory)
	}
	if p.OSType != "l26" || p.BIOS != "ovmf" || p.ScsiHW != "virtio-scsi-pci" {
		t.Errorf("ostype/bios/scsihw = %q/%q/%q", p.OSType, p.BIOS, p.ScsiHW)
	}

	// Mapped create-args must not leak into Extra; un-mapped ones (smbios1) must.
	if _, ok := p.Extra["name"]; ok {
		t.Error("Extra should not contain mapped key 'name'")
	}
	if p.Extra["smbios1"] != "uuid=abc-123" {
		t.Errorf("Extra[smbios1] = %q, want uuid=abc-123", p.Extra["smbios1"])
	}

	want := map[string]string{
		// Data disks are remapped from the source's scsi bus onto SATA for bootability;
		// efidisk0 keeps its identity, on its typed field (checked below).
		"sata0":                  "local-lvm:0,import-from=esxi:ha/ds/web01/web01.vmdk,format=qcow2",
		"sata1":                  "local-lvm:0,import-from=esxi:ha/ds/web01/web01_1.vmdk,format=qcow2",
		"import-working-storage": "local",
		"live-restore":           "1",
	}
	for k, v := range want {
		if p.Extra[k] != v {
			t.Errorf("Extra[%s] = %q, want %q", k, p.Extra[k], v)
		}
	}
	if p.EFIDisk0 != "local-lvm:0,import-from=esxi:ha/ds/web01/web01.nvram,format=qcow2" {
		t.Errorf("EFIDisk0 = %q", p.EFIDisk0)
	}
	if p.Net0 != "vmxnet3=AA:BB:CC:DD:EE:FF,bridge=vmbr0" {
		t.Errorf("Net0 = %q", p.Net0)
	}
	// Live import already boots the guest, so start and live-restore are mutually exclusive
	// — live import wins and an explicit start=1 must NOT also be emitted.
	if p.Start {
		t.Error("Start should be false when LiveImport is set (live import implies boot)")
	}
}

func TestBuildImportCreateParams_StartAfterWithoutLiveImport(t *testing.T) {
	meta := sampleMetadata()
	p := BuildImportCreateParams(meta, ImportCreateOptions{
		VMID:          200,
		TargetStorage: "local-lvm",
		StartAfter:    true,
	})
	if !p.Start {
		t.Error("Start should be true when StartAfter is set and LiveImport is not")
	}
	if _, ok := p.Extra["live-restore"]; ok {
		t.Error("live-restore should be absent when LiveImport is false")
	}
}

func TestBuildImportCreateParams_NoOptionalsNoFormat(t *testing.T) {
	meta := sampleMetadata()
	p := BuildImportCreateParams(meta, ImportCreateOptions{VMID: 1, TargetStorage: "ceph"})

	if p.Extra["sata0"] != "ceph:0,import-from=esxi:ha/ds/web01/web01.vmdk" {
		t.Errorf("Extra[sata0] = %q, want no format suffix", p.Extra["sata0"])
	}
	if _, ok := p.Extra["import-working-storage"]; ok {
		t.Error("import-working-storage should be absent when WorkingStorage empty")
	}
	if _, ok := p.Extra["live-restore"]; ok {
		t.Error("live-restore should be absent when LiveImport false")
	}
	if p.Net0 != "" {
		t.Errorf("Net0 = %q, want empty when no bridge", p.Net0)
	}
	if p.Start {
		t.Error("Start should be false when StartAfter not set")
	}
}

func TestBuildImportCreateParams_OverridesAndNetwork(t *testing.T) {
	meta := sampleMetadata()
	onboot := true
	fw := true
	p := BuildImportCreateParams(meta, ImportCreateOptions{
		VMID:          300,
		TargetStorage: "ceph",
		// guest overrides (source has cores=4 sockets=2 memory=8192 ostype=l26 bios=ovmf)
		Cores:       8,
		Sockets:     1,
		MemoryMiB:   4096,
		CPUType:     "host",
		OSType:      "win11",
		BIOS:        "seabios",
		Machine:     "q35",
		ScsiHW:      "virtio-scsi-single",
		Pool:        "prod",
		Tags:        "imported;lab",
		Description: "migrated appliance",
		OnBoot:      &onboot,
		// network overrides on the synthesised net0
		Bridge:     "vmbr1",
		NetModel:   "e1000",
		VLANTag:    42,
		Firewall:   &fw,
		MACAddr:    "12:34:56:78:9A:BC",
		RateLimit:  "100",
		MTU:        9000,
		Multiqueue: 4,
	})

	if p.Cores != 8 || p.Sockets != 1 || p.Memory != 4096 {
		t.Errorf("overrides not applied: cores/sockets/memory = %d/%d/%d", p.Cores, p.Sockets, p.Memory)
	}
	if p.CPUType != "host" || p.OSType != "win11" || p.BIOS != "seabios" || p.Machine != "q35" || p.ScsiHW != "virtio-scsi-single" {
		t.Errorf("system overrides not applied: cpu=%q ostype=%q bios=%q machine=%q scsihw=%q",
			p.CPUType, p.OSType, p.BIOS, p.Machine, p.ScsiHW)
	}
	if p.Pool != "prod" || p.Tags != "imported;lab" || p.Description != "migrated appliance" {
		t.Errorf("identity overrides not applied: pool=%q tags=%q desc=%q", p.Pool, p.Tags, p.Description)
	}
	if p.OnBoot == nil || !*p.OnBoot {
		t.Error("onboot override not applied")
	}
	wantNet := "e1000=12:34:56:78:9A:BC,bridge=vmbr1,tag=42,firewall=1,rate=100,mtu=9000,queues=4"
	if p.Net0 != wantNet {
		t.Errorf("Net0 = %q, want %q", p.Net0, wantNet)
	}
}

func TestBuildImportCreateParams_DefaultsCPU(t *testing.T) {
	// No cpu in the source and no override → default to x86-64-v2-AES. QEMU's bare kvm64
	// default lacks SSE4.2/POPCNT that Windows 11 needs, so it would hang at boot.
	meta := &ImportMetadata{
		Type: "vm",
		CreateArgs: map[string]json.RawMessage{
			"name":   json.RawMessage(`"win11"`),
			"ostype": json.RawMessage(`"win11"`),
		},
		Disks: map[string]json.RawMessage{
			"scsi0": json.RawMessage(`{"volid":"s:import/x.ova/x.vmdk"}`),
		},
	}
	if got := BuildImportCreateParams(meta, ImportCreateOptions{VMID: 104, TargetStorage: "ceph"}).CPUType; got != "x86-64-v2-AES" {
		t.Errorf("CPUType = %q, want x86-64-v2-AES default", got)
	}

	// A source-provided cpu is preserved (not overwritten by the default).
	meta.CreateArgs["cpu"] = json.RawMessage(`"host"`)
	if got := BuildImportCreateParams(meta, ImportCreateOptions{VMID: 104, TargetStorage: "ceph"}).CPUType; got != "host" {
		t.Errorf("source cpu should be preserved, got %q", got)
	}

	// A user override wins over both the source and the default.
	if got := BuildImportCreateParams(meta, ImportCreateOptions{VMID: 104, TargetStorage: "ceph", CPUType: "x86-64-v3"}).CPUType; got != "x86-64-v3" {
		t.Errorf("user override should win, got %q", got)
	}
}

func TestBuildImportCreateParams_FoldsSocketsIntoCores(t *testing.T) {
	// VMware/ESXi reports 4 vCPU as sockets=4 with no cores → normalize to 4 cores × 1 socket
	// so Windows (which caps sockets) actually uses all four.
	meta := &ImportMetadata{
		Type: "vm",
		CreateArgs: map[string]json.RawMessage{
			"name":    json.RawMessage(`"win"`),
			"sockets": json.RawMessage(`"4"`),
		},
	}
	p := BuildImportCreateParams(meta, ImportCreateOptions{VMID: 104, TargetStorage: "ceph"})
	if p.Cores != 4 || p.Sockets != 1 {
		t.Errorf("cores/sockets = %d/%d, want 4/1 (sockets folded into cores)", p.Cores, p.Sockets)
	}

	// A source that DOES specify cores (a deliberate 2×2 topology) is left untouched.
	meta.CreateArgs["cores"] = json.RawMessage(`"2"`)
	meta.CreateArgs["sockets"] = json.RawMessage(`"2"`)
	p2 := BuildImportCreateParams(meta, ImportCreateOptions{VMID: 104, TargetStorage: "ceph"})
	if p2.Cores != 2 || p2.Sockets != 2 {
		t.Errorf("explicit topology should be preserved, got %d/%d", p2.Cores, p2.Sockets)
	}

	// Neither specified → 1 core, 1 socket.
	bare := &ImportMetadata{Type: "vm", CreateArgs: map[string]json.RawMessage{"name": json.RawMessage(`"x"`)}}
	p3 := BuildImportCreateParams(bare, ImportCreateOptions{VMID: 104, TargetStorage: "ceph"})
	if p3.Cores != 1 || p3.Sockets != 1 {
		t.Errorf("bare guest cores/sockets = %d/%d, want 1/1", p3.Cores, p3.Sockets)
	}

	// User override wins over the normalization.
	p4 := BuildImportCreateParams(meta, ImportCreateOptions{VMID: 104, TargetStorage: "ceph", Cores: 8, Sockets: 1})
	if p4.Cores != 8 || p4.Sockets != 1 {
		t.Errorf("user override should win, got %d/%d", p4.Cores, p4.Sockets)
	}
}

func TestBuildImportCreateParams_RemapsPvscsiDisksToSata(t *testing.T) {
	// A VMware guest on pvscsi: OVMF can't drive pvscsi, so the boot disk must land on SATA
	// and the leftover pvscsi controller should default to virtio-scsi-single.
	meta := &ImportMetadata{
		Type: "vm",
		CreateArgs: map[string]json.RawMessage{
			"name":   json.RawMessage(`"win"`),
			"bios":   json.RawMessage(`"ovmf"`),
			"scsihw": json.RawMessage(`"pvscsi"`),
			"boot":   json.RawMessage(`"order=scsi0"`),
		},
		Disks: map[string]json.RawMessage{
			"scsi0": json.RawMessage(`{"volid":"nas:import/win.ova/win-disk1.vmdk"}`),
			"scsi1": json.RawMessage(`{"volid":"nas:import/win.ova/win-disk2.vmdk"}`),
		},
	}
	p := BuildImportCreateParams(meta, ImportCreateOptions{VMID: 104, TargetStorage: "ceph"})

	if p.Extra["sata0"] != "ceph:0,import-from=nas:import/win.ova/win-disk1.vmdk" {
		t.Errorf("sata0 = %q", p.Extra["sata0"])
	}
	if p.Extra["sata1"] != "ceph:0,import-from=nas:import/win.ova/win-disk2.vmdk" {
		t.Errorf("sata1 = %q", p.Extra["sata1"])
	}
	if p.SCSI0 != "" {
		t.Error("scsi0 should have been remapped off the pvscsi bus")
	}
	if p.Boot != "order=sata0;sata1" {
		t.Errorf("Boot = %q, want order=sata0;sata1", p.Boot)
	}
	if p.ScsiHW != "virtio-scsi-single" {
		t.Errorf("ScsiHW = %q, want virtio-scsi-single (pvscsi replaced)", p.ScsiHW)
	}
	if p.EFIDisk0 != "ceph:1,efitype=4m" {
		t.Errorf("efidisk0 = %q, want a synthesised EFI disk", p.EFIDisk0)
	}
}

// Past the six SATA slots a disk keeps its own slot unless one moved to SATA holds it, and
// then takes the first free SCSI slot. Two disks on one slot created the VM without one.
func TestBuildImportCreateParams_GivesEveryDiskItsOwnSlot(t *testing.T) {
	t.Parallel()
	vol := func(n int) string { return "store01:import/linux01.ova/disk" + strconv.Itoa(n) + ".vmdk" }
	spec := func(n int) string { return "store02:0,import-from=" + vol(n) }
	ideAndSixSata := func() map[string]json.RawMessage {
		disks := map[string]json.RawMessage{"ide0": json.RawMessage(`"` + vol(0) + `"`)}
		for n := range 6 {
			disks["sata"+strconv.Itoa(n)] = json.RawMessage(`"` + vol(n+1) + `"`)
		}
		return disks
	}
	withScsi0 := ideAndSixSata()
	withScsi0["scsi0"] = json.RawMessage(`"` + vol(7) + `"`)
	eightScsi, sevenSata := map[string]json.RawMessage{}, map[string]json.RawMessage{}
	for n := range 8 {
		eightScsi["scsi"+strconv.Itoa(n)] = json.RawMessage(`"` + vol(n) + `"`)
		if n < 7 {
			sevenSata["sata"+strconv.Itoa(n)] = json.RawMessage(`"` + vol(n) + `"`)
		}
	}
	onSata := map[string]string{"sata0": spec(0), "sata1": spec(1), "sata2": spec(2),
		"sata3": spec(3), "sata4": spec(4), "sata5": spec(5)}

	for _, tt := range []struct {
		name                   string
		disks                  map[string]json.RawMessage
		scsihw                 string
		past                   map[string]string // the disks past the six SATA slots
		wantHW, wantBootSuffix string
	}{
		{"an IDE disk and six SATA disks", ideAndSixSata(), "",
			map[string]string{"scsi0": spec(6)}, "virtio-scsi-single", "scsi0"},
		{"and a SCSI disk that keeps scsi0", withScsi0, "pvscsi",
			map[string]string{"scsi1": spec(6), "scsi0": spec(7)}, "pvscsi", "scsi1;scsi0"},
		// The two past the six stay on pvscsi, which a guest with VMware Tools can see.
		{"eight pvscsi disks", eightScsi, "pvscsi",
			map[string]string{"scsi6": spec(6), "scsi7": spec(7)}, "pvscsi", "scsi6;scsi7"},
		// ESXi numbers a seventh SATA disk sata6, a slot Proxmox does not have.
		{"seven SATA disks", sevenSata, "", map[string]string{"scsi0": spec(6)}, "virtio-scsi-single", "scsi0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			args := map[string]json.RawMessage{"name": json.RawMessage(`"linux01"`)}
			if tt.scsihw != "" {
				args["scsihw"] = json.RawMessage(`"` + tt.scsihw + `"`)
			}
			p := BuildImportCreateParams(&ImportMetadata{Type: "vm", CreateArgs: args, Disks: tt.disks},
				ImportCreateOptions{VMID: 101, TargetStorage: "store02"})
			got := map[string]string{}
			for k, v := range p.Extra {
				if isGuestSlotKey(k) {
					got[k] = v
				}
			}
			if p.SCSI0 != "" {
				got["scsi0"] = p.SCSI0
			}
			want := maps.Clone(onSata)
			maps.Copy(want, tt.past)
			wantBoot := "order=sata0;sata1;sata2;sata3;sata4;sata5;" + tt.wantBootSuffix
			if !maps.Equal(got, want) || p.ScsiHW != tt.wantHW || p.Boot != wantBoot {
				t.Errorf("disks %v, scsihw %q, boot %q; want %v, %q, %q",
					got, p.ScsiHW, p.Boot, want, tt.wantHW, wantBoot)
			}
		})
	}
}

func TestBuildImportCreateParams_SynthesisesEfidiskForOVMF(t *testing.T) {
	// An OVMF guest with only a data disk (no EFI vars disk in the source, as with a VMware
	// OVA) must get a fresh efidisk0 on the target storage, or it won't boot.
	ovmf := &ImportMetadata{
		Type: "vm",
		CreateArgs: map[string]json.RawMessage{
			"name":   json.RawMessage(`"win"`),
			"bios":   json.RawMessage(`"ovmf"`),
			"ostype": json.RawMessage(`"win11"`),
		},
		Disks: map[string]json.RawMessage{
			"scsi0": json.RawMessage(`{"volid":"nas:import/win.ova/win-disk1.vmdk"}`),
		},
	}
	p := BuildImportCreateParams(ovmf, ImportCreateOptions{VMID: 104, TargetStorage: "ceph"})
	if p.EFIDisk0 != "ceph:1,efitype=4m" {
		t.Errorf("efidisk0 = %q, want %q", p.EFIDisk0, "ceph:1,efitype=4m")
	}

	// SeaBIOS guests must NOT get an efidisk.
	seabios := &ImportMetadata{
		Type: "vm",
		CreateArgs: map[string]json.RawMessage{
			"name": json.RawMessage(`"lin"`),
			"bios": json.RawMessage(`"seabios"`),
		},
		Disks: map[string]json.RawMessage{
			"scsi0": json.RawMessage(`{"volid":"nas:import/lin.ova/lin-disk1.vmdk"}`),
		},
	}
	ps := BuildImportCreateParams(seabios, ImportCreateOptions{VMID: 105, TargetStorage: "ceph"})
	if ps.EFIDisk0 != "" {
		t.Errorf("seabios guest should not get an efidisk0, got %q", ps.EFIDisk0)
	}

	// When the source DOES carry an EFI vars disk (e.g. ESXi nvram), keep the imported one —
	// don't clobber it with a synthesised blank. sampleMetadata has an efidisk0 nvram disk.
	pk := BuildImportCreateParams(sampleMetadata(), ImportCreateOptions{VMID: 106, TargetStorage: "local-lvm"})
	if got := pk.EFIDisk0; got != "local-lvm:0,import-from=esxi:ha/ds/web01/web01.nvram" {
		t.Errorf("imported efidisk0 was overwritten: %q", got)
	}
}

func TestParsedDisks_ObjectAndStringForms(t *testing.T) {
	meta := sampleMetadata()
	disks := meta.ParsedDisks()
	if got := disks["scsi0"].Volid; got != "esxi:ha/ds/web01/web01.vmdk" {
		t.Errorf("scsi0 volid = %q", got)
	}
	if got := disks["scsi0"].ImageFormat; got != "vmdk" {
		t.Errorf("scsi0 image-format = %q, want vmdk", got)
	}
	if got := disks["scsi1"].Volid; got != "esxi:ha/ds/web01/web01_1.vmdk" {
		t.Errorf("scsi1 (bare string) volid = %q", got)
	}
}

func TestFlatCreateArgs_FlattensScalars(t *testing.T) {
	meta := &ImportMetadata{
		CreateArgs: map[string]json.RawMessage{
			"name":   json.RawMessage(`"web01"`),
			"cores":  json.RawMessage(`4`),
			"onboot": json.RawMessage(`true`),
		},
	}
	args := meta.FlatCreateArgs()
	if args["name"] != "web01" {
		t.Errorf("name = %q", args["name"])
	}
	if args["cores"] != "4" {
		t.Errorf("cores = %q, want 4", args["cores"])
	}
	if args["onboot"] != "1" {
		t.Errorf("onboot = %q, want 1", args["onboot"])
	}
}

func TestImportMetadataDecode_FromJSON(t *testing.T) {
	raw := `{
		"type": "vm",
		"source": "ova",
		"create-args": {"name": "appliance", "cores": 2, "memory": 4096},
		"disks": {"scsi0": {"volid": "local:import/app.ova/disk1.vmdk", "size": 1024}},
		"net": {"net0": {"model": "e1000"}},
		"warnings": [{"type": "ova-needs-extracting"}, {"type": "efi-state-lost"}]
	}`
	var meta ImportMetadata
	if err := json.Unmarshal([]byte(raw), &meta); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if meta.Source != "ova" {
		t.Errorf("source = %q", meta.Source)
	}
	if len(meta.Warnings) != 2 || meta.Warnings[0].Type != "ova-needs-extracting" {
		t.Errorf("warnings = %+v", meta.Warnings)
	}
	if d := meta.ParsedDisks()["scsi0"]; d.Volid != "local:import/app.ova/disk1.vmdk" {
		t.Errorf("disk volid = %q", d.Volid)
	}
	if meta.FlatCreateArgs()["memory"] != "4096" {
		t.Errorf("memory flatten = %q", meta.FlatCreateArgs()["memory"])
	}
}

// An imported disk's drive string is the allocation, the import source and the sorted
// options, and nothing the caller gave can name another volume or restructure it.
func TestImportVMDisk(t *testing.T) {
	var form map[string][]string
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes/pve1/qemu/101/config": func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			form = r.PostForm
			jsonResponse(w, "UPID:pve1:0000A1B2:00C0FFEE:66F1A2B3:qmconfig:101:user@pam!test:")
		},
	})
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	ok := ImportDiskParams{Bus: "scsi", Index: 1, Storage: "store01", Source: "store02:import/a.qcow2",
		Format: "raw", Options: map[string]string{"discard": "on", "cache": "none"}, Digest: "aabbccdd"}
	if upid, err := c.ImportVMDisk(context.Background(), "pve1", 101, ok); err != nil || upid == "" {
		t.Fatalf("ImportVMDisk = %q, %v", upid, err)
	}
	if got, want := form["scsi1"], []string{"store01:0,import-from=store02:import/a.qcow2,format=raw,cache=none,discard=on"}; len(got) != 1 || got[0] != want[0] {
		t.Errorf("scsi1 = %q, want %q", got, want)
	}

	for name, mutate := range map[string]func(*ImportDiskParams){
		"a path":                 func(p *ImportDiskParams) { p.Source = "/etc/passwd" },
		"a guest's volume":       func(p *ImportDiskParams) { p.Source = "store01:101/vm-101-disk-0.raw" },
		"a nested path":          func(p *ImportDiskParams) { p.Source = "store02:import/../101/a.raw" },
		"a comma in source":      func(p *ImportDiskParams) { p.Source = "store02:import/a,file=store01:x" },
		"a second source":        func(p *ImportDiskParams) { p.Options = map[string]string{"import-from": "store01:x"} },
		"a file option":          func(p *ImportDiskParams) { p.Options = map[string]string{"FILE": "store01:x"} },
		"a comma in a value":     func(p *ImportDiskParams) { p.Options = map[string]string{"cache": "none,file=store01:x"} },
		"no digest":              func(p *ImportDiskParams) { p.Digest = "" },
		"a storage with a colon": func(p *ImportDiskParams) { p.Storage = "store01:5" },
	} {
		p := ok
		mutate(&p)
		if _, err := c.ImportVMDisk(context.Background(), "pve1", 101, p); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: err = %v, want ErrInvalidInput", name, err)
		}
	}
}
