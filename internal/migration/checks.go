package migration

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// RunPreFlightChecks performs all pre-flight validations for a migration.
func RunPreFlightChecks(
	ctx context.Context,
	sourceClient *proxmox.Client,
	targetClient *proxmox.Client,
	sourceNode string,
	targetNode string,
	vmid int,
	vmType string,
	migrationType string,
	migrationMode string,
	storageMap StorageMapping,
	networkMap NetworkMapping,
	targetVMID int,
	targetStorage string,
	diskFormat string,
) (*PreFlightReport, error) {
	report := &PreFlightReport{
		Checks: make([]CheckResult, 0),
		Passed: true,
	}

	// For intra-cluster migration, source and target clients are the same
	// and we only need basic checks. The guest keeps its VMID on such a move,
	// so there is no VMID to check: the check said "Proxmox will auto-assign",
	// which cannot happen, or with a VMID given flagged the guest's own.
	if migrationType == TypeIntraCluster {
		report.addCheck(checkTargetNodeOnline(ctx, sourceClient, targetNode))
		if vmType == VMTypeLXC && (migrationMode == ModeStorage || migrationMode == ModeBoth) {
			report.addCheck(checkContainerVolumes(ctx, sourceClient, sourceNode, targetNode, vmid, migrationMode, storageMap, targetStorage, diskFormat))
		}
		if vmType == VMTypeQEMU && migrationMode == ModeBoth {
			report.addCheck(checkVMDisks(ctx, sourceClient, sourceNode, targetNode, vmid, storageMap, targetStorage, diskFormat))
		}
		return report, nil
	}

	// Cross-cluster checks.
	report.addCheck(checkPVEVersion(ctx, sourceClient, sourceNode))
	report.addCheck(checkPVEVersion(ctx, targetClient, targetNode))
	report.addCheck(checkCPUCompatibility(ctx, sourceClient, targetClient, sourceNode, targetNode))
	report.addCheck(checkTargetNodeOnline(ctx, targetClient, targetNode))
	report.addCheck(checkNotHAResource(ctx, sourceClient, vmid, vmType))

	if targetVMID > 0 {
		report.addCheck(checkTargetVMIDAvailable(ctx, targetClient, targetNode, targetVMID, vmType))
	}

	// The storages the guest's volumes are on count as well, each mapped to
	// itself when the map lacks it: that is what the migration sends.
	_, storages := guestBridgesAndStorages(ctx, sourceClient, sourceNode, vmid, vmType)
	report.addCheck(checkStorageMappings(ctx, targetClient, targetNode, withUnmappedStorages(storageMap, storages)))
	report.addCheck(checkNetworkMappings(ctx, targetClient, targetNode, networkMap))

	return report, nil
}

func (r *PreFlightReport) addCheck(result CheckResult) {
	r.Checks = append(r.Checks, result)
	if result.Severity == SeverityFail {
		r.Passed = false
	}
}

func checkPVEVersion(ctx context.Context, client *proxmox.Client, node string) CheckResult {
	status, err := client.GetNodeStatus(ctx, node)
	if err != nil {
		return CheckResult{
			Name:     "pve_version",
			Severity: SeverityFail,
			Message:  fmt.Sprintf("Failed to get node status for %s: %v", node, err),
		}
	}

	// PVE version looks like "pve-manager/7.4-15/..." — we need major >= 7.
	ver := status.PVEVersion
	if ver == "" {
		return CheckResult{
			Name:     "pve_version",
			Severity: SeverityWarn,
			Message:  fmt.Sprintf("Could not determine PVE version for %s", node),
		}
	}

	// Extract major version.
	parts := strings.SplitN(ver, "/", 3)
	if len(parts) >= 2 {
		verParts := strings.SplitN(parts[1], ".", 2)
		if len(verParts) >= 1 {
			major := verParts[0]
			if major >= "7" {
				return CheckResult{
					Name:     "pve_version",
					Severity: SeverityPass,
					Message:  fmt.Sprintf("PVE version %s on %s supports remote migration", parts[1], node),
				}
			}
			return CheckResult{
				Name:     "pve_version",
				Severity: SeverityFail,
				Message:  fmt.Sprintf("PVE version %s on %s does not support remote migration (requires >= 7.0)", parts[1], node),
			}
		}
	}

	return CheckResult{
		Name:     "pve_version",
		Severity: SeverityWarn,
		Message:  fmt.Sprintf("Could not parse PVE version %q for %s", ver, node),
	}
}

func checkCPUCompatibility(ctx context.Context, srcClient, tgtClient *proxmox.Client, srcNode, tgtNode string) CheckResult {
	srcStatus, err := srcClient.GetNodeStatus(ctx, srcNode)
	if err != nil {
		return CheckResult{
			Name:     "cpu_compatibility",
			Severity: SeverityWarn,
			Message:  fmt.Sprintf("Could not get source node CPU info: %v", err),
		}
	}

	tgtStatus, err := tgtClient.GetNodeStatus(ctx, tgtNode)
	if err != nil {
		return CheckResult{
			Name:     "cpu_compatibility",
			Severity: SeverityWarn,
			Message:  fmt.Sprintf("Could not get target node CPU info: %v", err),
		}
	}

	srcFlags := parseFlags(srcStatus.CPUInfo.Flags)
	tgtFlags := parseFlags(tgtStatus.CPUInfo.Flags)

	// Check critical CPU flags needed for live migration.
	criticalFlags := []string{"vmx", "svm"} // Intel VT-x / AMD-V
	var missing []string
	for _, flag := range criticalFlags {
		if srcFlags[flag] && !tgtFlags[flag] {
			missing = append(missing, flag)
		}
	}

	if len(missing) > 0 {
		return CheckResult{
			Name:     "cpu_compatibility",
			Severity: SeverityWarn,
			Message:  fmt.Sprintf("Target node %s missing CPU flags: %s", tgtNode, strings.Join(missing, ", ")),
		}
	}

	return CheckResult{
		Name:     "cpu_compatibility",
		Severity: SeverityPass,
		Message:  fmt.Sprintf("CPU compatibility OK (source: %s, target: %s)", srcStatus.CPUInfo.Model, tgtStatus.CPUInfo.Model),
	}
}

func checkTargetNodeOnline(ctx context.Context, client *proxmox.Client, node string) CheckResult {
	nodes, err := client.GetNodes(ctx)
	if err != nil {
		return CheckResult{
			Name:     "target_node_online",
			Severity: SeverityFail,
			Message:  fmt.Sprintf("Failed to list nodes: %v", err),
		}
	}

	for _, n := range nodes {
		if n.Node == node {
			if n.Status == "online" {
				return CheckResult{
					Name:     "target_node_online",
					Severity: SeverityPass,
					Message:  fmt.Sprintf("Target node %s is online", node),
				}
			}
			return CheckResult{
				Name:     "target_node_online",
				Severity: SeverityFail,
				Message:  fmt.Sprintf("Target node %s is %s", node, n.Status),
			}
		}
	}

	return CheckResult{
		Name:     "target_node_online",
		Severity: SeverityFail,
		Message:  fmt.Sprintf("Target node %s not found in cluster", node),
	}
}

// checkContainerVolumes finds what Proxmox refuses in a job that moves a
// container's volumes within its cluster. It moves no volume of a running
// container on its node, so a storage-mode job cannot run; a both-mode job's
// restart migration carries a volume only from local storage, to where its
// storage map sends that storage (bothModeStorage), between types that share a
// transfer format (ZFS only with ZFS), and only outside HA, whose migration
// takes no target storage. A volume left over would fail the job after the
// container has moved, and a copy Proxmox cannot make after it was shut down.
func checkContainerVolumes(ctx context.Context, client *proxmox.Client, node, targetNode string, vmid int, mode string, perDisk StorageMapping, targetStorage, diskFormat string) CheckResult {
	result := func(severity CheckSeverity, msg string) CheckResult {
		return CheckResult{Name: "container_volumes", Severity: severity, Message: msg}
	}
	state, err := client.GetGuestState(ctx, node, true, vmid)
	if err != nil {
		return result(SeverityWarn, fmt.Sprintf("Could not read the container's state: %v", err))
	}
	running := state.Status == "running"
	if !running && mode != ModeBoth {
		return result(SeverityPass, "The container is stopped, so its volumes can move.")
	}
	if mode == ModeStorage {
		return result(SeverityFail, "Proxmox moves no volume of a running container. Stop it first, or move it to another node with its disks.")
	}
	disks, err := discoverDisks(ctx, client, node, vmid, VMTypeLXC)
	if err != nil {
		return result(SeverityWarn, fmt.Sprintf("Could not read the container's volumes: %v", err))
	}
	moves := resolveDiskTargets(disks, perDisk, targetStorage)
	if running && len(moves) > 0 {
		if state.HAManaged {
			return result(SeverityFail, "HA manages the container, and its migration then takes no target storage. Stop it first.")
		}
		// The node lists every storage of the cluster, with its type and whether
		// it is shared.
		pools, err := client.GetStoragePools(ctx, node)
		if err != nil {
			return result(SeverityWarn, fmt.Sprintf("Could not read the cluster's storages: %v", err))
		}
		shared, zfs := map[string]bool{}, map[string]bool{}
		for _, p := range pools {
			shared[p.Storage], zfs[p.Storage] = p.Shared == 1, p.Type == "zfspool"
		}
		carried := carriedStorages(disks, diskTargets(disks, perDisk, targetStorage))
		var left []string
		for _, m := range moves {
			if shared[m.Source] || carried[m.Source] != m.Target || zfs[m.Source] != zfs[m.Target] {
				left = append(left, m.Disk)
			}
		}
		if len(left) > 0 {
			slices.Sort(left)
			return result(SeverityFail, fmt.Sprintf("The restart migration cannot take %s: it moves a running "+
				"container's volume only from local storage, each storage to one target, and a ZFS volume only "+
				"to ZFS. Stop it first.", strings.Join(left, ", ")))
		}
	}
	// Every volume goes by an offline copy, a running container's in its restart migration.
	cfg, err := client.GetCTConfig(ctx, node, vmid)
	if err != nil {
		return result(SeverityWarn, fmt.Sprintf("Could not read the container's volumes: %v", err))
	}
	pools, err := client.GetStoragePools(ctx, targetNode)
	if err != nil {
		return result(SeverityWarn, fmt.Sprintf("Could not read the target node's storages: %v", err))
	}
	mapped := bothModeMap(disks, perDisk, targetStorage, diskFormat, pools, running)
	unmapped, crossing, reasons := migrationGaps(pools, guestVolumes(disks, cfg, false), mapped, false, state.HAManaged)
	has := map[string]bool{}
	for _, p := range pools {
		has[p.Storage] = p.Active == 1
	}
	remedy := ""
	if running && !slices.ContainsFunc(crossing, func(v guestVolume) bool { return !has[v.Storage] }) {
		remedy = "stop"
	}
	if msg := gapMessage("container", unmapped, crossing, reasons, state.HAManaged, remedy); msg != "" {
		return result(SeverityFail, msg)
	}
	switch {
	case !running:
		return result(SeverityPass, "The container is stopped, so its volumes can move.")
	case len(moves) == 0:
		return result(SeverityPass, "No volume changes storage.")
	}
	return result(SeverityPass, "Its volumes move with its restart migration.")
}

// checkVMDisks refuses what a VM's guest-and-disks migration within its cluster
// cannot carry (migrationGaps). A running or paused VM migrates live.
func checkVMDisks(ctx context.Context, client *proxmox.Client, node, targetNode string, vmid int, perDisk StorageMapping, targetStorage, diskFormat string) CheckResult {
	result := func(severity CheckSeverity, msg string) CheckResult {
		return CheckResult{Name: "local_disks", Severity: severity, Message: msg}
	}
	state, err := client.GetGuestState(ctx, node, false, vmid)
	if err != nil {
		return result(SeverityWarn, fmt.Sprintf("Could not read the VM's state: %v", err))
	}
	disks, err := discoverDisks(ctx, client, node, vmid, VMTypeQEMU)
	if err != nil {
		return result(SeverityWarn, fmt.Sprintf("Could not read the VM's disks: %v", err))
	}
	cfg, err := client.GetVMConfig(ctx, node, vmid)
	if err != nil {
		return result(SeverityWarn, fmt.Sprintf("Could not read the VM's disks: %v", err))
	}
	pools, err := client.GetStoragePools(ctx, targetNode)
	if err != nil {
		return result(SeverityWarn, fmt.Sprintf("Could not read the target node's storages: %v", err))
	}
	live := state.Status != "stopped"
	mapped := bothModeMap(disks, perDisk, targetStorage, diskFormat, pools, false)
	unmapped, crossing, reasons := migrationGaps(pools, guestVolumes(disks, cfg, true), mapped, live, state.HAManaged)
	remedy := ""
	if !live && !slices.ContainsFunc(crossing, func(v guestVolume) bool { return !v.Mirrored }) {
		remedy = "start"
	}
	if msg := gapMessage("VM", unmapped, crossing, reasons, state.HAManaged, remedy); msg != "" {
		return result(SeverityFail, msg)
	}
	return result(SeverityPass, "Its disks move with the migration.")
}

// guestVolume is a volume a guest's migration takes, on its storage, in its
// format (volumeFormat). Mirrored is one a running VM's migration mirrors live,
// to any storage type.
type guestVolume struct {
	Key, Storage, Format string
	Mirrored             bool
}

// guestVolumes is a guest's disks (discoverDisks) and the volumes of its config
// they leave out: a VM's EFI disk, mirrored as its disks are, and its TPM state
// and cloud-init drive and any guest's unused disks, which a migration copies
// offline even while the VM runs (QemuMigrate's generated and unused volumes).
func guestVolumes(disks []movableDisk, cfg map[string]interface{}, vm bool) []guestVolume {
	volumes := make([]guestVolume, 0, len(disks))
	for _, d := range disks {
		s, _ := cfg[d.Key].(string)
		volumes = append(volumes, guestVolume{Key: d.Key, Storage: d.Storage, Format: volumeFormat(s, vm), Mirrored: vm})
	}
	for key, val := range cfg {
		s, ok := val.(string)
		if !ok || !strings.Contains(s, ":") {
			continue
		}
		if key == "efidisk0" || key == "tpmstate0" || strings.HasPrefix(key, "unused") ||
			(isQEMUDiskKey(key) && strings.Contains(s, "cloudinit")) {
			volumes = append(volumes, guestVolume{Key: key, Storage: proxmox.VolumeStorage(s), Format: volumeFormat(s, vm),
				Mirrored: key == "efidisk0"})
		}
	}
	return volumes
}

// volumeFormat is a volume's format as pve-storage names it: a VM's
// (driveFormat), or a container's, a directory (subvol) or a raw image.
func volumeFormat(volume string, vm bool) string {
	if vm {
		return driveFormat(volume)
	}
	name, _, _ := strings.Cut(volume, ",")
	name = name[strings.LastIndexAny(name, ":/")+1:]
	if strings.HasPrefix(name, "subvol-") || strings.HasPrefix(name, "basevol-") {
		return "subvol"
	}
	return "raw"
}

// fileStorageTypes keep a volume as a file in its own format (pve-storage's
// path-based plugins that hold qcow2 and vmdk).
var fileStorageTypes = map[string]bool{"dir": true, "nfs": true, "cifs": true, "glusterfs": true}

// importsNone are the storage types no offline copy can write to: iSCSI and
// NVMe-oF import nothing, and ZFS over iSCSI receives on the node, not where
// its pool lives.
var importsNone = map[string]bool{"iscsi": true, "iscsidirect": true, "nvmeof": true, "zfs": true}

// offlineCopyRefusal is why Proxmox refuses to copy a volume in format from a
// storage of type from to one of type to offline, "" when it takes it. In
// pve-storage's storage_migrate the target type must hold the format and the
// two must share a transfer format: ZFS sends and takes only zfs streams; a
// VM's qcow2 or vmdk volume goes with its snapshots (QemuMigrate), which only
// a file storage takes and LVM never sends; a container's directory volume goes
// as a tar stream, which only a Directory or BTRFS storage takes. A volume a
// snapshot holds is not told apart: BTRFS sends one only to BTRFS.
func offlineCopyRefusal(from, to, format string) string {
	zfs := func(t string) bool { return t == "zfspool" }
	whole := format == "qcow2" || format == "vmdk"
	switch {
	case importsNone[to]:
		return "writes no volume to an iSCSI, NVMe-oF or ZFS over iSCSI storage"
	case zfs(from) != zfs(to):
		return "takes no volume between ZFS and another storage type"
	case zfs(from):
		return ""
	case whole && from == "lvm":
		return "sends no qcow2 disk from an LVM storage"
	case whole && !fileStorageTypes[to]:
		return "takes a VM's qcow2 or vmdk disk only to a Directory, NFS, CIFS or GlusterFS storage"
	case format == "subvol" && to != "dir" && to != "btrfs":
		return "takes a container's directory volume only to a Directory or BTRFS storage"
	}
	return ""
}

// migrationGaps is what a guest-and-disks migration within a cluster cannot
// carry of volumes, given the storage map it sends (bothModeMap) and the target
// node's storages (pools). Unmapped: on a local storage the target node lacks
// that the map leaves out, or HA, which sends none, migrates the guest; or on a
// shared storage the target node may not use, whose name Proxmox keeps. Proxmox
// then finds the storage not available on the node. Crossing: a local volume
// copied offline, to its own storage on the target node or where the map sends
// it, that the copy refuses (offlineCopyRefusal), with the reasons. A live
// guest's mirrored volumes go to any storage.
func migrationGaps(pools []proxmox.StoragePool, volumes []guestVolume, mapped map[string]string, live, haManaged bool) (unmapped, crossing []guestVolume, reasons []string) {
	onTarget, enabled, shared, types := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]string{}
	for _, p := range pools {
		onTarget[p.Storage], enabled[p.Storage] = p.Active == 1, p.Enabled == 1
		shared[p.Storage], types[p.Storage] = p.Shared == 1, p.Type
	}
	for _, v := range volumes {
		target, inMap := mapped[v.Storage]
		switch {
		case shared[v.Storage]:
			if !enabled[v.Storage] {
				unmapped = append(unmapped, v)
			}
			continue
		case onTarget[v.Storage]:
			// Only a running container's map sends a storage the target node has.
			if !inMap {
				target = v.Storage
			}
		case !inMap || haManaged:
			unmapped = append(unmapped, v)
			continue
		}
		if why := offlineCopyRefusal(types[v.Storage], types[target], v.Format); why != "" && (!live || !v.Mirrored) {
			crossing = append(crossing, v)
			if !slices.Contains(reasons, why) {
				reasons = append(reasons, why)
			}
		}
	}
	slices.Sort(reasons)
	return unmapped, crossing, reasons
}

// gapMessage words migrationGaps' answer for a guest ("VM" or "container"), ""
// when it found nothing. remedy is what else lets the crossing volumes go:
// "start" a stopped VM, whose live migration mirrors them, or "stop" a running
// container, whose migration then leaves a volume on a storage the target node
// has; "" for neither.
func gapMessage(guest string, unmapped, crossing []guestVolume, reasons []string, haManaged bool, remedy string) string {
	keys := func(vs []guestVolume) string {
		names := make([]string, 0, len(vs))
		for _, v := range vs {
			names = append(names, v.Key)
		}
		slices.Sort(names)
		return strings.Join(names, ", ")
	}
	switch {
	case len(unmapped) > 0 && haManaged:
		return fmt.Sprintf("The migration cannot take %s: the target node lacks its storage, and HA, which manages the %s, "+
			"migrates it with no target storage. Move it to a storage the target node has first.", keys(unmapped), guest)
	case len(unmapped) > 0:
		return fmt.Sprintf("The migration cannot take %s: the target node lacks its storage, and a target storage is sent "+
			"only for a local storage whose disks all go to one other storage in their own format. Move it to a storage "+
			"the target node has first, or send its storage's disks to one target that way.", keys(unmapped))
	case len(crossing) > 0 && remedy == "start":
		return fmt.Sprintf("The offline migration cannot take %s: an offline copy %s, while a running VM's migration "+
			"mirrors its disks to any storage, unless a snapshot holds one. Start the VM to migrate it live, or move the "+
			"disk first.", keys(crossing), strings.Join(reasons, ", and "))
	case len(crossing) > 0 && remedy == "stop":
		return fmt.Sprintf("The restart migration cannot take %s: an offline copy %s. Stop the container first: a stopped "+
			"container's migration leaves a volume on its storage when the target node has it.", keys(crossing),
			strings.Join(reasons, ", and "))
	case len(crossing) > 0:
		return fmt.Sprintf("The migration cannot take %s: an offline copy %s. Move it first.", keys(crossing),
			strings.Join(reasons, ", and "))
	}
	return ""
}

// checkNotHAResource fails a guest its cluster has as an HA resource, in any
// state, ignored included: Proxmox refuses to migrate one to another cluster
// ("cannot remote-migrate VM that is configured for HA", qemu-server and
// pve-container remote_migrate_vm, service_is_configured).
func checkNotHAResource(ctx context.Context, client *proxmox.Client, vmid int, vmType string) CheckResult {
	sid := "vm:" + strconv.Itoa(vmid)
	if vmType == VMTypeLXC {
		sid = "ct:" + strconv.Itoa(vmid)
	}
	resources, err := client.GetHAResources(ctx)
	if err != nil {
		return CheckResult{Name: "ha_resource", Severity: SeverityWarn,
			Message: fmt.Sprintf("Could not read the source cluster's HA resources: %v", err)}
	}
	for _, r := range resources {
		if r.SID == sid {
			return CheckResult{Name: "ha_resource", Severity: SeverityFail,
				Message: "The guest is an HA resource, and Proxmox migrates none to another cluster. Remove it from HA first."}
		}
	}
	return CheckResult{Name: "ha_resource", Severity: SeverityPass, Message: "The guest is not an HA resource."}
}

func checkTargetVMIDAvailable(ctx context.Context, client *proxmox.Client, _ string, vmid int, _ string) CheckResult {
	if vmid <= 0 {
		return CheckResult{
			Name:     "target_vmid",
			Severity: SeverityPass,
			Message:  "No target VMID specified; Proxmox will auto-assign",
		}
	}

	// Check all resources in target cluster to see if the VMID is in use.
	resources, err := client.GetClusterResources(ctx, "")
	if err != nil {
		return CheckResult{
			Name:     "target_vmid",
			Severity: SeverityWarn,
			Message:  fmt.Sprintf("Could not check target VMID availability: %v", err),
		}
	}

	for _, r := range resources {
		if r.VMID == vmid && (r.Type == "qemu" || r.Type == "lxc") {
			return CheckResult{
				Name:     "target_vmid",
				Severity: SeverityFail,
				Message:  fmt.Sprintf("VMID %d already exists on target cluster (type: %s, node: %s)", vmid, r.Type, r.Node),
			}
		}
	}

	return CheckResult{
		Name:     "target_vmid",
		Severity: SeverityPass,
		Message:  fmt.Sprintf("VMID %d is available on target cluster", vmid),
	}
}

func checkStorageMappings(ctx context.Context, client *proxmox.Client, node string, storageMap StorageMapping) CheckResult {
	if len(storageMap) == 0 {
		return CheckResult{
			Name:     "storage_mappings",
			Severity: SeverityPass,
			Message:  "Storages left unmapped keep their names on the target cluster.",
		}
	}

	pools, err := client.GetStoragePools(ctx, node)
	if err != nil {
		return CheckResult{
			Name:     "storage_mappings",
			Severity: SeverityWarn,
			Message:  fmt.Sprintf("Could not verify target storage pools: %v", err),
		}
	}

	poolSet := make(map[string]bool)
	for _, p := range pools {
		if p.Active == 1 && p.Enabled == 1 {
			poolSet[p.Storage] = true
		}
	}

	var missing []string
	for _, target := range storageMap {
		if !poolSet[target] {
			missing = append(missing, target)
		}
	}

	if len(missing) > 0 {
		return CheckResult{
			Name:     "storage_mappings",
			Severity: SeverityFail,
			Message:  fmt.Sprintf("Target storage pools not found or inactive: %s", strings.Join(missing, ", ")),
		}
	}

	return CheckResult{
		Name:     "storage_mappings",
		Severity: SeverityPass,
		Message:  fmt.Sprintf("All %d storage mappings verified", len(storageMap)),
	}
}

func checkNetworkMappings(ctx context.Context, client *proxmox.Client, node string, networkMap NetworkMapping) CheckResult {
	if len(networkMap) == 0 {
		return CheckResult{
			Name:     "network_mappings",
			Severity: SeverityPass,
			Message:  "No network mappings (Proxmox will use default)",
		}
	}

	bridges, err := client.GetNetworkBridges(ctx, node)
	if err != nil {
		return CheckResult{
			Name:     "network_mappings",
			Severity: SeverityWarn,
			Message:  fmt.Sprintf("Could not verify target bridges: %v", err),
		}
	}

	bridgeSet := make(map[string]bool)
	for _, b := range bridges {
		bridgeSet[b.Iface] = true
	}

	var missing []string
	for _, target := range networkMap {
		if !bridgeSet[target] {
			missing = append(missing, target)
		}
	}

	if len(missing) > 0 {
		return CheckResult{
			Name:     "network_mappings",
			Severity: SeverityFail,
			Message:  fmt.Sprintf("Target bridges not found: %s", strings.Join(missing, ", ")),
		}
	}

	return CheckResult{
		Name:     "network_mappings",
		Severity: SeverityPass,
		Message:  fmt.Sprintf("All %d network mappings verified", len(networkMap)),
	}
}

func parseFlags(flagStr string) map[string]bool {
	flags := make(map[string]bool)
	for _, f := range strings.Fields(flagStr) {
		flags[f] = true
	}
	return flags
}
