package collector

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/auditkey"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// Changes to the cluster page's objects that reach no audit row — a replication
// job edited in the Proxmox GUI, an OSD that went down, a pool resized there —
// are recorded in cluster_object_changes (migrations/000119), keyed as audit_log
// is, and classified like a guest's status changes (status_change.go): a change
// something on record explains is not shown.
//
// Replication jobs are recorded by triggers on replication_jobs
// (migrations/000120), whatever wrote the row. The Ceph objects are diffed here,
// pass against pass.

// objectChange is one difference between two readings of a cluster's objects.
type objectChange struct {
	resourceID string
	change     string   // added, removed or changed
	fields     []string // the names of what differs, for changed; sorted
	detail     map[string]any
	node       string    // the OSD's host, for classification; empty when no node owns the object
	lastSeen   time.Time // when the object was last seen as it was, if that is not the previous reading
}

// classifyObjectChanges decides, for the cluster's settled changes on the nodes
// this pass listed the tasks of (and those no node owns), whether something
// already on record explains each (ClassifyClusterObjectChanges). A failure is
// only logged: the changes stay unclassified, and hidden, until a later pass.
func (s *Syncer) classifyObjectChanges(ctx context.Context, cluster db.Cluster, listedNodes []string) {
	if _, err := s.queries.ClassifyClusterObjectChanges(ctx, db.ClassifyClusterObjectChangesParams{
		ClusterID:     cluster.ID,
		SettledBefore: time.Now().Add(-statusChangeSettle),
		ListedNodes:   listedNodes,
		GiveUpBefore:  time.Now().Add(-statusChangeGiveUp),
	}); err != nil {
		s.logger.Warn("failed to classify cluster object changes",
			"cluster_id", cluster.ID,
			"error", err,
		)
	}
}

// markObjectBaseline records that a cluster's objects of one kind have been read,
// at the end of a pass that wrote them all: from the first mark the triggers record
// an object appearing, and the latest says when it was last absent.
func (s *Syncer) markObjectBaseline(ctx context.Context, clusterID uuid.UUID, resourceType string) {
	if err := s.queries.MarkClusterObjectBaseline(ctx, db.MarkClusterObjectBaselineParams{
		ClusterID:    clusterID,
		ResourceType: resourceType,
	}); err != nil {
		s.logger.Warn("failed to mark a cluster's objects as read",
			"cluster_id", clusterID, "resource_type", resourceType, "error", err)
	}
}

// cephSeen is what the last Ceph pass read of one cluster, kept in memory: the
// next pass diffs against it.
type cephSeen struct {
	osds  readings[int, cephOSDMetricSnapshot]
	pools readings[string, cephPoolMetricSnapshot]
	rows  map[string]*changeWindow // the rows each object's fields have added this hour
	noout bool                     // whether the cluster had the noout flag at the last OSD reading
}

// changeWindow is what one field of one object has added to the History since start.
type changeWindow struct {
	start  time.Time
	n      int       // rows filed in the window
	frozen time.Time // when the object was last seen as the baseline holds it, once the cap has held a change back
}

// maxObjectChangesPerHour bounds the rows one field of one object adds in an hour.
// An OSD that flaps, or a pool whose pg_num steps down, would otherwise add one
// every pass; twenty is several real events (a reboot is a down and an up per OSD)
// and cuts a storm off at a row every three minutes. It is counted per field, so a
// storm in one cannot hide a change to another.
const maxObjectChangesPerHour = 20

// window returns the field's window as of now ("" is the object's own existence).
// One that is an hour old has ended: a new one takes its place, and the old one's
// frozen time is returned so the row that ends the hold can say when the object was
// last seen as it was.
func (st *cephSeen) window(resourceType, resourceID, field string, now time.Time) (w *changeWindow, wasFrozen time.Time) {
	key := resourceType + "/" + resourceID + "/" + field
	w = st.rows[key]
	if w != nil && now.Sub(w.start) >= time.Hour {
		wasFrozen = w.frozen
		w = nil
	}
	if w == nil {
		w = &changeWindow{start: now}
		st.rows[key] = w
	}
	return w, wasFrozen
}

// capObjectChanges applies the hourly cap to a pass's changes, field by field, and
// returns what to file and, for each object, the fields (and "" for its existence)
// whose change was held back. A held change is not lost: the caller keeps the
// reading it was seen against as that field's baseline (freezeOSDs, freezePools),
// so every pass that follows sees the field as still changed, and the first one in
// a window that has room files the net change since — once, from where the field
// was last filed to where it is. The caller holds s.cephMu.
func (s *Syncer) capObjectChanges(st *cephSeen, clusterID uuid.UUID, resourceType string, changes []objectChange, lastSeen, now time.Time) (kept []objectChange, frozen map[string]map[string]bool) {
	if st.rows == nil {
		st.rows = map[string]*changeWindow{}
	}
	hold := func(resourceID, field string, w *changeWindow) {
		if frozen == nil {
			frozen = map[string]map[string]bool{}
		}
		if frozen[resourceID] == nil {
			frozen[resourceID] = map[string]bool{}
		}
		frozen[resourceID][field] = true
		if w.frozen.IsZero() {
			w.frozen = lastSeen
			s.logger.Warn("ceph: a field of an object changed more than the hourly cap allows; its later changes this hour are held back and filed as one net change",
				"cluster_id", clusterID, "resource_type", resourceType, "resource_id", resourceID, "field", field, "cap", maxObjectChangesPerHour)
		}
	}
	for _, ch := range changes {
		seen := lastSeen
		take := func(w *changeWindow, wasFrozen time.Time) bool {
			if w.n >= maxObjectChangesPerHour {
				return false
			}
			w.n++
			if !wasFrozen.IsZero() && wasFrozen.Before(seen) {
				seen = wasFrozen
			}
			return true
		}
		if ch.change != "changed" {
			w, wasFrozen := st.window(resourceType, ch.resourceID, "", now)
			if !take(w, wasFrozen) {
				hold(ch.resourceID, "", w)
				continue
			}
			ch.lastSeen = seen
			kept = append(kept, ch)
			continue
		}
		var fields []string
		detail := map[string]any{}
		for _, f := range ch.fields {
			w, wasFrozen := st.window(resourceType, ch.resourceID, f, now)
			if !take(w, wasFrozen) {
				hold(ch.resourceID, f, w)
				continue
			}
			fields = append(fields, f)
			detail[f] = ch.detail[f]
		}
		if len(fields) == 0 {
			continue
		}
		ch.fields, ch.detail, ch.lastSeen = fields, detail, seen
		kept = append(kept, ch)
	}
	for key, w := range st.rows { // the windows that ended and were not renewed above
		if now.Sub(w.start) >= time.Hour {
			delete(st.rows, key)
		}
	}
	return kept, frozen
}

// readings is the last successful reading of one kind of object. A nil map is
// "not read yet": the first reading of a cluster just added or whose Ceph was just
// set up is the baseline and records nothing. After a start the last reading is the
// one saved with the cluster (loadReading), so what changed while Nexara was down is
// recorded.
type readings[K comparable, V any] struct {
	last   map[K]V
	at     time.Time
	loaded bool // the saved reading has been looked for since the start
	took   bool // the last advance took its reading
}

// advance makes cur the latest reading and returns the one before it and when it
// was taken. ok is false when there is nothing to diff against, or when cur
// must not be taken for a reading: an empty list after a populated one is a read
// that came back empty, not a cluster that lost every object, and it changes
// nothing — the earlier reading stays the baseline.
func (r *readings[K, V]) advance(cur map[K]V, now time.Time) (prev map[K]V, prevAt time.Time, ok bool) {
	prev, prevAt = r.last, r.at
	r.took = false
	if prev != nil && len(cur) == 0 && len(prev) > 0 {
		return nil, time.Time{}, false
	}
	r.last, r.at, r.took = cur, now, true
	return prev, prevAt, prev != nil
}

// cephState returns the cluster's Ceph readings; the caller holds s.cephMu.
func (s *Syncer) cephState(clusterID uuid.UUID) *cephSeen {
	if s.cephSeen == nil {
		s.cephSeen = map[uuid.UUID]*cephSeen{}
	}
	st := s.cephSeen[clusterID]
	if st == nil {
		st = &cephSeen{}
		s.cephSeen[clusterID] = st
	}
	return st
}

// observeCephOSDs diffs a successful reading of the cluster's OSDs against the
// last one and records what differs. The caller must not call it for a read
// that failed: a failed read is "could not look", never "every OSD is gone".
func (s *Syncer) observeCephOSDs(ctx context.Context, clusterID uuid.UUID, osds []cephOSDMetricSnapshot, noout bool) {
	s.observeCephOSDsAt(ctx, clusterID, osds, noout, time.Now())
}

func (s *Syncer) observeCephOSDsAt(ctx context.Context, clusterID uuid.UUID, osds []cephOSDMetricSnapshot, noout bool, now time.Time) {
	cur := make(map[int]cephOSDMetricSnapshot, len(osds))
	for _, o := range osds {
		cur[o.OSDID] = o
	}
	if !s.loadReading(ctx, clusterID, "ceph_osd") {
		return
	}
	s.cephMu.Lock()
	st := s.cephState(clusterID)
	prev, prevAt, ok := st.osds.advance(cur, now)
	var kept []objectChange
	if ok {
		changes := diffCephOSDs(prev, cur)
		markNoout(changes, noout || st.noout)
		var frozen map[string]map[string]bool
		kept, frozen = s.capObjectChanges(st, clusterID, "ceph_osd", changes, prevAt, now)
		freezeOSDs(cur, prev, frozen)
	}
	st.noout = noout
	var saved *storedReading
	if st.osds.took {
		saved = st.osdReading()
	}
	s.cephMu.Unlock()
	s.recordObjectChanges(ctx, clusterID, "ceph_osd", kept, prevAt)
	// Saved after the rows are filed: a crash in between files them again after the restart, never loses them.
	s.saveReading(ctx, clusterID, "ceph_osd", saved, now)
}

// observeCephPools is observeCephOSDs for the cluster's pools.
func (s *Syncer) observeCephPools(ctx context.Context, clusterID uuid.UUID, pools []cephPoolMetricSnapshot) {
	s.observeCephPoolsAt(ctx, clusterID, pools, time.Now())
}

func (s *Syncer) observeCephPoolsAt(ctx context.Context, clusterID uuid.UUID, pools []cephPoolMetricSnapshot, now time.Time) {
	cur := make(map[string]cephPoolMetricSnapshot, len(pools))
	for _, p := range pools {
		if auditkey.ValidID(p.PoolName) {
			cur[p.PoolName] = p
		}
	}
	if !s.loadReading(ctx, clusterID, "ceph_pool") {
		return
	}
	s.cephMu.Lock()
	st := s.cephState(clusterID)
	prev, prevAt, ok := st.pools.advance(cur, now)
	var kept []objectChange
	if ok {
		var frozen map[string]map[string]bool
		kept, frozen = s.capObjectChanges(st, clusterID, "ceph_pool", diffCephPools(prev, cur), prevAt, now)
		freezePools(cur, prev, frozen)
	}
	var saved *storedReading
	if st.pools.took {
		saved = st.poolReading()
	}
	s.cephMu.Unlock()
	s.recordObjectChanges(ctx, clusterID, "ceph_pool", kept, prevAt)
	// Saved after the rows are filed, as above.
	s.saveReading(ctx, clusterID, "ceph_pool", saved, now)
}

// The last Ceph reading of a cluster is kept with its baselines
// (cluster_object_baselines.reading), so that a restart of Nexara compares against
// it. It holds what the diff compares of each object, and the fields the hourly cap is
// holding back are in it at the reading they were last recorded at (freezeOSDs).
const storedReadingVersion = 1

type storedOSD struct {
	Name        string  `json:"name"`
	Host        string  `json:"host"`
	Up          bool    `json:"up"`
	In          bool    `json:"in"`
	CrushWeight float64 `json:"crush_weight"`
}

type storedPool struct {
	ID              int      `json:"id"`
	Size            int      `json:"size"`
	MinSize         int      `json:"min_size"`
	PGNum           int      `json:"pg_num"`
	PGNumMin        int      `json:"pg_num_min"`
	Autoscale       string   `json:"autoscale"`
	CrushRule       *string  `json:"crush_rule,omitempty"`
	TargetSize      *int64   `json:"target_size,omitempty"`
	TargetSizeRatio *float64 `json:"target_size_ratio,omitempty"`
}

type storedReading struct {
	Version int                   `json:"v"`
	OSDs    map[string]storedOSD  `json:"osds,omitempty"`
	Pools   map[string]storedPool `json:"pools,omitempty"`
	Noout   bool                  `json:"noout,omitempty"` // the cluster's flag at that reading (OSDs)
	// Frozen has, for each "<id>/<field>" the cap is holding back, when the object was last
	// seen at the reading kept for it.
	Frozen map[string]time.Time `json:"frozen,omitempty"`
}

// osdReading and poolReading render the state for saving; the caller holds s.cephMu.
func (st *cephSeen) osdReading() *storedReading {
	r := &storedReading{Version: storedReadingVersion, OSDs: make(map[string]storedOSD, len(st.osds.last)),
		Noout: st.noout, Frozen: st.frozenOf("ceph_osd")}
	for id, o := range st.osds.last {
		r.OSDs[strconv.Itoa(id)] = storedOSD{Name: o.OSDName, Host: o.Host, Up: o.StatusUp, In: o.StatusIn, CrushWeight: o.CrushWeight}
	}
	return r
}

func (st *cephSeen) poolReading() *storedReading {
	r := &storedReading{Version: storedReadingVersion, Pools: make(map[string]storedPool, len(st.pools.last)),
		Frozen: st.frozenOf("ceph_pool")}
	for name, p := range st.pools.last {
		r.Pools[name] = storedPool{ID: p.PoolID, Size: p.Size, MinSize: p.MinSize, PGNum: p.PGNum, PGNumMin: p.PGNumMin, Autoscale: p.PGAutoscale,
			CrushRule: p.CrushRule, TargetSize: p.TargetSize, TargetSizeRatio: p.TargetSizeRatio}
	}
	return r
}

// frozenOf is when each field of a kind's objects that the cap is holding back was
// last seen at the baseline.
func (st *cephSeen) frozenOf(kind string) map[string]time.Time {
	var out map[string]time.Time
	prefix := kind + "/"
	for key, w := range st.rows {
		if strings.HasPrefix(key, prefix) && !w.frozen.IsZero() {
			if out == nil {
				out = map[string]time.Time{}
			}
			out[strings.TrimPrefix(key, prefix)] = w.frozen
		}
	}
	return out
}

// loadReading restores a kind's last saved reading the first time a pass reads it
// after a start, so that the pass diffs against what Nexara last saw and not against
// nothing. No saved reading is a kind never read: the pass's is the baseline. It
// answers false when the database could not say; the pass is then skipped, since a
// baseline taken now would hide what changed while Nexara was down.
func (s *Syncer) loadReading(ctx context.Context, clusterID uuid.UUID, kind string) bool {
	s.cephMu.Lock()
	st := s.cephState(clusterID)
	loaded := st.osds.loaded
	if kind == "ceph_pool" {
		loaded = st.pools.loaded
	}
	s.cephMu.Unlock()
	if loaded {
		return true
	}
	row, err := s.queries.GetClusterObjectReading(ctx, db.GetClusterObjectReadingParams{ClusterID: clusterID, ResourceType: kind})
	var stored *storedReading
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		s.logger.Warn("ceph: could not load the last saved reading; this pass is skipped",
			"cluster_id", clusterID, "resource_type", kind, "error", err)
		return false
	default:
		var r storedReading
		if err := json.Unmarshal(row.Reading, &r); err != nil || r.Version != storedReadingVersion {
			s.logger.Warn("ceph: the saved reading is not one this version reads; this pass is the baseline",
				"cluster_id", clusterID, "resource_type", kind, "error", err)
		} else {
			stored = &r
		}
	}
	s.cephMu.Lock()
	defer s.cephMu.Unlock()
	if stored != nil {
		if st.rows == nil {
			st.rows = map[string]*changeWindow{}
		}
		for key, at := range stored.Frozen {
			st.rows[kind+"/"+key] = &changeWindow{frozen: at} // a window that has ended, whose hold is remembered
		}
		switch kind {
		case "ceph_osd":
			last := make(map[int]cephOSDMetricSnapshot, len(stored.OSDs))
			for idText, o := range stored.OSDs {
				if id, err := strconv.Atoi(idText); err == nil {
					last[id] = cephOSDMetricSnapshot{ClusterID: clusterID, OSDID: id, OSDName: o.Name, Host: o.Host,
						StatusUp: o.Up, StatusIn: o.In, CrushWeight: o.CrushWeight}
				}
			}
			st.osds.last, st.osds.at, st.noout = last, row.LastReadAt, stored.Noout
		case "ceph_pool":
			last := make(map[string]cephPoolMetricSnapshot, len(stored.Pools))
			for name, p := range stored.Pools {
				last[name] = cephPoolMetricSnapshot{ClusterID: clusterID, PoolID: p.ID, PoolName: name, Size: p.Size, MinSize: p.MinSize,
					PGNum: p.PGNum, PGNumMin: p.PGNumMin, PGAutoscale: p.Autoscale,
					CrushRule: p.CrushRule, TargetSize: p.TargetSize, TargetSizeRatio: p.TargetSizeRatio}
			}
			st.pools.last, st.pools.at = last, row.LastReadAt
		}
	}
	if kind == "ceph_pool" {
		st.pools.loaded = true
	} else {
		st.osds.loaded = true
	}
	return true
}

// saveReading keeps a pass's reading, if it took one, with the time it was taken. A
// failure is logged: the pass's changes are recorded either way, and the next pass
// saves again.
func (s *Syncer) saveReading(ctx context.Context, clusterID uuid.UUID, kind string, r *storedReading, at time.Time) {
	if r == nil {
		return
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return
	}
	if err := s.queries.SaveClusterObjectReading(ctx, db.SaveClusterObjectReadingParams{
		ClusterID: clusterID, ResourceType: kind, Reading: raw, ReadAt: at,
	}); err != nil {
		s.logger.Warn("ceph: failed to save the reading",
			"cluster_id", clusterID, "resource_type", kind, "error", err)
	}
}

// markNoout says, on each OSD that went out, whether the cluster had the noout flag
// when it did — at this reading or the one before: Ceph marks a down OSD out by
// itself only while noout is off, so an out seen with it set is somebody's.
// The classifier (queries/cluster_object_changes.sql) explains an out as Ceph's own
// only when this is recorded as false.
func markNoout(changes []objectChange, noout bool) {
	for _, ch := range changes {
		if in, ok := ch.detail["in"].(map[string]any); ok && ch.change == "changed" && in["to"] == false {
			in["noout"] = noout
		}
	}
}

// freezeOSDs puts back, in the baseline the next pass diffs against, what the cap
// held back: the field as the previous reading had it, or the object as it was (or
// not at all) when it is its existence that was held.
func freezeOSDs(base, prev map[int]cephOSDMetricSnapshot, frozen map[string]map[string]bool) {
	for idText, fields := range frozen {
		id, err := strconv.Atoi(idText)
		if err != nil {
			continue
		}
		old, had := prev[id]
		if fields[""] {
			if had {
				base[id] = old
			} else {
				delete(base, id)
			}
			continue
		}
		cur, still := base[id]
		if !had || !still {
			continue
		}
		for f := range fields {
			switch f {
			case "up":
				cur.StatusUp = old.StatusUp
			case "in":
				cur.StatusIn = old.StatusIn
			case "host":
				cur.Host = old.Host
			case "crush_weight":
				cur.CrushWeight = old.CrushWeight
			}
		}
		base[id] = cur
	}
}

// freezePools is freezeOSDs for pools.
func freezePools(base, prev map[string]cephPoolMetricSnapshot, frozen map[string]map[string]bool) {
	for name, fields := range frozen {
		old, had := prev[name]
		if fields[""] {
			if had {
				base[name] = old
			} else {
				delete(base, name)
			}
			continue
		}
		cur, still := base[name]
		if !had || !still {
			continue
		}
		for f := range fields {
			switch f {
			case "size":
				cur.Size = old.Size
			case "min_size":
				cur.MinSize = old.MinSize
			case "pg_autoscale_mode":
				cur.PGAutoscale = old.PGAutoscale
			case "pg_num_min":
				cur.PGNumMin = old.PGNumMin
			case "pg_num":
				cur.PGNum = old.PGNum
			case "crush_rule":
				cur.CrushRule = old.CrushRule
			case "target_size":
				cur.TargetSize = old.TargetSize
			case "target_size_ratio":
				cur.TargetSizeRatio = old.TargetSizeRatio
			}
		}
		base[name] = cur
	}
}

// recordObjectChanges files each change; lastSeen is when the previous reading
// was taken, unless the change says otherwise. An insert that fails is logged and
// the change is lost — the DB being down is a bigger problem than one missed row.
func (s *Syncer) recordObjectChanges(ctx context.Context, clusterID uuid.UUID, resourceType string, changes []objectChange, lastSeen time.Time) {
	for _, ch := range changes {
		detail, err := json.Marshal(ch.detail)
		if err != nil {
			continue
		}
		fields := ch.fields
		if fields == nil {
			fields = []string{}
		}
		seen := lastSeen
		if !ch.lastSeen.IsZero() {
			seen = ch.lastSeen
		}
		if err := s.queries.InsertClusterObjectChange(ctx, db.InsertClusterObjectChangeParams{
			ClusterID:    clusterID,
			ResourceType: resourceType,
			ResourceID:   ch.resourceID,
			Change:       ch.change,
			Fields:       fields,
			Detail:       detail,
			Node:         ch.node,
			ObservedBy:   "ceph",
			LastSeenAt:   seen,
		}); err != nil {
			s.logger.Warn("failed to record a cluster object change",
				"cluster_id", clusterID, "resource_type", resourceType, "resource_id", ch.resourceID, "error", err)
		}
	}
}

// changedObject is a "changed" difference: the fields' names beside their values.
func changedObject(id string, changed map[string]any, node string) objectChange {
	names := make([]string, 0, len(changed))
	for name := range changed {
		names = append(names, name)
	}
	sort.Strings(names)
	return objectChange{resourceID: id, change: "changed", fields: names, detail: changed, node: node}
}

func osdSnapshot(o cephOSDMetricSnapshot) map[string]any {
	return map[string]any{
		"name": o.OSDName, "host": o.Host, "up": o.StatusUp, "in": o.StatusIn, "crush_weight": o.CrushWeight,
	}
}

// diffCephOSDs is what differs between two readings of a cluster's OSDs: one that
// appeared, one that is gone, and the fields of one that changed — up, in, host
// and crush weight; the name follows the id. Used and total capacity are run
// state and not compared.
func diffCephOSDs(prev, cur map[int]cephOSDMetricSnapshot) []objectChange {
	var out []objectChange
	for id, o := range cur {
		old, existed := prev[id]
		if !existed {
			out = append(out, objectChange{resourceID: strconv.Itoa(id), change: "added", detail: osdSnapshot(o), node: o.Host})
			continue
		}
		changed := map[string]any{}
		if old.StatusUp != o.StatusUp {
			changed["up"] = map[string]any{"from": old.StatusUp, "to": o.StatusUp}
		}
		if old.StatusIn != o.StatusIn {
			changed["in"] = map[string]any{"from": old.StatusIn, "to": o.StatusIn}
		}
		if old.Host != o.Host {
			changed["host"] = map[string]any{"from": old.Host, "to": o.Host}
		}
		if old.CrushWeight != o.CrushWeight {
			changed["crush_weight"] = map[string]any{"from": old.CrushWeight, "to": o.CrushWeight}
		}
		if len(changed) > 0 {
			out = append(out, changedObject(strconv.Itoa(id), changed, o.Host))
		}
	}
	for id, old := range prev {
		if _, still := cur[id]; !still {
			out = append(out, objectChange{resourceID: strconv.Itoa(id), change: "removed", detail: osdSnapshot(old), node: old.Host})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].resourceID != out[j].resourceID {
			return out[i].resourceID < out[j].resourceID
		}
		return out[i].change < out[j].change
	})
	return out
}

// autoscaled reports whether a pool's PG autoscaler mode lets it change the pool's
// pg_num: "on" does, "warn" only advises, "off" and an unreported mode leave it to
// the admin.
func autoscaled(mode string) bool { return mode == "on" }

func poolSnapshot(p cephPoolMetricSnapshot) map[string]any {
	return map[string]any{"pool_id": p.PoolID, "size": p.Size, "min_size": p.MinSize, "pg_num": p.PGNum}
}

// diffCephPools is diffCephOSDs for pools, keyed by name — the key the pool is
// filed under. A pool deleted and made again under its old name is a different
// pool (its id differs), so it is a removal and an addition, not a change.
func diffCephPools(prev, cur map[string]cephPoolMetricSnapshot) []objectChange {
	var out []objectChange
	for name, p := range cur {
		old, existed := prev[name]
		switch {
		case !existed:
			out = append(out, objectChange{resourceID: name, change: "added", detail: poolSnapshot(p)})
		case old.PoolID != p.PoolID:
			out = append(out,
				objectChange{resourceID: name, change: "removed", detail: poolSnapshot(old)},
				objectChange{resourceID: name, change: "added", detail: poolSnapshot(p)})
		default:
			changed := map[string]any{}
			if old.Size != p.Size {
				changed["size"] = map[string]any{"from": old.Size, "to": p.Size}
			}
			if old.MinSize != p.MinSize {
				changed["min_size"] = map[string]any{"from": old.MinSize, "to": p.MinSize}
			}
			if old.PGAutoscale != p.PGAutoscale {
				changed["pg_autoscale_mode"] = map[string]any{"from": old.PGAutoscale, "to": p.PGAutoscale}
			}
			if old.PGNumMin != p.PGNumMin {
				changed["pg_num_min"] = map[string]any{"from": old.PGNumMin, "to": p.PGNumMin}
			}
			if old.CrushRule != nil && p.CrushRule != nil && *old.CrushRule != *p.CrushRule {
				changed["crush_rule"] = map[string]any{"from": *old.CrushRule, "to": *p.CrushRule}
			}
			if old.TargetSize != nil && p.TargetSize != nil && *old.TargetSize != *p.TargetSize {
				changed["target_size"] = map[string]any{"from": *old.TargetSize, "to": *p.TargetSize}
			}
			if old.TargetSizeRatio != nil && p.TargetSizeRatio != nil && *old.TargetSizeRatio != *p.TargetSizeRatio {
				changed["target_size_ratio"] = map[string]any{"from": *old.TargetSizeRatio, "to": *p.TargetSizeRatio}
			}
			// pg_num is the autoscaler's to change while it is on, and moves without
			// anyone editing it (Proxmox reports no target for it, only the live count
			// and the autoscaler's own estimate), so it is compared only while the pool
			// is not autoscaled. What an admin sets under the autoscaler is its mode and
			// minimum, above.
			if !autoscaled(old.PGAutoscale) && !autoscaled(p.PGAutoscale) && old.PGNum != p.PGNum {
				changed["pg_num"] = map[string]any{"from": old.PGNum, "to": p.PGNum}
			}
			if len(changed) > 0 {
				out = append(out, changedObject(name, changed, ""))
			}
		}
	}
	for name, old := range prev {
		if _, still := cur[name]; !still {
			out = append(out, objectChange{resourceID: name, change: "removed", detail: poolSnapshot(old)})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].resourceID != out[j].resourceID {
			return out[i].resourceID < out[j].resourceID
		}
		return out[i].change < out[j].change
	})
	return out
}
