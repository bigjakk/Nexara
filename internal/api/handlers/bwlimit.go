package handlers

import (
	"fmt"
	"strconv"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/pvefield"
)

// requireBandwidthOverridePerm holds a bandwidth limit sent with a restore or a
// migration to Proxmox's own rule for a caller who may not change the limits
// configured on the datacenter and the storages (pve-storage's
// get_bandwidth_limit): it may only lower them. Nexara's token usually may, so
// Proxmox's rule never bites for a Nexara user. 0, which asks for no limit, or a
// value above the lowest limit configured for op therefore needs manage on
// resource (the operator's decision: storage for a restore, cluster for a
// migration). The lowest across the datacenter and every storage is never above
// the one Proxmox applies, which only the storages involved decide.
func requireBandwidthOverridePerm(c fiber.Ctx, client *proxmox.Client, clusterID uuid.UUID, op, resource string, bwlimit *int) error {
	if bwlimit == nil {
		return nil
	}
	if allowed, err := hasClusterPerm(c, "manage", resource, clusterID); err != nil || allowed {
		return err
	}
	options, err := client.GetClusterOptions(c.Context())
	if err != nil {
		return mapNamedOpError("read the bandwidth limits configured on the cluster", err)
	}
	storages, err := client.ListStorageConfigs(c.Context())
	if err != nil {
		return mapNamedOpError("read the bandwidth limits configured on the cluster", err)
	}
	limit := lowestBandwidthLimit(options, storages, op)
	if limit == 0 || (*bwlimit != 0 && float64(*bwlimit) <= limit) {
		return nil
	}
	return fiber.NewError(fiber.StatusForbidden, fmt.Sprintf(
		"A bandwidth limit of %d KiB/s lifts the %s limit of %s KiB/s configured on this cluster, which requires "+
			"manage:%s on this cluster. Send one at or below it, or none.", *bwlimit, op,
		strconv.FormatFloat(limit, 'f', -1, 64), resource))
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
