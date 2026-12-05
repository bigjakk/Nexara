package handlers

import (
	"context"
	"encoding/json"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/pvefield"
)

// auditFieldNames is the names, never the values, of the Proxmox fields an
// update sends, for its audit row's fields: the change observer explains only
// those, and the ones Proxmox derives from them, as changed by the row
// (internal/collector observer_explain.go). view:audit is held by every
// Viewer, so a name is all a row may carry. also names more: a field it
// clears beside its params.
func auditFieldNames(params any, also ...string) []string {
	return auditSentOf(params).names(also...)
}

// auditSent is what an update sends Proxmox: each field's value by its name,
// as the client writes it, and the names its delete list clears. It is
// compared, by changed, and never kept.
type auditSent struct {
	values  map[string]string
	cleared []string
}

// auditSentOf reads params, a request struct of the proxmox package whose
// fields are tagged with Proxmox's names — each that is set counts, a non-nil
// pointer, a non-empty string or list, a non-zero number, embedded structs
// included — or a form, every key of it. always names a field the client
// sends whatever its value (an interface's autostart). digest, the config's
// checksum, is no field.
func auditSentOf(params any, always ...string) auditSent {
	s := auditSent{values: map[string]string{}}
	if form, ok := params.(url.Values); ok {
		for key, values := range form {
			switch key {
			case "delete":
				for _, v := range values {
					s.cleared = append(s.cleared, pvefield.SplitList(v)...)
				}
			case "digest":
			default:
				s.values[key] = strings.Join(values, ",")
			}
		}
		return s
	}
	forced := map[string]bool{}
	for _, name := range always {
		forced[name] = true
	}
	auditStructSent(reflect.ValueOf(params), forced, &s)
	return s
}

func auditStructSent(v reflect.Value, forced map[string]bool, s *auditSent) {
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return
	}
	for i := range v.NumField() {
		field, value := v.Type().Field(i), v.Field(i)
		if !field.IsExported() {
			continue
		}
		if field.Anonymous {
			auditStructSent(value, forced, s)
			continue
		}
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		switch {
		case name == "" || name == "-" || name == "digest" || value.IsZero() && !forced[name]:
		case name == "delete" && value.Kind() == reflect.String:
			s.cleared = append(s.cleared, pvefield.SplitList(value.String())...)
		case name == "delete" && value.Kind() == reflect.Slice:
			for j := range value.Len() {
				s.cleared = append(s.cleared, value.Index(j).String())
			}
		default:
			s.values[name] = auditValueText(value)
		}
	}
}

// auditValueText is a field's value as the proxmox clients write it in a form:
// a number in decimal, a flag as 1 or 0, a list joined by commas.
func auditValueText(v reflect.Value) string {
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return ""
		}
		v = v.Elem()
	}
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(v.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.FormatUint(v.Uint(), 10)
	case reflect.Bool:
		if v.Bool() {
			return "1"
		}
		return "0"
	case reflect.Slice:
		items := make([]string, 0, v.Len())
		for j := range v.Len() {
			items = append(items, auditValueText(v.Index(j)))
		}
		return strings.Join(items, ",")
	}
	return v.String()
}

// names is every name sent and cleared, and each of also.
func (s auditSent) names(also ...string) []string {
	names := map[string]bool{}
	for name := range s.values {
		names[name] = true
	}
	for _, name := range slices.Concat(s.cleared, also) {
		if name != "" {
			names[name] = true
		}
	}
	return slices.Sorted(maps.Keys(names))
}

// changed is the names of what the write changes, beside before, the object as
// its handler read it just before writing it: a name sent whose value Proxmox
// stores otherwise than the one read, compared as the change observer compares
// them (kind, pvefield.Kind.Changed), and a name cleared that the object had,
// so a form sent whole names only what it changes. before nil — the read
// failed — is every name (auditFields marks it so).
func (s auditSent) changed(before map[string]json.RawMessage, kind pvefield.Kind) []string {
	if before == nil {
		return s.names()
	}
	names := map[string]bool{}
	for name := range s.values {
		if kind.Changed(name, before, s.values) {
			names[name] = true
		}
	}
	for _, name := range s.cleared {
		if raw := before[name]; len(raw) > 0 && string(raw) != "null" {
			names[name] = true
		}
	}
	return slices.Sorted(maps.Keys(names))
}

// auditFields is details with an update's fields: what its write changes
// (changed) or, when its object could not be read first, every field it sent,
// and fields_unverified, by which the observer's classifier takes the row to
// explain no field (internal/collector observer_explain.go, FieldsFrom).
func auditFields(details map[string]any, sent auditSent, before map[string]json.RawMessage, kind pvefield.Kind) map[string]any {
	return auditChanges(details, "fields", sent.changed(before, kind), before)
}

// auditChanges is details with names under key, and fields_unverified when the
// object could not be read first and names is every one sent.
func auditChanges(details map[string]any, key string, names []string, before map[string]json.RawMessage) map[string]any {
	details[key] = names
	if before == nil {
		details["fields_unverified"] = true
	}
	return details
}

// guestConfigDetails is a guest config write's details: fields, the values it
// sent, which a History shows (AuditLogAs records a secret among them as
// "(set)"), and changed, what the write moved: the config read just before and
// just after the synchronous write, compared as the observer compares them
// (movedFields). So a disk or a network device re-sent as it was names nothing,
// whatever text qemu-server rewrites it to (print_drive, print_net, the boot
// order, the tags, a cdrom's alias), nor does a revert that leaves its value;
// what the write itself moves beside it (a disk replaced into unused<n>, a
// vmgenid generated) is named. The observer's config rule explains only changed.
// When either read fails, changed is every key it sent, deleted or reverted, and
// fields_unverified, by which the rule explains none. skiplock is no key.
func guestConfigDetails(fields map[string]string, before, after map[string]json.RawMessage, kind pvefield.Kind) map[string]any {
	// The digest is a hash of the whole file, env included, which a Viewer may
	// not read, and the row is Viewer-readable: it is not recorded.
	recorded := maps.Clone(fields)
	delete(recorded, "digest")
	details := map[string]any{"fields": recorded}
	if moved, ok := movedFields(before, after, kind); ok {
		details["changed"] = moved
		return details
	}
	form := url.Values{}
	for k, v := range fields {
		if k != "revert" && k != "skiplock" {
			form.Set(k, v)
		}
	}
	names := slices.Concat(auditSentOf(form).names(), pvefield.SplitList(fields["revert"]))
	slices.Sort(names)
	details["changed"] = slices.Compact(names)
	details["fields_unverified"] = true
	return details
}

// movedFields is what a synchronous write changed: the fields of its object
// whose canonical form moved between before and after, the object read just
// before and just after the write, exactly as the observer will find them moved
// (pvefield.Kind.Moved) — what it rewrote beside what it sent, and nothing it
// re-sent as it was. ok is false when either reading is missing: what the write
// changed is then unverified.
func movedFields(before, after map[string]json.RawMessage, kind pvefield.Kind) (moved []string, ok bool) {
	if before == nil || after == nil {
		return nil, false
	}
	return kind.Moved(before, after), true
}

// keepMoved is details with each of set's fields the write moved, by its name
// with the value sent, or with all of them and fields_unverified when that
// cannot be told (movedFields): the row of an update whose details are the
// fields it set as keys (an HA object's, the cluster firewall's options), so
// the observer's keys rule names only what the write moved. A comment is free
// text a Viewer may not read: it is kept as comment_changed: true, which the
// keys rule reads as the comment.
func keepMoved(details, set map[string]any, moved []string, ok bool) map[string]any {
	for name, v := range set {
		if !ok || slices.Contains(moved, name) {
			if name == "comment" {
				details["comment_changed"] = true
				continue
			}
			details[name] = v
		}
	}
	if !ok {
		details["fields_unverified"] = true
	}
	return details
}

// readListed is readBefore for an object the observer reads in a list (an HA
// resource, group or rule): the item of target's list that match picks, nil
// when the list cannot be read or holds none.
func readListed(ctx context.Context, client *proxmox.Client, target proxmox.ObserveTarget, match func(map[string]json.RawMessage) bool) map[string]json.RawMessage {
	raw, err := client.ObserveRead(ctx, target)
	if err != nil {
		return nil
	}
	var items []map[string]json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return nil
	}
	for _, item := range items {
		if match(item) {
			return item
		}
	}
	return nil
}

// readBefore reads the object an update is about to write, raw, for
// auditSent.changed — readBefore(ctx, client)(proxmox.ObjectSDN(kind, id)) —
// or, for movedFields, has just written; nil when it cannot, and the row then
// names every field the update sends.
func readBefore(ctx context.Context, client *proxmox.Client) func(proxmox.ObserveTarget, error) map[string]json.RawMessage {
	return func(target proxmox.ObserveTarget, err error) map[string]json.RawMessage {
		if err != nil {
			return nil
		}
		raw, err := client.ObserveRead(ctx, target)
		if err != nil {
			return nil
		}
		var obj map[string]json.RawMessage
		if json.Unmarshal(raw, &obj) != nil {
			return nil
		}
		return obj
	}
}
