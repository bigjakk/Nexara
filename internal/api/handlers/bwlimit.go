package handlers

import (
	"fmt"
	"strconv"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/pvefield"
)

// requireBandwidthOverridePerm holds a bandwidth limit sent with a restore, a
// migration, a clone, a disk or volume move or a container's create (whose
// template is extracted under the restore limit) to Proxmox's own rule for a
// caller who may not change the limits configured on the datacenter and the
// storages (pve-storage's get_bandwidth_limit, the same for every op): it may only
// lower them. Nexara's token usually may, so Proxmox's rule never bites for a
// Nexara user. 0, which asks for no limit, or a value above the lowest limit
// configured for op therefore needs manage on resource (the operator's decision:
// cluster for a migration, storage for the rest, which write onto a storage). The
// lowest across the datacenter and every storage is never above the one Proxmox
// applies, which only the storages involved decide.
func requireBandwidthOverridePerm(c fiber.Ctx, client *proxmox.Client, clusterID uuid.UUID, op, resource string, bwlimit *int) error {
	if bwlimit == nil {
		return nil
	}
	return requireBandwidthOverride(c, client, clusterID, op, resource, float64(*bwlimit))
}

// requireTargetBandwidthOverridePerm is requireBandwidthOverridePerm on a
// cross-cluster move's target, whose refusal names it.
func requireTargetBandwidthOverridePerm(c fiber.Ctx, client *proxmox.Client, clusterID uuid.UUID, bwlimit int) error {
	return requireBandwidthOverrideAt(c, client, clusterID, "migration", "cluster", float64(bwlimit), "the target cluster")
}

// requireBandwidthOverride is requireBandwidthOverridePerm for a limit given as any
// number, as a create's extra passes it on (Proxmox's bwlimit is a number).
func requireBandwidthOverride(c fiber.Ctx, client *proxmox.Client, clusterID uuid.UUID, op, resource string, bwlimit float64) error {
	return requireBandwidthOverrideAt(c, client, clusterID, op, resource, bwlimit, "this cluster")
}

// requireBandwidthOverrideAt is requireBandwidthOverride, its answers naming where
// the cluster is ("this cluster", "the target cluster").
func requireBandwidthOverrideAt(c fiber.Ctx, client *proxmox.Client, clusterID uuid.UUID, op, resource string, bwlimit float64, where string) error {
	if allowed, err := hasClusterPerm(c, "manage", resource, clusterID); err != nil || allowed {
		return err
	}
	options, err := client.GetClusterOptions(c.Context())
	if err != nil {
		return mapNamedOpError("read the bandwidth limits configured on "+where, err)
	}
	storages, err := client.ListStorageConfigs(c.Context())
	if err != nil {
		return mapNamedOpError("read the bandwidth limits configured on "+where, err)
	}
	limit := lowestBandwidthLimit(options, storages, op)
	if limit == 0 || (bwlimit != 0 && bwlimit <= limit) {
		return nil
	}
	return fiber.NewError(fiber.StatusForbidden, fmt.Sprintf(
		"A bandwidth limit of %s KiB/s lifts the %s limit of %s KiB/s configured on %s, which requires "+
			"manage:%s on %s. Send one at or below it, or none.", strconv.FormatFloat(bwlimit, 'f', -1, 64), op,
		strconv.FormatFloat(limit, 'f', -1, 64), where, resource, where))
}

// lowestBandwidthLimit is the lowest limit for op, in KiB/s, that the datacenter
// or any storage of the cluster configures (its op key, else its default key);
// 0 when none does. A configured 0 is no limit, as in Proxmox.
func lowestBandwidthLimit(options *proxmox.ClusterOptions, storages []proxmox.StorageConfig, op string) float64 {
	lowest := 0.0
	consider := func(limits map[string]string) {
		value, ok := limits[op]
		if !ok {
			value = limits["default"]
		}
		if n, err := strconv.ParseFloat(value, 64); err == nil && n > 0 && (lowest == 0 || n < lowest) {
			lowest = n
		}
	}
	consider(bandwidthLimitKeys(options.BWLimit))
	for _, storage := range storages {
		consider(bandwidthLimitKeys(storage.Other["bwlimit"]))
	}
	return lowest
}

// bandwidthLimitKeys reads a bwlimit value as Proxmox answers it: a property
// string (storage.cfg's, and datacenter.cfg's as pve-cluster leaves it), or an
// object of its keys.
func bandwidthLimitKeys(v any) map[string]string {
	switch limits := v.(type) {
	case string:
		keys, _ := pvefield.ParsePropertyString(limits, "")
		return keys
	case map[string]any:
		keys := map[string]string{}
		for key, value := range limits {
			if n, isNumber := value.(float64); isNumber {
				keys[key] = strconv.FormatFloat(n, 'f', -1, 64)
			} else {
				keys[key] = fmt.Sprint(value)
			}
		}
		return keys
	}
	return nil
}

// requireMoveBandwidthPerm is the disk and volume moves' check: a move sends its
// limit only when it is above 0, so 0 leaves the cluster's limit in place.
func requireMoveBandwidthPerm(c fiber.Ctx, client *proxmox.Client, clusterID uuid.UUID, kib int) error {
	if kib <= 0 {
		return nil
	}
	return requireBandwidthOverridePerm(c, client, clusterID, "move", "storage", &kib)
}
