package proxmox

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// GetStorageContentByType is like GetStorageContent but filters server-side by content
// type via GET /nodes/{node}/storage/{storage}/content?content=<type>. Pass content
// "import" to list the importable OVAs/OVFs on a directory/NFS pool, or the importable
// guests exposed by an ESXi-type storage.
func (c *Client) GetStorageContentByType(ctx context.Context, node, storage, content string) ([]StorageContent, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	if storage == "" {
		return nil, fmt.Errorf("storage name is required")
	}
	path := "/nodes/" + url.PathEscape(node) + "/storage/" + url.PathEscape(storage) + "/content"
	if content != "" {
		q := url.Values{}
		q.Set("content", content)
		path += "?" + q.Encode()
	}
	var items []StorageContent
	if err := c.do(ctx, path, &items); err != nil {
		return nil, fmt.Errorf("get %q content on %s/%s: %w", content, node, storage, err)
	}
	return items, nil
}

// GetImportMetadata parses an importable source (OVA/OVF or ESXi VMX) via
// GET /nodes/{node}/storage/{storage}/import-metadata?volume=<volname> and returns the
// guest definition used to pre-fill a create-with-import-from call.
//
// The `volume` parameter must be the storage-RELATIVE volname (e.g. "import/x.ova" or
// "ha-datacenter/ds/VM/VM.vmx"), NOT the full volid ("store:import/x.ova"): the endpoint is
// already scoped to the storage by its URL path, so PVE runs parse_volname on whatever is
// passed and a leading "<storage>:" makes it fail with "unable to parse directory volume
// name". Callers pass the full volid as listed by the content API, so we strip the prefix
// here. It is passed as a query parameter so its ':' and '/' are percent-encoded.
func (c *Client) GetImportMetadata(ctx context.Context, node, storage, volume string) (*ImportMetadata, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	if storage == "" {
		return nil, fmt.Errorf("storage name is required")
	}
	if volume == "" {
		return nil, fmt.Errorf("volume is required")
	}
	volname := strings.TrimPrefix(volume, storage+":")
	q := url.Values{}
	q.Set("volume", volname)
	path := "/nodes/" + url.PathEscape(node) + "/storage/" + url.PathEscape(storage) + "/import-metadata?" + q.Encode()
	var meta ImportMetadata
	if err := c.do(ctx, path, &meta); err != nil {
		return nil, fmt.Errorf("get import metadata for %s on %s/%s: %w", volume, node, storage, err)
	}
	return &meta, nil
}

// GetNextVMID returns the next free guest ID from GET /cluster/nextid. Proxmox returns
// the id as a JSON string in most versions, but a bare number is also accepted.
func (c *Client) GetNextVMID(ctx context.Context) (int, error) {
	var raw json.RawMessage
	if err := c.do(ctx, "/cluster/nextid", &raw); err != nil {
		return 0, fmt.Errorf("get next vmid: %w", err)
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		id, convErr := strconv.Atoi(s)
		if convErr != nil {
			return 0, fmt.Errorf("parse next vmid %q: %w", s, convErr)
		}
		return id, nil
	}
	var n int
	if err := json.Unmarshal(raw, &n); err == nil {
		return n, nil
	}
	return 0, fmt.Errorf("unexpected next vmid response: %s", string(raw))
}

// ParsedDisks returns ImportMetadata.Disks decoded into ImportDisk values keyed by bus
// slot (e.g. "scsi0", "efidisk0"). It tolerates both the object form
// ({"volid":..., "size":..., "image-format":...}) and a bare volid string.
func (m *ImportMetadata) ParsedDisks() map[string]ImportDisk {
	out := make(map[string]ImportDisk, len(m.Disks))
	for slot, raw := range m.Disks {
		var d ImportDisk
		if err := json.Unmarshal(raw, &d); err == nil && d.Volid != "" {
			out[slot] = d
			continue
		}
		var volid string
		if err := json.Unmarshal(raw, &volid); err == nil && volid != "" {
			out[slot] = ImportDisk{Volid: volid}
		}
	}
	return out
}

// FlatCreateArgs returns the source guest's create-args with values flattened to plain
// strings, for display in the import wizard and for the import-job detail.
func (m *ImportMetadata) FlatCreateArgs() map[string]string {
	return flattenRawStringMap(m.CreateArgs)
}

// ImportCreateOptions configures BuildImportCreateParams — the target placement and the
// user's choices for a single guest import. The zero value of an override field means "keep
// the value parsed from the source"; a non-zero value replaces it. Adding hardware (extra
// disks/NICs) is intentionally out of scope — only the guest the source defines is created,
// with its settings adjustable.
type ImportCreateOptions struct {
	VMID           int
	Name           string // overrides the metadata name when non-empty
	TargetStorage  string // storage that imported disks are allocated on (required)
	WorkingStorage string // optional import-working-storage (file-based, images content)
	Bridge         string // optional; when set, a net0 is synthesised from the source NIC
	DiskFormat     string // optional target disk format override (qcow2|raw|vmdk)
	StartAfter     bool   // boot the VM once all disks have finished importing
	LiveImport     bool   // boot the VM while disks stream in (live-restore=1) — data-loss on failure

	// Guest-config overrides (empty/zero = keep the source-derived value).
	Cores       int
	Sockets     int
	MemoryMiB   int
	CPUType     string
	OSType      string
	BIOS        string
	Machine     string
	ScsiHW      string
	Pool        string
	Tags        string
	Description string
	OnBoot      *bool
	Agent       *bool
	Numa        *bool

	// Network options applied to the synthesised net0 (only when Bridge is set).
	NetModel   string // overrides the source NIC model (virtio/e1000/vmxnet3/...)
	VLANTag    int    // 802.1q tag; 0 = untagged
	Firewall   *bool  // enable the PVE firewall on the NIC
	MACAddr    string // overrides the source MAC
	RateLimit  string // MB/s cap (PVE "rate"); empty = unlimited
	MTU        int    // 0 = default
	Multiqueue int    // 0 = disabled
}

// BuildImportCreateParams maps a parsed ImportMetadata plus the user's placement choices
// into CreateVMParams for POST /nodes/{node}/qemu. Well-known create-args become typed
// fields; every other create-arg is forwarded verbatim through Extra so the full guest
// definition round-trips (ostype/bios/machine/smbios1/...). Each source disk is emitted
// as "<targetStorage>:0,import-from=<sourceVolid>[,format=...]" on its original bus slot,
// which is what triggers Proxmox's disk conversion/copy.
func BuildImportCreateParams(meta *ImportMetadata, opts ImportCreateOptions) CreateVMParams {
	p := CreateVMParams{VMID: opts.VMID, Extra: map[string]string{}}
	args := flattenRawStringMap(meta.CreateArgs)

	mapped := map[string]bool{
		"name": true, "cores": true, "sockets": true, "memory": true,
		"ostype": true, "bios": true, "scsihw": true, "machine": true,
		"cpu": true, "boot": true,
	}
	p.Name = args["name"]
	p.Cores, p.Sockets = NormalizeVCPU(atoiSafe(args["cores"]), atoiSafe(args["sockets"]))
	p.Memory = atoiSafe(args["memory"])
	p.OSType = args["ostype"]
	p.BIOS = args["bios"]
	p.ScsiHW = args["scsihw"]
	p.Machine = args["machine"]
	p.CPUType = args["cpu"]
	p.Boot = args["boot"]

	// Forward the create-args CreateVM has no typed field for verbatim (smbios1,
	// serialN). Disk and NIC slots are handled below from the dedicated maps, so skip
	// anything that looks like one. Any other key a typed field owns is dropped, as
	// CreateVM refuses it in Extra: PVE's import metadata produces none beyond
	// `mapped` (ESXiPlugin get_create_args, OVF.pm).
	for k, v := range args {
		if mapped[k] || v == "" || isGuestSlotKey(k) || vmCreateOwnedKeys[k] {
			continue
		}
		p.Extra[k] = v
	}

	if opts.Name != "" {
		p.Name = opts.Name
	}

	// User overrides win over the source-derived values.
	if opts.Cores > 0 {
		p.Cores = opts.Cores
	}
	if opts.Sockets > 0 {
		p.Sockets = opts.Sockets
	}
	if opts.MemoryMiB > 0 {
		p.Memory = opts.MemoryMiB
	}
	if opts.CPUType != "" {
		p.CPUType = opts.CPUType
	}
	// Default the CPU model to x86-64-v2-AES (Proxmox's own default for new VMs) when neither
	// the source nor the user specified one. QEMU's bare default, kvm64, lacks SSE4.2/POPCNT,
	// which modern guests — notably Windows 11 — require to boot; without this an imported
	// Win11 guest hangs at boot even though a native Proxmox import (which sets this) boots.
	if p.CPUType == "" {
		p.CPUType = "x86-64-v2-AES"
	}
	if opts.OSType != "" {
		p.OSType = opts.OSType
	}
	if opts.BIOS != "" {
		p.BIOS = opts.BIOS
	}
	if opts.Machine != "" {
		p.Machine = opts.Machine
	}
	if opts.ScsiHW != "" {
		p.ScsiHW = opts.ScsiHW
	}
	if opts.Pool != "" {
		p.Pool = opts.Pool
	}
	if opts.Tags != "" {
		p.Tags = opts.Tags
	}
	if opts.Description != "" {
		p.Description = opts.Description
	}
	if opts.OnBoot != nil {
		p.OnBoot = opts.OnBoot
	}
	if opts.Numa != nil {
		p.Numa = opts.Numa
	}
	if opts.Agent != nil {
		if *opts.Agent {
			p.Agent = "1"
		} else {
			p.Agent = "0"
		}
	}

	// Map imported disks onto SATA. OVMF has no VMware-PVSCSI UEFI driver (upstream disabled
	// it — no maintainer), so a boot disk left on pvscsi is invisible to the firmware; and
	// re-homing a VMware guest's boot disk onto VirtIO-SCSI instead would BSOD it (the driver
	// isn't marked boot-critical). SATA is understood by both the firmware and any guest OS,
	// so — like Proxmox's own importer and every VMware→PVE migration guide — we place imported
	// data disks on SATA (sata0..5) and leave the user to switch to VirtIO-SCSI post-import
	// after installing drivers. Special slots (efidisk0/tpmstate0) keep their identity.
	parsed := meta.ParsedDisks()
	dataSlots := make([]string, 0, len(parsed))
	for slot, disk := range parsed {
		if disk.Volid == "" {
			continue
		}
		if slot == "efidisk0" || slot == "tpmstate0" {
			p.setDisk(slot, importFromSpec(opts, disk.Volid))
			continue
		}
		dataSlots = append(dataSlots, slot)
	}
	sort.Slice(dataSlots, func(i, j int) bool { return diskSlotLess(dataSlots[i], dataSlots[j]) })
	targets := importDiskTargets(dataSlots)
	bootOrder := make([]string, 0, len(dataSlots))
	movedOffScsi, movedOntoScsi, onScsi := false, false, false
	for i, slot := range dataSlots {
		target := targets[i]
		if strings.HasPrefix(slot, "scsi") && target != slot {
			movedOffScsi = true
		}
		if strings.HasPrefix(target, "scsi") {
			onScsi = true
			if !strings.HasPrefix(slot, "scsi") {
				movedOntoScsi = true
			}
		}
		p.setDisk(target, importFromSpec(opts, parsed[slot].Volid))
		bootOrder = append(bootOrder, target)
	}
	if len(bootOrder) > 0 {
		// Replace the source boot order (which references the old, now-remapped slots) with
		// the actual disks so the firmware finds the bootloader.
		p.Boot = "order=" + strings.Join(bootOrder, ";")
	}
	// A pvscsi controller left with no SCSI disk is useless and is the exact thing OVMF can't
	// drive; default it to virtio-scsi-single (matching Proxmox's importer). One that still holds
	// disks past the six SATA slots stays: the guest's pvscsi driver (VMware Tools) is what lets it
	// see them, where VirtIO SCSI needs drivers a Windows guest has yet to get, and OVMF boots from
	// SATA. With no controller named, a disk moved off or onto SCSI gets virtio-scsi-single.
	switch {
	case p.ScsiHW == "pvscsi" && movedOffScsi && !onScsi:
		p.ScsiHW = "virtio-scsi-single"
	case p.ScsiHW == "" && (movedOffScsi || movedOntoScsi):
		p.ScsiHW = "virtio-scsi-single"
	}

	// OVMF/UEFI guests need an EFI vars disk to persist their NVRAM boot entries. Source OVAs
	// (e.g. from VMware) don't carry a PVE-compatible one — that's the "efi-state-lost" import
	// warning — so, matching Proxmox's own importer, synthesise a fresh efidisk0 on the target
	// storage when the guest is OVMF and none was imported from the source. Without this the
	// firmware has nowhere to store its boot entry and the guest won't boot. No format= is set
	// so PVE picks the right one per storage (qcow2 on file, raw on Ceph/LVM).
	if p.BIOS == "ovmf" {
		if p.EFIDisk0 == "" {
			p.EFIDisk0 = opts.TargetStorage + ":1,efitype=4m"
		}
	}

	if opts.WorkingStorage != "" {
		p.Extra["import-working-storage"] = opts.WorkingStorage
	}
	if opts.Bridge != "" {
		p.Net0 = buildImportNet(meta, opts)
	}
	// Live import boots the guest while disks stream in, so it already implies start.
	// Emitting both live-restore=1 and start=1 is redundant (and PVE may reject the pair),
	// so the two options are mutually exclusive here — live import wins.
	if opts.LiveImport {
		p.Extra["live-restore"] = "1"
	} else if opts.StartAfter {
		p.Start = true
	}
	return p
}

// importDiskTargets places the data disks, given in slot order: the first six on sata0–sata5
// (SATA has six), the rest on their own slots. A disk whose own slot one of the first six
// now holds (a SATA one, once there are more than six), or that Proxmox does not have,
// goes on the first free SCSI slot, where the other disks past the six keep theirs. Two
// disks on one slot would create the VM without one of them, and Proxmox would not say so:
// it checks a boot entry's name, not a repeat (qemu-server verify_bootdev).
func importDiskTargets(slots []string) []string {
	targets := make([]string, len(slots))
	used := make(map[string]bool, len(slots))
	for i, slot := range slots {
		switch {
		case i < 6:
			targets[i] = "sata" + strconv.Itoa(i)
		case !used[slot] && fitsBus(slot):
			targets[i] = slot
		default:
			continue
		}
		used[targets[i]] = true
	}
	next := 0
	for i := range targets {
		for targets[i] == "" {
			if s := "scsi" + strconv.Itoa(next); !used[s] {
				targets[i], used[s] = s, true
			}
			next++
		}
	}
	return targets
}

// fitsBus reports whether Proxmox has the slot: ESXi numbers a bus's disks past
// what Proxmox offers (a seventh SATA disk is sata6, and Proxmox stops at sata5).
func fitsBus(slot string) bool {
	bus, index := splitSlot(slot)
	limit, ok := MaxDiskIndex(bus)
	return ok && index <= limit
}

// setDisk puts a disk on its slot: the typed field for a slot CreateVM owns,
// Extra for any other.
func (p *CreateVMParams) setDisk(slot, spec string) {
	switch slot {
	case "scsi0":
		p.SCSI0 = spec
	case "ide2":
		p.IDE2 = spec
	case "efidisk0":
		p.EFIDisk0 = spec
	case "tpmstate0":
		p.TPMState0 = spec
	default:
		p.Extra[slot] = spec
	}
}

// importFromSpec builds a create-with-import-from disk spec that allocates a new volume on
// the target storage and streams the source disk into it.
func importFromSpec(opts ImportCreateOptions, volid string) string {
	spec := opts.TargetStorage + ":0,import-from=" + volid
	if opts.DiskFormat != "" {
		spec += ",format=" + opts.DiskFormat
	}
	return spec
}

// diskSlotLess orders bus slots naturally (by bus name, then numeric index) so disk
// remapping is deterministic — e.g. scsi0 < scsi1 < scsi10 (not lexical scsi0 < scsi10 < scsi1).
func diskSlotLess(a, b string) bool {
	pa, na := splitSlot(a)
	pb, nb := splitSlot(b)
	if pa != pb {
		return pa < pb
	}
	return na < nb
}

// splitSlot splits a bus slot like "scsi10" into its prefix ("scsi") and index (10).
func splitSlot(s string) (prefix string, index int) {
	i := 0
	for i < len(s) && (s[i] < '0' || s[i] > '9') {
		i++
	}
	index, _ = strconv.Atoi(s[i:])
	return s[:i], index
}

// NormalizeVCPU folds a socket-expressed vCPU count into cores. VMware/ESXi reports vCPUs as
// sockets with no per-socket core count (numvcpus=N, coresPerSocket=1), which import-metadata
// surfaces as sockets=N and no "cores". Importing that verbatim makes an N-socket × 1-core
// guest — wrong, because Windows client editions cap sockets (Win11 Pro=2, Home=1), so the
// guest silently loses vCPUs and shows a single core. When cores is unset it returns the whole
// count as cores on one socket (the universally-usable topology); an explicit core count (a
// deliberate topology) is preserved. Used by both BuildImportCreateParams and the import
// metadata endpoint so the wizard shows exactly what the import will produce.
func NormalizeVCPU(cores, sockets int) (normCores, normSockets int) {
	if cores == 0 {
		if sockets < 1 {
			sockets = 1
		}
		return sockets, 1
	}
	return cores, sockets
}

// buildImportNet synthesises a net0 spec bound to the chosen bridge. The model and MAC
// default to the source's first NIC (preserving them across the migration) but are
// overridable, as are the VLAN tag, firewall, rate limit, MTU and multiqueue — e.g.
// "virtio=AA:BB:..,bridge=vmbr0,tag=10,firewall=1".
func buildImportNet(meta *ImportMetadata, opts ImportCreateOptions) string {
	model := opts.NetModel
	mac := opts.MACAddr
	if model == "" || mac == "" {
		for _, raw := range meta.Net {
			var n struct {
				Model   string `json:"model"`
				Macaddr string `json:"macaddr"`
			}
			if err := json.Unmarshal(raw, &n); err == nil {
				if model == "" && n.Model != "" {
					model = n.Model
				}
				if mac == "" {
					mac = n.Macaddr
				}
			}
			break
		}
	}
	if model == "" {
		model = "virtio"
	}

	spec := model
	if mac != "" {
		spec += "=" + mac
	}
	spec += ",bridge=" + opts.Bridge
	if opts.VLANTag > 0 {
		spec += ",tag=" + strconv.Itoa(opts.VLANTag)
	}
	if opts.Firewall != nil {
		if *opts.Firewall {
			spec += ",firewall=1"
		} else {
			spec += ",firewall=0"
		}
	}
	if opts.RateLimit != "" {
		spec += ",rate=" + opts.RateLimit
	}
	if opts.MTU > 0 {
		spec += ",mtu=" + strconv.Itoa(opts.MTU)
	}
	if opts.Multiqueue > 0 {
		spec += ",queues=" + strconv.Itoa(opts.Multiqueue)
	}
	return spec
}

// isGuestSlotKey reports whether a create-arg key is a disk or NIC slot that this package
// emits from the dedicated Disks/Net maps rather than forwarding verbatim.
func isGuestSlotKey(key string) bool {
	for _, prefix := range []string{"scsi", "virtio", "sata", "ide", "net", "efidisk", "tpmstate"} {
		if len(key) > len(prefix) && key[:len(prefix)] == prefix {
			rest := key[len(prefix):]
			if _, err := strconv.Atoi(rest); err == nil {
				return true
			}
		}
	}
	return false
}

// flattenRawStringMap converts raw JSON create-arg values to plain strings suitable for
// resubmission to POST /qemu (numbers/bools formatted, strings unquoted).
func flattenRawStringMap(m map[string]json.RawMessage) map[string]string {
	out := make(map[string]string, len(m))
	for k, raw := range m {
		out[k] = jsonRawToString(raw)
	}
	return out
}

func jsonRawToString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var v interface{}
	if err := json.Unmarshal(raw, &v); err != nil {
		return string(raw)
	}
	switch t := v.(type) {
	case string:
		return t
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		if t {
			return "1"
		}
		return "0"
	default:
		return string(raw)
	}
}

func atoiSafe(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

// ImportDiskSourceRe is the one volume an Import Hard Disk takes: a file of an
// import storage, <storage>:import/<file>. It names no path and no other
// volume type, so the disk of another guest, an ESXi source's VMX and an absolute
// path (which only root@pam may give) are all outside it.
var ImportDiskSourceRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]*:import/[^/,=\x00-\x1f\x7f]+$`)

// ImportDiskFormats are the image formats an Import Hard Disk takes
// (HDEdit.js importFormats: qcow2, vmdk, raw).
var ImportDiskFormats = []string{"qcow2", "raw", "vmdk"}

// importDiskForbiddenOptions are the keys of a drive string the import writes
// itself or that would name another volume: a second import-from, file and its
// alias volume, and the format the allocation names.
var importDiskForbiddenOptions = []string{"import-from", "file", "volume", "format"}

// ImportDiskParams is one Import Hard Disk: the new drive
// <bus><index>: <storage>:0,import-from=<source>[,format=<format>][,<options>].
type ImportDiskParams struct {
	Bus     string
	Index   int
	Storage string // storage the new volume is allocated on
	Source  string // ImportDiskSourceRe
	Format  string // "" lets the storage decide
	// Options are the new disk's own options (cache, discard, iothread, ...),
	// as parsed key/value pairs. Never an import-from, file, volume or format.
	Options map[string]string
	Digest  string // config digest the slot was chosen against; required
}

// DiskKey is the VM config key the import writes, e.g. "scsi1".
func (p ImportDiskParams) DiskKey() string { return p.Bus + strconv.Itoa(p.Index) }

// Validate rejects what would restructure the drive string.
func (p ImportDiskParams) Validate() error {
	maxIndex, known := MaxDiskIndex(p.Bus)
	if !known {
		return fmt.Errorf("%w: bus must be one of: %s", ErrInvalidInput, strings.Join(DiskBuses, ", "))
	}
	if p.Index < 0 || p.Index > maxIndex {
		return fmt.Errorf("%w: %s index must be between 0 and %d", ErrInvalidInput, p.Bus, maxIndex)
	}
	if p.Storage == "" || strings.ContainsAny(p.Storage, ":,=") {
		return fmt.Errorf("%w: storage %q is not a storage id", ErrInvalidInput, p.Storage)
	}
	if !ImportDiskSourceRe.MatchString(p.Source) {
		return fmt.Errorf("%w: source must be an image of an import storage, <storage>:import/<file>", ErrInvalidInput)
	}
	if p.Format != "" && !slices.Contains(ImageFormats, p.Format) {
		return fmt.Errorf("%w: format must be one of: %s", ErrInvalidInput, strings.Join(ImageFormats, ", "))
	}
	if p.Digest == "" {
		return fmt.Errorf("%w: digest is required, from the config read that chose this slot", ErrInvalidInput)
	}
	for k, v := range p.Options {
		if k == "" || v == "" || strings.ContainsAny(k+v, ",\x00\n\r") || strings.Contains(k, "=") ||
			slices.Contains(importDiskForbiddenOptions, strings.ToLower(k)) {
			return fmt.Errorf("%w: option %q cannot be set on an imported disk", ErrInvalidInput, k)
		}
	}
	return nil
}

// ImportVMDisk imports an image of an import storage as a new disk of a VM,
// through POST /nodes/{node}/qemu/{vmid}/config, the asynchronous config API
// (qemu-server update_vm_async), and returns its task. It is the one place a
// config write carries import-from: the PUT route and VM create refuse it
// (handlers refuseImportFrom), because only this call's handler checks the
// source and holds manage:vm_import.
func (c *Client) ImportVMDisk(ctx context.Context, node string, vmid int, params ImportDiskParams) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	if err := validateVMID(vmid); err != nil {
		return "", err
	}
	if err := params.Validate(); err != nil {
		return "", err
	}
	value := params.Storage + ":0,import-from=" + params.Source
	if params.Format != "" {
		value += ",format=" + params.Format
	}
	for _, k := range slices.Sorted(maps.Keys(params.Options)) {
		value += "," + k + "=" + params.Options[k]
	}
	form := url.Values{}
	form.Set(params.DiskKey(), value)
	form.Set("digest", params.Digest)
	var upid string
	path := "/nodes/" + url.PathEscape(node) + "/qemu/" + strconv.Itoa(vmid) + "/config"
	if err := c.doPost(ctx, path, form, &upid); err != nil {
		return "", fmt.Errorf("import disk into VM %d on %s: %w", vmid, node, err)
	}
	return upid, nil
}
