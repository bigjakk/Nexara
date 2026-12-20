package pvefield

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Kind is one kind of object's fields, as the observer compares them and as an
// update handler predicts them. Ignore are dropped from every reading — run
// state and derived values, beside the file's digest, which is always dropped
// (internal/collector's fieldSpec). Sets hold a list whose order means nothing
// (Set); Members list other objects' ids, kept as the ids (MemberIDs). Stored
// is, for a field an update sends, how Proxmox stores the value sent, as its
// reading then gives it; one it does not name is stored as sent, as text.
// ReadIn names a field the reading never shows on its own, by the one it is
// read back folded into: what it is stored as is compared there.
type Kind struct {
	Ignore, Sets, Members []string
	Stored                map[string]Store
	ReadIn                map[string]string
}

// Store is how Proxmox stores sent, one field's value as an update's form
// sends it beside the update's other fields (update, by name): the JSON its
// reading then gives, or false when the reading leaves the field out.
type Store func(sent string, update map[string]string) (json.RawMessage, bool)

// Changed reports whether an update sending update (each field's value by its
// name, as the client writes it in its form) changes field name of the object
// read just before as before: whether the observer will find it moved, the
// value Proxmox stores compared with the one it read in their canonical form.
func (k Kind) Changed(name string, before map[string]json.RawMessage, update map[string]string) bool {
	if name == "digest" || slices.Contains(k.Ignore, name) {
		return false // never compared
	}
	store := k.Stored[name]
	if store == nil {
		store = Text
	}
	after, listed := store(update[name], update)
	read := name
	if in := k.ReadIn[name]; in != "" {
		read = in
	}
	was, had := k.canonical(read, before[read])
	if !listed || !had {
		return listed != had
	}
	now, ok := k.canonical(read, after)
	return !ok || now != was
}

// Moved is the names of the fields whose canonical form differs between before
// and after, two readings of one object, each field read as Changed reads it:
// a synchronous update's write, read just before and just after it, moves
// exactly what the observer will then find moved. A field in one reading alone
// moved; the digest and Ignore never do. Never nil.
func (k Kind) Moved(before, after map[string]json.RawMessage) []string {
	names := map[string]bool{}
	for _, reading := range []map[string]json.RawMessage{before, after} {
		for name := range reading {
			if name != "digest" && !slices.Contains(k.Ignore, name) {
				names[name] = true
			}
		}
	}
	moved := []string{}
	for name := range names {
		was, had := k.canonical(name, before[name])
		now, has := k.canonical(name, after[name])
		if had != has || was != now {
			moved = append(moved, name)
		}
	}
	slices.Sort(moved)
	return moved
}

// canonical is a field's value as the observer compares it: a member list's
// ids, a set, or a value (internal/collector's fieldSpec.split).
func (k Kind) canonical(name string, raw json.RawMessage) (string, bool) {
	if raw == nil {
		return "", false
	}
	if slices.Contains(k.Members, name) {
		if ids, ok := MemberIDs(raw); ok {
			b, _ := json.Marshal(ids)
			return "members " + string(b), true
		}
	}
	if slices.Contains(k.Sets, name) {
		return Set(raw)
	}
	return Value(raw)
}

func text(s string) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}

// Text is a value stored as sent.
func Text(sent string, _ map[string]string) (json.RawMessage, bool) { return text(sent), true }

// Number is a SectionConfig integer or boolean: check_value numifies it
// ($value + 0, pve-common SectionConfig.pm), and its parser again on every
// read, so "08" is stored and read back as 8. JSONSchema takes an integer as
// [+-]?\d+ and a boolean as 1 or 0 alone (is_integer, check_type); anything
// else Proxmox refuses, and is compared as sent.
func Number(sent string, _ map[string]string) (json.RawMessage, bool) {
	if n, err := strconv.ParseInt(sent, 10, 64); err == nil {
		return json.RawMessage(strconv.FormatInt(n, 10)), true
	}
	return text(sent), true
}

// zoneNodes is a zone's nodes or exitnodes: decode_value keeps each name
// split_list gives once and encode_value joins them with commas, in no order
// (pve-network Zones/Plugin.pm); none is written as no line at all
// (SectionConfig.pm format_config_line).
func zoneNodes(sent string, _ map[string]string) (json.RawMessage, bool) {
	nodes := SplitList(sent)
	if len(nodes) == 0 {
		return nil, false
	}
	return text(strings.Join(nodes, ",")), true
}

// dhcpRanges is a subnet's dhcp-range, an array of property strings its
// reading gives back parsed (pve-network API2 Subnets.pm, Subnets.pm
// get_dhcp_ranges: parse_property_string, which takes each "<key>=<value>"
// as it is). A form sends one key per range and the audit joins them with
// commas, so a key that comes round again starts the next range.
func dhcpRanges(sent string, _ map[string]string) (json.RawMessage, bool) {
	var ranges []map[string]string
	r := map[string]string{}
	for _, part := range strings.Split(sent, ",") {
		if strings.TrimSpace(part) == "" {
			continue
		}
		key, value, ok := strings.Cut(part, "=")
		if !ok {
			return text(sent), true
		}
		if _, again := r[key]; again {
			ranges = append(ranges, r)
			r = map[string]string{}
		}
		r[key] = value
	}
	b, _ := json.Marshal(append(ranges, r))
	return b, true
}

// netPorts is a bridge's bridge_ports or a bond's slaves: written with each
// run of commas, semicolons and white space as one space, and read back split
// on white space, each once, sorted, without the placeholder none (pve-common
// Network/Interfaces.pm __interface_to_string, __read_etc_network_interfaces).
func netPorts(sent string, _ map[string]string) (json.RawMessage, bool) {
	seen := map[string]bool{}
	for _, p := range strings.FieldsFunc(sent, func(r rune) bool { return r == ',' || r == ';' || isPerlSpace(r) }) {
		if p != "none" {
			seen[p] = true
		}
	}
	return text(strings.Join(slices.Sorted(maps.Keys(seen)), " ")), true
}

// vzdumpProperty is a backup job's property string, fleecing or performance, as
// its reading gives it back: pve-guest-common VZDump/JobBase.pm decode_value
// parses each of PROPERTY_STRINGS (VZDump/Common.pm) on every read, and
// parse_property_string reads a boolean key's on/yes/true and off/no/false as 1
// and 0. defaultKey is the format's default_key and booleans its boolean keys.
// A string parse_property_string refuses is compared as sent: Proxmox refuses
// the write.
func vzdumpProperty(defaultKey string, booleans ...string) Store {
	return func(sent string, _ map[string]string) (json.RawMessage, bool) {
		obj, ok := propertyObject(sent, defaultKey, booleans)
		if !ok {
			return text(sent), true
		}
		b, _ := json.Marshal(obj)
		return b, true
	}
}

// pruneBackups is a backup job's prune-backups, read back as vzdumpProperty
// reads one and then as the format's verifier returns it (pve-storage
// Storage/Plugin.pm validate_prune_backups, which parse_property_string
// applies): keep-all is dropped, and a string whose keep-* counts are all 0,
// or that has none, reads back as keep-all=1.
func pruneBackups(sent string, _ map[string]string) (json.RawMessage, bool) {
	obj, ok := propertyObject(sent, "", []string{"keep-all"})
	if !ok {
		return text(sent), true
	}
	delete(obj, "keep-all")
	kept := false
	for _, v := range obj {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			kept = true
		}
	}
	if !kept {
		obj = map[string]string{"keep-all": "1"}
	}
	b, _ := json.Marshal(obj)
	return b, true
}

// excludePaths is a backup job's exclude-path: sent as the key repeated, which
// an update's form joins with commas, and stored as an array in the order sent,
// a line each (pve-common SectionConfig.pm format_config_line), which its
// reading gives back. A path holding a comma reads as two here.
func excludePaths(sent string, _ map[string]string) (json.RawMessage, bool) {
	paths := []string{}
	for _, p := range strings.Split(sent, ",") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		return nil, false
	}
	b, _ := json.Marshal(paths)
	return b, true
}

// propertyObject is sent parsed as parse_property_string parses it, with each
// of booleans read as parse_boolean reads it.
func propertyObject(sent, defaultKey string, booleans []string) (map[string]string, bool) {
	obj, ok := ParsePropertyString(sent, defaultKey)
	if !ok {
		return nil, false
	}
	for _, key := range booleans {
		if b, isBool := perlBoolean(obj[key]); isBool {
			obj[key] = b
		}
	}
	return obj, true
}

// perlBoolean is pve-common's parse_boolean (JSONSchema.pm): 1, on, yes and true
// are 1, and 0, off, no and false are 0, in any case; anything else is none.
func perlBoolean(s string) (string, bool) {
	switch strings.ToLower(s) {
	case "1", "on", "yes", "true":
		return "1", true
	case "0", "off", "no", "false":
		return "0", true
	}
	return "", false
}

// netSTP is a bridge's bridge_stp, read back as on for on or yes in any case,
// and off for anything else.
func netSTP(sent string, _ map[string]string) (json.RawMessage, bool) {
	if s := strings.ToLower(strings.TrimFunc(sent, isPerlSpace)); s == "on" || s == "yes" {
		return text("on"), true
	}
	return text("off"), true
}

// netVLANAware is a bridge's bridge_vlan_aware: written as yes whenever it is
// set, whatever its value, and read back as 1.
func netVLANAware(string, map[string]string) (json.RawMessage, bool) {
	return json.RawMessage("1"), true
}

// netAutostart is an interface's autostart: an auto line, read back as 1, and
// for 0 none, which the reading leaves out. An OVS port, internal port or bond
// is started by its bridge, whatever was sent, and the ifupdown2 writer —
// Proxmox VE's own since 7 — gives it an auto line beside the bridge's, read
// back as 1 (pve-common Network/Interfaces.pm __interface_to_string); the
// legacy ifupdown writer's allow-<bridge> line reads back as none.
func netAutostart(sent string, update map[string]string) (json.RawMessage, bool) {
	switch update["type"] {
	case "OVSPort", "OVSIntPort", "OVSBond":
		return json.RawMessage("1"), true
	}
	if sent == "" || sent == "0" {
		return nil, false
	}
	return json.RawMessage("1"), true
}

// netComments is an interface's comments: written a line at a time as
// "#<line>" and read back each line without its trailing white space and with
// a newline. comments6, written in the inet6 stanza, is read back folded into
// comments, so the two sent are read back as one: comments6 is compared there
// (Network's ReadIn), as what the two make.
func netComments(sent string, update map[string]string) (json.RawMessage, bool) {
	read := commentLines(sent) + commentLines(update["comments6"])
	if read == "" {
		return nil, false
	}
	return text(read), true
}

func netComments6(_ string, update map[string]string) (json.RawMessage, bool) {
	return netComments(update["comments"], update)
}

func commentLines(s string) string {
	lines := strings.Split(s, "\n")
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1] // Perl's split drops the empty fields at the end
	}
	var b strings.Builder
	for _, line := range lines {
		b.WriteString(strings.TrimRightFunc(line, isPerlSpace))
		b.WriteString("\n")
	}
	return b.String()
}

// ipv4MaskBits is JSONSchema.pm's $ipv4_mask_hash: the netmasks Proxmox takes.
var ipv4MaskBits = func() map[string]int {
	out := map[string]int{}
	for bits := 0; bits <= 32; bits++ {
		mask := uint32(0)
		if bits > 0 {
			mask = ^uint32(0) << (32 - bits)
		}
		out[strconv.Itoa(int(mask>>24))+"."+strconv.Itoa(int(mask>>16&0xff))+"."+
			strconv.Itoa(int(mask>>8&0xff))+"."+strconv.Itoa(int(mask&0xff))] = bits
	}
	return out
}()

// netNetmask is an IPv4 netmask: written into the address as its prefix
// length — as sent when it is digits, by get_netmask_bits when it is dotted,
// where 0.0.0.0's 0 writes none — and read back as that length.
func netNetmask(sent string, _ map[string]string) (json.RawMessage, bool) {
	if bits, ok := ipv4MaskBits[sent]; ok {
		if bits == 0 {
			return nil, false
		}
		return text(strconv.Itoa(bits)), true
	}
	return text(sent), true
}

// numbers stores fields as Number. Proxmox's SDN, backup jobs, metric servers
// and ACME plugins are SectionConfig files: each field is stored as sent but
// for the integers and booleans, which are numified. Their schemas are
// pve-network's plugins (VnetPlugin, SubnetPlugin, Zones/*, Controllers/*,
// Ipams/*, Dns/*), pve-guest-common VZDump/Common.pm and pve-manager
// API2/Backup.pm, pve-manager Status/{Plugin,InfluxDB,Graphite,OpenTelemetry}.pm,
// and proxmox-acme ACME/{Challenge,DNSChallenge}.pm. A MAC (an EVPN zone's mac)
// is checked, not folded (pve_verify_mac_addr), so its case is kept, and
// compared.
func numbers(fields ...string) map[string]Store {
	out := make(map[string]Store, len(fields))
	for _, f := range fields {
		out[f] = Number
	}
	return out
}

// with is stores with field stored by store.
func with(stores map[string]Store, field string, store Store) map[string]Store {
	stores[field] = store
	return stores
}

var sdnIgnore = []string{"pending", "state"}

// The kinds an update handler diffs, and the observer reads alike.
var (
	// pve-manager API2/Backup.pm index: next-run is computed from now on every
	// read. vmid and exclude are comma lists of guests, kept as members: a
	// guest destroyed with purge leaves them (VZDump::Plugin
	// remove_vmid_from_backup_jobs), and only that guest's destroy explains it.
	// create_job writes enabled always, so a job lists it: there is no default
	// to read it as. fleecing, performance and prune-backups are sent as
	// property strings and read back parsed (vzdumpProperty, pruneBackups), and
	// exclude-path as the key repeated, read back as an array (excludePaths).
	Backup = Kind{Ignore: []string{"next-run"}, Members: []string{"vmid", "exclude"},
		Stored: with(with(with(with(numbers("enabled", "all", "bwlimit", "zstd", "repeat-missed",
			"ionice", "lockwait", "stopwait", "pigz", "stdexcludes", "protected", "remove", "stop"),
			"fleecing", vzdumpProperty("enabled", "enabled")),
			"performance", vzdumpProperty("")),
			"prune-backups", pruneBackups),
			"exclude-path", excludePaths)}
	// pve-manager API2/Network.pm index (read_file('interfaces', 1), so the
	// pending interfaces.new): active and exists are the interface's run state,
	// altnames come from `ip link`, priority is the stanza's place in the file
	// and families is derived from method/method6. Not SectionConfig: each
	// field is read back as pve-common Network/Interfaces.pm writes and parses
	// it.
	Network = Kind{Ignore: []string{"active", "exists", "altnames", "priority", "families"},
		Stored: map[string]Store{
			"autostart": netAutostart, "comments": netComments, "comments6": netComments6, "netmask": netNetmask,
			"bridge_ports": netPorts, "slaves": netPorts, "bridge_stp": netSTP, "bridge_vlan_aware": netVLANAware,
		},
		ReadIn: map[string]string{"comments6": "comments"}}
	// Zones/Plugin.pm encode_value: nodes and exitnodes join(',', keys %$value).
	// secondary-controllers is an array, read back in the order written, which
	// means nothing to EvpnPlugin.
	SDNZone = Kind{Ignore: sdnIgnore, Sets: []string{"nodes", "exitnodes", "secondary-controllers", "route"},
		Stored: with(with(with(numbers("tag", "mtu", "vrf-vxlan", "advertise-subnets", "disable-arp-nd-suppression",
			"vxlan-port", "exitnodes-local-routing", "bridge-disable-mac-learning", "dedicated-vrf", "ct-zone"),
			"nodes", zoneNodes), "exitnodes", zoneNodes), "route", zoneRoutes)}
	// pve-network: the plain view carries no pending or state, which only the
	// pending view does; dropped should a release add them.
	SDNVNet       = Kind{Ignore: sdnIgnore, Stored: numbers("tag", "vlanaware", "isolate-ports")}
	SDNSubnet     = Kind{Ignore: sdnIgnore, Stored: with(numbers("snat"), "dhcp-range", dhcpRanges)}
	SDNController = Kind{Ignore: sdnIgnore, Stored: numbers("asn", "ebgp-multihop", "ebgp", "bgp-multipath-as-path-relax")}
	SDNIPAM       = Kind{Ignore: sdnIgnore, Stored: numbers("section")}
	SDNDNS        = Kind{Ignore: sdnIgnore, Stored: numbers("ttl", "reversemaskv6")}
	// A metric server's token is kept in /etc/pve/priv, and never read; an
	// OpenTelemetry server's headers are kept in status.cfg, and read.
	MetricServer = Kind{Stored: numbers("port", "disable", "mtu", "timeout", "max-body-size", "verify-certificate",
		"otel-timeout", "otel-verify-ssl", "otel-max-body-size")}
	// proxmox-notify's endpoints (pve-manager API2/Cluster/Notifications.pm): origin
	// is derived (a builtin becomes modified-builtin once edited). The recipient
	// lists are sets, and a webhook's headers and secrets are lists of
	// name=<n>,value=<base64> property strings, which an update sends one per key
	// and a form joins with commas (notifyEntries); Proxmox lists a secret by name
	// alone, so a secret sent with a value always reads as changed. An SMTP
	// password and a Gotify token are never read, so a sent one always does too.
	NotifyEndpoint = Kind{Ignore: []string{"origin"}, Sets: []string{"mailto", "mailto-user", "header", "secret"},
		Stored: with(with(numbers("port", "disable"), "header", notifyEntries), "secret", notifyEntries)}
	// A matcher's lists are sets, its match-field entries are
	// (regex|exact):<field>=<value> (a regex can hold a comma, so they are split
	// where an entry begins), and an expression is stored minified.
	NotifyMatcher = Kind{Ignore: []string{"origin"}, Sets: []string{"match-field", "match-severity", "match-calendar", "target"},
		Stored: with(with(numbers("disable", "invert-match"), "match-field", notifyMatchFields), "expression", notifyExpression)}
	// pve-manager API2/ACMEPlugin.pm: nodes is a list; data, the plugin's DNS
	// API credentials, is a value like any other and is never stored.
	ACMEPlugin = Kind{Sets: []string{"nodes"}, Stored: numbers("validation-delay", "disable")}
	// pve-storage Storage/Plugin.pm encode_value: content via
	// content_hash_to_string and nodes via join(',', keys %$value), both
	// unsorted; the integers and booleans of the API schema numified, as a
	// SectionConfig's are. A plugin's sensitive properties (password,
	// encryption-key, keyring, master-pubkey) are kept out of the config.
	Storage = Kind{Sets: []string{"content", "nodes"}, Stored: numbers("create-base-path", "create-subdirs", "disable",
		"fuse", "krbd", "max-protected-backups", "mkdir", "nocow", "nowritecache", "port", "saferemove",
		"saferemove-stepsize", "shared", "skip-cert-verification", "snapshot-as-volume-chain", "sparse", "tagged_only")}
	// qemu-server: lock is set and cleared by tasks (backup, snapshot,
	// migrate, clone, suspended); parent is the snapshot pointer; vmstate,
	// runningmachine, runningcpu and running-nets-host-mtu are written when a
	// VM hibernates and removed when it resumes (QemuConfig.pm
	// __snapshot_save_vmstate, QemuServer.pm vm_start and
	// remove_left_over_vmstate_opts). The API already drops the snapshot,
	// pending and special (cloud-init, fleecing) sections (AbstractConfig.pm
	// and QemuConfig.pm load_current_config). A value is kept as sent.
	QemuConfig = Kind{Ignore: []string{"lock", "parent", "vmstate", "runningmachine", "runningcpu", "running-nets-host-mtu"}}
	// pve-container: lock and parent, as for a VM.
	LXCConfig = Kind{Ignore: []string{"lock", "parent"}}
	// pve-manager API2/Cluster.pm get_options: allowed-tags is derived per
	// caller from the tag settings and the token's privileges.
	ClusterOptions = Kind{Ignore: []string{"allowed-tags"}}
	// pve-firewall API2/Firewall/Cluster.pm get_options: the options as written.
	FirewallOptions = Kind{}
	// pve-ha-manager API2/HA/Resources.pm index: errors is derived (a group
	// that does not exist).
	HAResource = Kind{Ignore: []string{"errors"}}
	// API2/HA/Rules.pm index: order is the rule's place in rules.cfg, which
	// moves when a rule above it is deleted, and errors is the feasibility
	// check of the moment, derived from the nodes and the other rules.
	HARule = Kind{Ignore: []string{"order", "errors"}, Members: []string{"resources"}}
	// API2/HA/Groups.pm: nodes is re-encoded join(',', keys %$value), unsorted
	// (HA/Groups.pm encode_value).
	HAGroup = Kind{Ignore: []string{"type"}, Sets: []string{"nodes"}}
)

// zoneRoutes is a simple zone's route list as the form sends it, entries joined
// with commas and split where each prefix= begins (the key Proxmox prints
// first), so the commas inside an entry stay in it.
func zoneRoutes(sent string, _ map[string]string) (json.RawMessage, bool) {
	items := []string{}
	if sent != "" {
		for i, part := range strings.Split(sent, ",prefix=") {
			if i > 0 {
				part = "prefix=" + part
			}
			items = append(items, canonicalRoute(part))
		}
	}
	b, _ := json.Marshal(items)
	return b, true
}

// RoutesPrefixFirst is each route with its prefix first, the rest in the order
// sent: what zoneRoutes can split again once the routes are joined with commas.
func RoutesPrefixFirst(routes []string) []string {
	if routes == nil {
		return nil // not sent stays not sent
	}
	out := make([]string, 0, len(routes))
	for _, route := range routes {
		segs := strings.Split(route, ",")
		for i, seg := range segs {
			if strings.HasPrefix(seg, "prefix=") {
				segs = append([]string{seg}, append(segs[:i:i], segs[i+1:]...)...)
				break
			}
		}
		out = append(out, strings.Join(segs, ","))
	}
	return out
}

// canonicalRoute puts a route's keys in the order Proxmox prints them (sorted,
// prefix first as the format's default), so a re-sent route reads as it was.
func canonicalRoute(route string) string {
	keys := []string{"prefix", "distance", "iface", "via"}
	got := map[string]string{}
	for _, seg := range strings.Split(route, ",") {
		if k, v, ok := strings.Cut(seg, "="); ok {
			got[k] = v
		}
	}
	out := []string{}
	for _, k := range keys {
		if v, ok := got[k]; ok {
			out = append(out, k+"="+v)
		}
	}
	if len(out) == 0 {
		return route
	}
	return strings.Join(out, ",")
}

// notifyEntries is a webhook's header or secret list as an update's form sends
// it, entries joined with commas, split where each name= begins; a header's
// base64 value holds no comma.
func notifyEntries(sent string, _ map[string]string) (json.RawMessage, bool) {
	items := []string{}
	if sent != "" {
		for i, part := range strings.Split(sent, ",name=") {
			if i > 0 {
				part = "name=" + part
			}
			items = append(items, part)
		}
	}
	b, _ := json.Marshal(items)
	return b, true
}

// notifyMatchFields is a matcher's match-field list as the form sends it, split
// before each regex: or exact: entry, so a comma inside a regex stays in it.
func notifyMatchFields(sent string, _ map[string]string) (json.RawMessage, bool) {
	items := []string{}
	for i, part := range strings.Split(sent, ",") {
		if i > 0 && !strings.HasPrefix(part, "regex:") && !strings.HasPrefix(part, "exact:") {
			items[len(items)-1] += "," + part
			continue
		}
		items = append(items, part)
	}
	if sent == "" {
		items = items[:0]
	}
	b, _ := json.Marshal(items)
	return b, true
}

// notifyExpression is a matcher's expression as Proxmox stores it, minified.
func notifyExpression(sent string, _ map[string]string) (json.RawMessage, bool) {
	var out bytes.Buffer
	if json.Compact(&out, []byte(sent)) != nil {
		return text(sent), true
	}
	return text(out.String()), true
}
