package proxmox

import "strings"

// MaintenanceType is the type a maintenance-mode property string names: its
// type key, or the default key's bare segment. It splits at the commas outside
// quotes, as proxmox-schema's parser does, so a message holding ",type=…"
// names no type.
func MaintenanceType(mode string) string {
	var segment strings.Builder
	quoted, escaped := false, false
	for _, r := range mode + "," {
		switch {
		case escaped:
			escaped = false
		case quoted && r == '\\':
			escaped = true
		case r == '"':
			quoted = !quoted
		case r == ',' && !quoted:
			key, value, keyed := strings.Cut(segment.String(), "=")
			key = strings.TrimSpace(key)
			if !keyed && key != "" {
				return key
			}
			if keyed && key == "type" {
				return strings.TrimSpace(value)
			}
			segment.Reset()
			continue
		}
		segment.WriteRune(r)
	}
	return ""
}
