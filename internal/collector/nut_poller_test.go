package collector

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/castore"
	"github.com/bigjakk/nexara/internal/castore/castoretest"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/nut"
	"github.com/bigjakk/nexara/internal/nut/nuttest"
)

func TestUpsTransitions(t *testing.T) {
	t.Parallel()
	pf := func(v float64) *float64 { return &v }
	read := func(state nut.State, flags ...string) upsSnapshot {
		s := upsSnapshot{Reach: upsReachOK, State: state, Flags: map[string]bool{}, Status: flags, Charge: pf(80)}
		for _, f := range flags {
			s.Flags[f] = true
		}
		return s
	}
	// An unread snapshot carries no power flags, so a power episode that the
	// three-outcome guard failed to protect would visibly close.
	unread := func(reach string, _ upsSnapshot) upsSnapshot {
		return upsSnapshot{Reach: reach, State: nut.StateUnknown, Flags: map[string]bool{}}
	}
	ol, ob, lb := read(nut.StateOnline, "OL"), read(nut.StateOnBattery, "OB"), read(nut.StateLowBattery, "OB", "LB")
	open := func(kinds ...string) map[string]upsEpisodeDetails {
		m := map[string]upsEpisodeDetails{}
		for _, k := range kinds {
			m[k] = upsEpisodeDetails{LowestCharge: pf(80)}
		}
		return m
	}

	for _, tc := range []struct {
		name string
		open map[string]upsEpisodeDetails
		// prev documents the transition; the rules read only open and next.
		prev, next upsSnapshot
		gap        bool
		want       []string
	}{
		{"steady on mains", nil, ol, ol, false, nil},
		{"mains lost", nil, ol, ob, false, []string{"open on_battery"}},
		{"battery falls", open("on_battery"), ob, func() upsSnapshot { s := ob; s.Charge = pf(60); return s }(), false, []string{"update on_battery"}},
		{"goes low", open("on_battery"), ob, lb, false, []string{"open low_battery"}},
		{"mains back", open("on_battery"), ob, ol, false, []string{"close on_battery"}},
		{"mains back after a gap", open("on_battery"), ob, ol, true, []string{"close on_battery unobserved"}},
		// Could not look is neither yes nor no: the outage stays open.
		{"contact lost mid-outage", open("on_battery"), ob, unread(upsReachUnreachable, ob), false, []string{"open unreachable"}},
		{"contact back", open("on_battery", "unreachable"), unread(upsReachUnreachable, ob), ob, false, []string{"close unreachable"}},
		{"driver down", nil, ol, unread(upsReachDriverDown, ol), false, []string{"open stale"}},
		{"replace battery raised", nil, ol, read(nut.StateOnline, "OL", "RB"), false, []string{"open replace_battery"}},
		{"trim then boost is one correction", open("voltage_correction"), read(nut.StateOnline, "OL", "TRIM"), read(nut.StateOnline, "OL", "BOOST"), false, nil},
		{"self-test finished", nil, ol, func() upsSnapshot { s := ol; s.TestDone = true; return s }(), false, []string{"point self_test"}},
	} {
		var got []string
		for _, c := range upsTransitions(tc.open, tc.next, tc.gap) {
			s := [...]string{"open", "update", "close", "point"}[c.Op] + " " + c.Kind
			if c.Unobserved {
				s += " unobserved"
			}
			got = append(got, s)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestSelfTest(t *testing.T) {
	t.Parallel()
	base := func(result string, running bool) upsSnapshot {
		return upsSnapshot{TestResult: result, TestRunning: running}
	}
	for _, tc := range []struct {
		name          string
		prev          upsSnapshot
		raw           string
		result        string
		running, done bool
	}{
		{"first value is a baseline", base("", false), "Done and passed", "Done and passed", false, false},
		{"running is not a result", base("Done and passed", false), "In progress", "Done and passed", true, false},
		{"the same result after a run is a new test", base("Done and passed", true), "Done and passed", "Done and passed", false, true},
		{"a changed result", base("Done and passed", false), "Done and warning", "Done and warning", false, true},
		{"unchanged", base("Done and passed", false), "Done and passed", "Done and passed", false, false},
		{"a run seen before any baseline", base("", true), "Done and passed", "Done and passed", false, true},
	} {
		result, running, done := selfTest(tc.prev, tc.raw)
		if result != tc.result || running != tc.running || done != tc.done {
			t.Errorf("%s: got %q %v %v", tc.name, result, running, done)
		}
	}
}

// One poller against the fake upsd, tick by tick: what it writes, and that it
// announces a change only when there is one.
func TestNutPoller_Polls(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fake := nuttest.NewServer(t)
	fake.SetDevice("ups01", nuttest.Device{Description: "Rack UPS", Vars: map[string]string{
		"ups.status": "OL", "battery.charge": "100", "battery.runtime": "1440", "ups.load": "38",
		"ups.test.result": "Done and passed",
	}})
	host, port := fake.Addr()
	q := newFakeNutQueries(db.NutServer{ID: uuid.New(), Name: "nut01", Host: host, Port: int32(port), TlsMode: "off", Enabled: true})
	pub := &mockEventPub{}
	p := NewNutPoller(q, "", NutPollerConfig{Interval: time.Second}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	p.SetEventPublisher(pub)
	clock := time.Date(2026, 11, 2, 3, 12, 0, 0, time.UTC)
	p.now = func() time.Time { return clock }
	st := p.loadServerState(ctx, q.server)
	defer st.closeConn()
	tick := func(d time.Duration) { clock = clock.Add(d); p.poll(ctx, st) }

	tick(0)
	dev := q.device("ups01")
	if dev.State != "online" || dev.Reachability != upsReachOK || q.metrics != 1 || len(q.events) != 0 {
		t.Fatalf("first poll: state %q reach %q metrics %d events %v", dev.State, dev.Reachability, q.metrics, q.events)
	}
	if !json.Valid(dev.VarDescriptions) || pub.countKind(events.KindUPSChange) != 1 {
		t.Fatalf("first poll: descriptions %s, %d change events", dev.VarDescriptions, pub.countKind(events.KindUPSChange))
	}

	tick(time.Second)
	if q.metrics != 2 || pub.countKind(events.KindUPSChange) != 1 {
		t.Errorf("steady poll: metrics %d, %d change events; want 2 and still 1", q.metrics, pub.countKind(events.KindUPSChange))
	}

	fake.SetVar("ups01", "ups.status", "OB DISCHRG")
	fake.SetVar("ups01", "battery.charge", "80")
	tick(time.Second)
	if got := q.openKinds(); !slices.Equal(got, []string{"on_battery"}) || pub.countKind(events.KindUPSChange) != 2 {
		t.Fatalf("mains lost: open %q, %d change events", got, pub.countKind(events.KindUPSChange))
	}

	fake.SetReachable(false)
	tick(time.Second)
	if dev := q.device("ups01"); dev.Reachability != upsReachUnreachable || dev.State != "on_battery" || q.pollError == "" {
		t.Fatalf("server gone: reach %q state %q error %q", dev.Reachability, dev.State, q.pollError)
	}
	if got := q.openKinds(); !slices.Equal(got, []string{"on_battery", "unreachable"}) {
		t.Fatalf("server gone: open %q; the outage must stay open", got)
	}

	// Nexara restarts mid-outage: the new worker resumes from the open rows.
	st.closeConn()
	st = p.loadServerState(ctx, q.server)
	defer st.closeConn()
	if d := st.devices["ups01"]; d == nil || len(d.open) != 2 {
		t.Fatalf("after a restart: %+v; want the two open episodes resumed", d)
	}

	// Back a minute later, on mains: contact is seen returning, the end of the
	// outage is not.
	fake.SetReachable(true)
	fake.SetVar("ups01", "ups.status", "OL")
	tick(time.Minute)
	if got := q.openKinds(); len(got) != 0 {
		t.Fatalf("back on mains: still open %q", got)
	}
	for _, e := range q.events {
		if observed := e.kind == "unreachable"; e.endObserved != observed {
			t.Errorf("%s closed with end_observed=%v", e.kind, e.endObserved)
		}
	}

	// Disabled mid-outage, upsd gone too: nothing watches it any more, so the
	// episodes are closed as not observed instead of reading as ongoing.
	fake.SetVar("ups01", "ups.status", "OB")
	tick(time.Second)
	fake.SetReachable(false)
	tick(time.Minute)
	setEnabled := func(on bool) { q.mu.Lock(); q.server.Enabled = on; q.mu.Unlock() }
	setEnabled(false)
	p.reconcile(ctx, map[uuid.UUID]*nutWorker{})
	if got := q.openKinds(); len(got) != 0 {
		t.Fatalf("after disabling: still open %q", got)
	}

	// Re-enabled with upsd still gone: the loss of contact is recorded again.
	setEnabled(true)
	st.closeConn()
	st = p.loadServerState(ctx, q.server)
	defer st.closeConn()
	tick(time.Second)
	if got := q.openKinds(); !slices.Equal(got, []string{"unreachable"}) {
		t.Errorf("re-enabled while unreachable: open %q, want the loss recorded again", got)
	}
}

// A connection lost between two GET DESC answers keeps the descriptions read
// before it: they are marked described, so a dropped batch is never re-read.
func TestNutPoller_KeepsDescriptionsReadBeforeAConnectionError(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fake := nuttest.NewServer(t)
	fake.SetDevice("ups01", nuttest.Device{Description: "Rack UPS",
		Vars:  map[string]string{"battery.charge": "100", "ups.load": "38", "ups.status": "OL"},
		Descs: map[string]string{"battery.charge": "Battery charge (percent)"}})
	fake.DropOn("GET DESC ups01 ups.load")
	host, port := fake.Addr()
	q := newFakeNutQueries(db.NutServer{ID: uuid.New(), Name: "nut01", Host: host, Port: int32(port), TlsMode: "off", Enabled: true})
	p := NewNutPoller(q, "", NutPollerConfig{Interval: time.Second}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	st := p.loadServerState(ctx, q.server)
	defer st.closeConn()
	p.poll(ctx, st)

	var descs map[string]string
	_ = json.Unmarshal(q.device("ups01").VarDescriptions, &descs)
	if descs["battery.charge"] != "Battery charge (percent)" {
		t.Errorf("stored descriptions %v; want battery.charge's kept", descs)
	}
	if st.devices["ups01"].described["ups.load"] {
		t.Error("ups.load marked described; its GET DESC never got an answer")
	}
}

// A failed attempt can take a whole timeout. The backoff runs from when it
// failed, or a dead host would be redialled on every tick.
func TestNutPoller_BacksOffFromTheFailure(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	q := newFakeNutQueries(db.NutServer{ID: uuid.New(), Name: "nut01", Host: "127.0.0.1", Port: 1, TlsMode: "off", Enabled: true})
	p := NewNutPoller(q, "", NutPollerConfig{Interval: time.Second}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	clock := time.Date(2026, 11, 2, 3, 12, 0, 0, time.UTC)
	p.now = func() time.Time { return clock }
	dials := 0
	p.dial = func(context.Context, nut.Config) (*nut.Client, error) {
		dials++
		clock = clock.Add(nutBackoffBase) // the attempt times out
		return nil, errors.New("i/o timeout")
	}
	st := p.loadServerState(ctx, q.server)
	p.poll(ctx, st)
	clock = clock.Add(nutBackoffBase / 2)
	p.poll(ctx, st)
	if dials != 1 {
		t.Errorf("dialled %d times; the second poll falls inside the backoff", dials)
	}
}

// The poller keeps its connection between polls, so one made under a CA since removed must be
// dialled again. Not parallel: the trusted CAs are the process's.
func TestNutPoller_RedialsWhenTheTrustedCAsChange(t *testing.T) {
	t.Cleanup(func() { castore.Set(nil) })
	ctx := context.Background()
	host, port := nuttest.NewServer(t).Addr()
	q := newFakeNutQueries(db.NutServer{ID: uuid.New(), Name: "nut01", Host: host, Port: int32(port), TlsMode: "off", Enabled: true})
	p := NewNutPoller(q, "", NutPollerConfig{Interval: time.Second}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	dials := 0
	p.dial = func(ctx context.Context, cfg nut.Config) (*nut.Client, error) { dials++; return nut.Dial(ctx, cfg) }
	st := p.loadServerState(ctx, q.server)
	defer st.closeConn()
	p.poll(ctx, st)
	p.poll(ctx, st)
	castore.Set([]*x509.Certificate{castoretest.New(t, "root01", nil, time.Hour).Cert})
	p.poll(ctx, st)
	p.poll(ctx, st)
	if dials != 2 {
		t.Errorf("dialled %d times, want once, and again when the CAs changed", dials)
	}
}

// fakeNutQueries is an in-memory NutQueries for one server.
type fakeNutQueries struct {
	mu        sync.Mutex
	server    db.NutServer
	devices   map[string]db.UpsDevice
	metrics   int
	events    []*fakeUpsEvent
	pollError string
	// The login queries only record what they were given; the SQL that
	// counts and marks logins is tested in internal/db.
	nodeAddrs []db.ListNodeLoginAddressesRow
	listings  map[string][][]string
	marked    map[string]int
	listedAt  map[string]time.Time
	feeds     map[string][]string
	feedCalls int
}

type fakeUpsEvent struct {
	upsID       uuid.UUID
	kind        string
	open        bool
	endObserved bool
	details     json.RawMessage
}

func newFakeNutQueries(s db.NutServer) *fakeNutQueries {
	return &fakeNutQueries{server: s, devices: map[string]db.UpsDevice{}, listings: map[string][][]string{},
		marked: map[string]int{}, listedAt: map[string]time.Time{}, feeds: map[string][]string{}}
}

func (f *fakeNutQueries) device(name string) db.UpsDevice {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.devices[name]
}

func (f *fakeNutQueries) openKinds() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, e := range f.events {
		if e.open {
			out = append(out, e.kind)
		}
	}
	slices.Sort(out)
	return out
}

func (f *fakeNutQueries) byID(id uuid.UUID) (string, db.UpsDevice) {
	for n, d := range f.devices {
		if d.ID == id {
			return n, d
		}
	}
	panic(fmt.Sprintf("no device %s", id))
}

func (f *fakeNutQueries) ListEnabledNutServers(context.Context) ([]db.NutServer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.server.Enabled {
		return nil, nil
	}
	return []db.NutServer{f.server}, nil
}

func (f *fakeNutQueries) CloseUpsEventsOfDisabledServers(context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int64
	for _, e := range f.events {
		if e.open && !f.server.Enabled {
			e.open, e.endObserved = false, false
			n++
		}
	}
	return n, nil
}

func (f *fakeNutQueries) ListUpsDevicesByServer(context.Context, uuid.UUID) ([]db.UpsDevice, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]db.UpsDevice, 0, len(f.devices))
	for _, d := range f.devices {
		out = append(out, d)
	}
	return out, nil
}

func (f *fakeNutQueries) UpsertUpsDevice(_ context.Context, a db.UpsertUpsDeviceParams) (db.UpsDevice, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.devices[a.UpsName]
	if !ok {
		d = db.UpsDevice{ID: uuid.New(), ServerID: a.ServerID, UpsName: a.UpsName, State: "unknown",
			Reachability: upsReachUnknown, Vars: []byte("{}"), VarDescriptions: []byte("{}")}
	}
	d.Description, d.Present = a.Description, true
	f.devices[a.UpsName] = d
	return d, nil
}

func (f *fakeNutQueries) MarkUpsDevicesAbsent(context.Context, db.MarkUpsDevicesAbsentParams) error {
	return nil
}

func (f *fakeNutQueries) RecordUpsReading(_ context.Context, a db.RecordUpsReadingParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, d := f.byID(a.ID)
	d.Status, d.State, d.Reachability, d.Vars, d.LastReadingAt = a.Status, a.State, upsReachOK, a.Vars, a.ReadAt
	f.devices[n] = d
	return nil
}

func (f *fakeNutQueries) SetUpsReachability(_ context.Context, a db.SetUpsReachabilityParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, d := f.byID(a.ID)
	d.Reachability = a.Reachability
	f.devices[n] = d
	return nil
}

func (f *fakeNutQueries) MergeUpsVarDescriptions(_ context.Context, a db.MergeUpsVarDescriptionsParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, d := f.byID(a.ID)
	d.VarDescriptions = a.Descriptions
	f.devices[n] = d
	return nil
}

func (f *fakeNutQueries) SetUpsDeviceControls(_ context.Context, a db.SetUpsDeviceControlsParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, d := f.byID(a.ID)
	d.Commands, d.RwVars, d.CommandsListedAt, d.CommandsDriver = a.Commands, a.RwVars, a.ListedAt, a.Driver
	f.devices[n] = d
	return nil
}

func (f *fakeNutQueries) InsertUpsMetric(context.Context, db.InsertUpsMetricParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.metrics++
	return nil
}

func (f *fakeNutQueries) ListOpenUpsEventsByServer(context.Context, uuid.UUID) ([]db.UpsEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []db.UpsEvent
	for _, e := range f.events {
		if e.open {
			out = append(out, db.UpsEvent{UpsID: e.upsID, Kind: e.kind, Details: e.details})
		}
	}
	return out, nil
}

func (f *fakeNutQueries) OpenUpsEvent(_ context.Context, a db.OpenUpsEventParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, &fakeUpsEvent{upsID: a.UpsID, kind: a.Kind, open: true, details: a.Details})
	return nil
}

func (f *fakeNutQueries) UpdateOpenUpsEvent(_ context.Context, a db.UpdateOpenUpsEventParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range f.events {
		if e.open && e.upsID == a.UpsID && e.kind == a.Kind {
			e.details = a.Details
		}
	}
	return nil
}

func (f *fakeNutQueries) CloseUpsEvent(_ context.Context, a db.CloseUpsEventParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range f.events {
		if e.open && e.upsID == a.UpsID && e.kind == a.Kind {
			e.open, e.endObserved, e.details = false, a.EndObserved, a.Details
		}
	}
	return nil
}

func (f *fakeNutQueries) InsertUpsPointEvent(_ context.Context, a db.InsertUpsPointEventParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, &fakeUpsEvent{upsID: a.UpsID, kind: a.Kind, endObserved: true, details: a.Details})
	return nil
}

func (f *fakeNutQueries) SetNutServerPolled(context.Context, db.SetNutServerPolledParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pollError = ""
	return nil
}

func (f *fakeNutQueries) SetNutServerPollError(_ context.Context, a db.SetNutServerPollErrorParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pollError = a.LastPollError
	return nil
}

func (f *fakeNutQueries) GetNutServer(context.Context, uuid.UUID) (db.NutServer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.server, nil
}

func (f *fakeNutQueries) SetNutServerHostNode(_ context.Context, a db.SetNutServerHostNodeParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.server.HostClusterID.Valid && a.Host == f.server.Host && a.Port == f.server.Port {
		f.server.HostClusterID = pgtype.UUID{Bytes: a.ClusterID, Valid: true}
		f.server.HostNodeName = pgtype.Text{String: a.NodeName, Valid: true}
	}
	return nil
}

func (f *fakeNutQueries) ListNodeLoginAddresses(context.Context) ([]db.ListNodeLoginAddressesRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.nodeAddrs, nil
}

func (f *fakeNutQueries) UpsertUpsClients(_ context.Context, a db.UpsertUpsClientsParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	name, _ := f.byID(a.UpsID)
	f.listings[name] = append(f.listings[name], a.Addresses)
	return nil
}

func (f *fakeNutQueries) MarkUpsClientsMissed(_ context.Context, a db.MarkUpsClientsMissedParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	name, _ := f.byID(a.UpsID)
	f.marked[name]++
	return nil
}

func (f *fakeNutQueries) PruneUpsClients(context.Context, db.PruneUpsClientsParams) error {
	return nil
}

func (f *fakeNutQueries) InsertFoundUpsFeed(_ context.Context, a db.InsertFoundUpsFeedParams) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.feedCalls++
	name, _ := f.byID(a.UpsID)
	if slices.Contains(f.feeds[name], a.NodeName) {
		return 0, nil
	}
	f.feeds[name] = append(f.feeds[name], a.NodeName)
	return 1, nil
}

func (f *fakeNutQueries) SetUpsClientsListed(_ context.Context, a db.SetUpsClientsListedParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	name, _ := f.byID(a.ID)
	f.listedAt[name] = a.ListedAt.Time
	return nil
}
