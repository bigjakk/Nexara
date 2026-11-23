package proxmox

import (
	"sort"
	"strconv"
	"strings"
)

// CRSSettings holds the parsed Proxmox Cluster Resource Scheduler config from
// the datacenter.cfg `crs` property-string, e.g.:
//
//	ha=dynamic,ha-auto-rebalance=1,ha-auto-rebalance-threshold=30
//
// The dynamic scheduler and the ha-auto-rebalance* keys are Proxmox VE 9.2
// additions — the native "Dynamic Load Balancer."
type CRSSettings struct {
	HA               string // basic | static | dynamic
	AutoRebalance    bool   // ha-auto-rebalance
	Threshold        int    // ha-auto-rebalance-threshold (0-100, default 30)
	HoldDuration     int    // ha-auto-rebalance-hold-duration (HA rounds, default 3)
	Margin           int    // ha-auto-rebalance-margin (0-100, default 10)
	Method           string // ha-auto-rebalance-method: bruteforce | topsis
	RebalanceOnStart bool   // ha-rebalance-on-start
	Raw              string // property-string to replay verbatim; for an object, its keys re-printed sorted with each value as its own text
}

// AutoRebalanceActive reports whether Proxmox's native CRS dynamic load balancer
// will actively migrate guests — the condition that conflicts with Nexara DRS
// automatic mode.
func (s CRSSettings) AutoRebalanceActive() bool {
	return s.AutoRebalance
}

// ParseCRSSettings parses the `crs` value from GET /cluster/options. Proxmox
// returns it as an object (DataCenterConfig.pm decodes the property-string);
// a property-string is accepted too (mirrors the frontend's tolerant handling
// of the migration/ha options).
func ParseCRSSettings(v interface{}) CRSSettings {
	var s CRSSettings
	switch val := v.(type) {
	case string:
		s.Raw = val
		assignCRS(splitCRSPropString(val), &s)
	case map[string]interface{}:
		m := make(map[string]string, len(val))
		keys := make([]string, 0, len(val))
		for k, vv := range val {
			m[k] = crsValueToString(vv)
			keys = append(keys, k)
		}
		assignCRS(m, &s)
		// Re-print the object verbatim (sorted keys, values as their own text,
		// unknown keys kept) so a restore loses no zero, decimal or unmodelled key.
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, k+"="+m[k])
		}
		s.Raw = strings.Join(parts, ",")
	}
	return s
}

// splitCRSPropString turns "k1=v1,k2=v2" into a map. Bare tokens (no "=") are
// ignored.
func splitCRSPropString(raw string) map[string]string {
	m := make(map[string]string)
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, val, found := strings.Cut(part, "=")
		if !found {
			continue
		}
		m[strings.TrimSpace(k)] = strings.TrimSpace(val)
	}
	return m
}

func assignCRS(m map[string]string, s *CRSSettings) {
	s.HA = m["ha"]
	s.Method = m["ha-auto-rebalance-method"]
	s.AutoRebalance = crsBool(m["ha-auto-rebalance"])
	s.RebalanceOnStart = crsBool(m["ha-rebalance-on-start"])
	s.Threshold = crsInt(m["ha-auto-rebalance-threshold"])
	s.HoldDuration = crsInt(m["ha-auto-rebalance-hold-duration"])
	s.Margin = crsInt(m["ha-auto-rebalance-margin"])
}

func crsBool(s string) bool {
	return s == "1" || strings.EqualFold(s, "true")
}

func crsInt(s string) int {
	if s == "" {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

// crsValueToString normalizes a JSON-decoded value (string/number/bool) to the
// string form used in the property-string.
func crsValueToString(v interface{}) string {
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
		return ""
	}
}

// Restorable returns a property-string that, when written back to
// /cluster/options, restores these settings exactly: the verbatim original
// string, or for the object shape the object re-printed with every key kept.
func (s CRSSettings) Restorable() string {
	return s.Raw
}

// PausedAutoRebalance returns a property-string identical to the original but
// with ha-auto-rebalance turned off, preserving every other key. Used to pause
// Proxmox's native dynamic load balancer for the duration of a rolling update.
func (s CRSSettings) PausedAutoRebalance() string {
	return setCRSKey(s.Raw, "ha-auto-rebalance", "0")
}

// setCRSKey returns the property-string raw with key set to val, replacing it
// in place if present (order preserved) or appending it otherwise. Bare tokens
// and surrounding whitespace are normalized away.
func setCRSKey(raw, key, val string) string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts)+1)
	replaced := false
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, _, found := strings.Cut(part, "=")
		if found && strings.TrimSpace(k) == key {
			out = append(out, key+"="+val)
			replaced = true
			continue
		}
		out = append(out, part)
	}
	if !replaced {
		out = append(out, key+"="+val)
	}
	return strings.Join(out, ",")
}
