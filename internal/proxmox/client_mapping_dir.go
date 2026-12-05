package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"unicode"
)

// Directory mappings, /cluster/mapping/dir: a host directory a VM's virtiofs
// device can share as dirid=<id>. Each entry is node=<n>,path=<abs>, the
// $map_fmt of pve-guest-common src/PVE/Mapping/Dir.pm.

// dirMapPathMax bounds a path. The bound is Nexara's (Proxmox states none) and
// is PATH_MAX; it keeps a value that no filesystem can hold out of
// directory.cfg and out of the audit row.
const dirMapPathMax = 4096

// dirMapEntryKeys are the keys $map_fmt declares: node and path, no default
// key and no alias.
var dirMapEntryKeys = map[string]bool{"node": true, "path": true}

// DirMapEntry is one node entry of a directory mapping.
type DirMapEntry struct {
	Node string
	Path string
}

// String writes the entry as a property string, node first. The path comes
// last and so ends the line of directory.cfg; validateDirMapPath refuses white
// space at its end, which SectionConfig's parse would drop.
func (e DirMapEntry) String() string {
	return "node=" + e.Node + ",path=" + e.Path
}

// validateDirMapPath is what the property string needs of a path, which is the
// choke point for property-string injection: the entry is joined from a node
// and a path, so a "," or "=" in either would add a key of the caller's
// choosing. Proxmox's pve_verify_path refuses ";,=()" but with an unanchored
// pattern (m|^/[^;,=\(\)]+|), so "/a,b" passes it as "/a"; this check is
// anchored. A control character would end the line of directory.cfg. Where the
// path may point is the handler's rule (validateHostPath), not this one's.
func validateDirMapPath(path string) error {
	switch {
	case !strings.HasPrefix(path, "/") || path == "/":
		return fmt.Errorf("%w: directory path %q must be an absolute path below /", ErrInvalidInput, path)
	case strings.ContainsAny(path, ";,=()"):
		return fmt.Errorf("%w: directory path %q must not contain any of ; , = ( )", ErrInvalidInput, path)
	case strings.ContainsFunc(path, unicode.IsControl):
		return fmt.Errorf("%w: directory path must not contain control characters", ErrInvalidInput)
	case strings.TrimRightFunc(path, unicode.IsSpace) != path:
		return fmt.Errorf("%w: directory path %q must not end in white space", ErrInvalidInput, path)
	case len(path) > dirMapPathMax:
		return fmt.Errorf("%w: directory path is longer than %d characters", ErrInvalidInput, dirMapPathMax)
	}
	return nil
}

// ParseDirMapEntry reads one node entry the way Proxmox's
// parse_property_string does for $map_fmt (see ParseUSBMapEntry for the
// transcription): parts split at ",", a part at its first "=", blank parts
// skipped, unknown and duplicate keys refused, then node in the pve-node
// format and path under validateDirMapPath. A line break anywhere is refused.
func ParseDirMapEntry(raw string) (DirMapEntry, error) {
	if strings.ContainsAny(raw, "\r\n") {
		return DirMapEntry{}, fmt.Errorf("%w: directory mapping entry %q must be a single line", ErrInvalidInput, raw)
	}
	values := make(map[string]string, len(dirMapEntryKeys))
	for _, part := range strings.Split(raw, ",") {
		if strings.TrimFunc(part, unicode.IsSpace) == "" {
			continue
		}
		key, value, hasEq := strings.Cut(part, "=")
		switch {
		case !hasEq:
			return DirMapEntry{}, fmt.Errorf("%w: directory mapping entry %q has a value without a key (%q)", ErrInvalidInput, raw, part)
		case key == "" || value == "":
			return DirMapEntry{}, fmt.Errorf("%w: directory mapping entry %q has a key or a value missing (%q)", ErrInvalidInput, raw, part)
		case !dirMapEntryKeys[key]:
			return DirMapEntry{}, fmt.Errorf("%w: directory mapping entry %q has an unknown key %q; the keys are node and path", ErrInvalidInput, raw, key)
		}
		if _, dup := values[key]; dup {
			return DirMapEntry{}, fmt.Errorf("%w: directory mapping entry %q names %q twice", ErrInvalidInput, raw, key)
		}
		values[key] = value
	}
	e := DirMapEntry{Node: values["node"], Path: values["path"]}
	if !mappingNodeRe.MatchString(e.Node) {
		return DirMapEntry{}, fmt.Errorf("%w: directory mapping entry %q needs node=<a Proxmox node name>", ErrInvalidInput, raw)
	}
	if err := validateDirMapPath(e.Path); err != nil {
		return DirMapEntry{}, err
	}
	return e, nil
}

// CanonicalDirMap validates a mapping's whole list of node entries and returns
// them as they will be written, each re-serialised by DirMapEntry.String.
// Refused on top of each entry's checks: an empty list (delete the mapping
// instead, as USB's) and two entries for one node (Proxmox's own
// assert_valid_map_list: "Node '<n>' is specified <k> times").
func CanonicalDirMap(entries []string) ([]string, error) {
	if len(entries) == 0 {
		return nil, fmt.Errorf("%w: a directory mapping needs at least one node entry; delete the mapping instead", ErrInvalidInput)
	}
	out := make([]string, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	for _, raw := range entries {
		e, err := ParseDirMapEntry(raw)
		if err != nil {
			return nil, err
		}
		if seen[e.Node] {
			return nil, fmt.Errorf("%w: the mapping has two entries for node %s", ErrInvalidInput, e.Node)
		}
		seen[e.Node] = true
		out = append(out, e.String())
	}
	return out, nil
}

// ListDirMappings lists the cluster's directory mappings, each checked against
// checkNode when it is set (listMappings); the checks are in Checks.
func (c *Client) ListDirMappings(ctx context.Context, checkNode string) ([]DirMapping, error) {
	var mappings []DirMapping
	if err := c.listMappings(ctx, "dir", "directory", checkNode, &mappings); err != nil {
		return nil, err
	}
	for i := range mappings {
		if mappings[i].Map == nil {
			mappings[i].Map = []string{}
		}
		if mappings[i].Checks == nil {
			mappings[i].Checks = []MappingCheck{}
		}
	}
	return mappings, nil
}

// CreateDirMappingParams is a new directory mapping with one node entry.
type CreateDirMappingParams struct {
	ID          string
	Description string
	Node        string
	Path        string
}

// CreateDirMapping creates a directory mapping with a single node entry. Every
// value is checked here because node and path are joined into one property
// string (validateDirMapPath).
func (c *Client) CreateDirMapping(ctx context.Context, params CreateDirMappingParams) error {
	if err := validateMappingID(params.ID); err != nil {
		return err
	}
	if err := validateMappingDescription(params.Description); err != nil {
		return err
	}
	// The raw values are checked before they are joined: re-parsing the
	// joined string skips blank parts, so "/etc," would be stored as "/etc"
	// after a caller's check of the raw path had passed it as another one.
	if !mappingNodeRe.MatchString(params.Node) {
		return fmt.Errorf("%w: node name %q is not a Proxmox node name", ErrInvalidInput, params.Node)
	}
	if err := validateDirMapPath(params.Path); err != nil {
		return err
	}
	entry := DirMapEntry{Node: params.Node, Path: params.Path}
	form := url.Values{}
	form.Set("id", params.ID)
	form.Set("map", entry.String())
	if params.Description != "" {
		form.Set("description", params.Description)
	}
	if err := c.doPost(ctx, "/cluster/mapping/dir", form, nil); err != nil {
		return fmt.Errorf("create directory mapping %s: %w", params.ID, err)
	}
	return nil
}

// UpdateDirMappingParams replaces a directory mapping's node entries.
type UpdateDirMappingParams struct {
	// Map is the mapping's WHOLE list of node entries (CanonicalDirMap).
	Map []string
	// Description, when non-nil, replaces the description; an empty one
	// removes it (delete=description). Nil leaves it.
	Description *string
	// Digest is the listing's, required as on USB: Nexara never sends an
	// update that skips the compare-and-swap.
	Digest string
}

// UpdateDirMapping replaces a directory mapping's node entries and optionally
// its description: PUT /cluster/mapping/dir/{id}. description and delete are
// never both sent: an empty description is the delete, a non-empty one the
// value.
func (c *Client) UpdateDirMapping(ctx context.Context, id string, params UpdateDirMappingParams) error {
	if err := validateMappingID(id); err != nil {
		return err
	}
	entries, err := CanonicalDirMap(params.Map)
	if err != nil {
		return err
	}
	if params.Digest == "" || params.Digest == "0" {
		return fmt.Errorf("%w: a directory mapping update needs the digest of the listing it is based on", ErrInvalidInput)
	}
	if len(params.Digest) > mappingDigestMax {
		return fmt.Errorf("%w: digest is longer than %d characters", ErrInvalidInput, mappingDigestMax)
	}
	form := url.Values{}
	for _, e := range entries {
		form.Add("map", e)
	}
	if params.Description != nil {
		if *params.Description == "" {
			form.Set("delete", "description")
		} else {
			if err := validateMappingDescription(*params.Description); err != nil {
				return err
			}
			form.Set("description", *params.Description)
		}
	}
	form.Set("digest", params.Digest)
	if err := c.doPut(ctx, "/cluster/mapping/dir/"+url.PathEscape(id), form, nil); err != nil {
		return fmt.Errorf("update directory mapping %s: %w", id, err)
	}
	return nil
}

// DeleteDirMapping removes a directory mapping: DELETE /cluster/mapping/dir/{id}.
// Like USB's it takes no digest, checks no guest using it, and succeeds when
// the id does not exist.
func (c *Client) DeleteDirMapping(ctx context.Context, id string) error {
	if err := validateMappingID(id); err != nil {
		return err
	}
	if err := c.doDelete(ctx, "/cluster/mapping/dir/"+url.PathEscape(id), nil); err != nil {
		return fmt.Errorf("delete directory mapping %s: %w", id, err)
	}
	return nil
}
