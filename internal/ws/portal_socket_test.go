package ws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	gorillaws "github.com/gorilla/websocket"

	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/portal/portaltest"
)

// policySource is a PortalSource whose answers a case sets.
type policySource struct {
	on       bool
	machines []uuid.UUID
	err      error
}

func (p policySource) Enabled(context.Context) (bool, error) { return p.on, p.err }

func (p policySource) ListMachines(context.Context, uuid.UUID) ([]db.ListPortalMachinesForUserRow, error) {
	rows := make([]db.ListPortalMachinesForUserRow, 0, len(p.machines))
	for _, id := range p.machines {
		rows = append(rows, db.ListPortalMachinesForUserRow{ID: id})
	}
	return rows, p.err
}

// A portal socket holds only rooms named with its own user, for a machine of theirs,
// while the portal is on; every refusal is the same, and a staff room is no name at all.
func TestPortalPolicy(t *testing.T) {
	t.Parallel()
	me, someone, mine, theirs := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	on := policySource{on: true, machines: []uuid.UUID{mine}}
	tests := []struct {
		name         string
		src          policySource
		ch           string
		valid, allow bool
	}{
		{"own list", on, PortalMachinesChannel(me), true, true},
		{"own machine", on, PortalMachineChannel(me, mine), true, true},
		{"a machine not theirs, or none at all", on, PortalMachineChannel(me, theirs), true, false},
		{"another person's list", on, PortalMachinesChannel(someone), true, false},
		{"another person's room of a machine they share", on, PortalMachineChannel(someone, mine), true, false},
		{"the portal off", policySource{machines: []uuid.UUID{mine}}, PortalMachinesChannel(me), true, false},
		{"a lookup that fails", policySource{on: true, err: errors.New("db down")}, PortalMachinesChannel(me), true, false},
		{"a staff room", on, "cluster:" + uuid.NewString() + ":metrics", false, false},
		{"the staff system room", on, SystemEventsChannel, false, false},
		{"an upper-case id", on, fmt.Sprintf("portal:%s:machines", "ABCDEF01-0000-4000-8000-000000000000"), false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := &portalPolicy{userID: me, src: tc.src, logger: testLogger()}
			if _, got := parsePortalChannel(tc.ch); got != tc.valid {
				t.Errorf("parsePortalChannel(%q) valid = %v, want %v", tc.ch, got, tc.valid)
			}
			allowed, _ := p.allowed([]string{tc.ch})
			if got := tc.valid && allowed[tc.ch]; got != tc.allow {
				t.Errorf("allowed(%q) = %v, want %v", tc.ch, got, tc.allow)
			}
		})
	}

	// The re-check drops what the person no longer holds, and nothing when it cannot look.
	held := []string{PortalMachinesChannel(me), PortalMachineChannel(me, mine)}
	p := &portalPolicy{userID: me, src: policySource{on: true}, logger: testLogger()}
	if drop, err := p.recheck(context.Background(), held); err != nil || len(drop) != 1 || drop[0] != held[1] {
		t.Errorf("machine removed: drop = %v, %v; want only %s", drop, err, held[1])
	}
	p.src = policySource{}
	if drop, _ := p.recheck(context.Background(), held); len(drop) != 2 {
		t.Errorf("portal off: drop = %v, want both", drop)
	}
	p.src = policySource{on: true, err: errors.New("db down")}
	if drop, err := p.recheck(context.Background(), held); err == nil || len(drop) != 0 {
		t.Errorf("failed lookup: drop = %v, %v; want nothing dropped and the error", drop, err)
	}
}

// The feeder sends a room the GET route's answer (the list as its bare items), again
// only when it changed, on the sweep while triggers are fresh, and afresh to a room
// joined again; nothing for a machine that is no longer the person's, and it audits a
// detach its read made.
func TestPortalFeed(t *testing.T) {
	t.Parallel()
	dir := &portaltest.Directory{On: true}
	machine, m := dir.Add()
	user := uuid.New()
	hub := NewPortalHub(testLogger(), 0)
	hub.Run()
	t.Cleanup(hub.Stop)
	client, lister := newTestClient(), newTestClient()
	room, listRoom := PortalMachineChannel(user, machine), PortalMachinesChannel(user)
	hub.Subscribe(client, room)
	hub.Subscribe(lister, listRoom)
	drainOne(t, client, time.Second) // subscribed
	drainOne(t, lister, time.Second)

	audits := portaltest.NewInviteWorld()
	f := NewPortalFeed(hub, dir, audits, nil, testLogger())
	ctx := context.Background()
	cluster := "nexara:events:" + portaltest.ClusterID.String()
	frame := func(c *Client, room string) []byte {
		t.Helper()
		var msg OutgoingMessage
		if err := json.Unmarshal(drainOne(t, c, time.Second), &msg); err != nil || msg.Channel != room {
			t.Fatalf("frame %+v, %v; want a data message on %s", msg, err, room)
		}
		return msg.Payload
	}
	want := func() string {
		t.Helper()
		a, err := dir.Load(ctx, user, machine)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(portal.Detail(ctx, dir, a, time.Now()))
		return string(b)
	}

	f.step(ctx, false)
	if got := string(frame(client, room)); got != want() {
		t.Errorf("first frame = %s, want the GET answer %s", got, want())
	}
	list, _ := portal.List(ctx, dir, user, time.Now())
	wantList, _ := json.Marshal(list.Items)
	if got := string(frame(lister, listRoom)); got != string(wantList) {
		t.Errorf("list frame = %s, want the bare items %s", got, wantList)
	}

	f.Observe("nexara:metrics:" + portaltest.ClusterID.String())
	f.step(ctx, false)
	assertNoMessage(t, client) // rebuilt, unchanged

	m.VM.Status = "stopped"
	f.Observe("nexara:events:" + uuid.NewString()) // another cluster: not rebuilt
	f.step(ctx, false)
	assertNoMessage(t, client)
	assertNoMessage(t, lister)
	f.Observe(cluster)
	f.step(ctx, false)
	if got := string(frame(client, room)); got != want() {
		t.Errorf("after the change: %s, want %s", got, want())
	}
	drainOne(t, lister, time.Second) // the list showed the change too

	f.step(ctx, true)
	if got := string(frame(client, room)); got != want() {
		t.Errorf("the sweep sends unchanged: %s, want %s", got, want())
	}
	drainOne(t, lister, time.Second)
	f.lastTrigger.Store(0) // no message for a long while: the sweep sends nothing
	f.step(ctx, true)
	assertNoMessage(t, client)

	// A machine handed over on a cluster the list does not hold yet: its audit entry
	// rebuilds the list at once.
	other := uuid.New()
	_, m2 := dir.Add()
	m2.Row.ClusterID, m2.VM.ClusterID = other, other
	f.Observe("nexara:audit:" + other.String())
	f.step(ctx, false)
	var items []json.RawMessage
	if err := json.Unmarshal(frame(lister, listRoom), &items); err != nil || len(items) != 2 {
		t.Errorf("the list after a handover elsewhere: %d items, %v; want 2", len(items), err)
	}

	// Left and joined again between two steps: the room is new, its frame sent afresh.
	hub.Unsubscribe(client, room)
	hub.Subscribe(client, room)
	drainOne(t, client, time.Second) // subscribed
	f.step(ctx, false)
	if got := string(frame(client, room)); got != want() {
		t.Errorf("a room joined again: %s, want %s", got, want())
	}

	// The VMID now names a different guest: Load detaches. The list room leaves first,
	// so one build reads it (the fake's detach, unlike the real one, never refuses a second).
	hub.Unsubscribe(lister, listRoom)
	for _, ok := hub.Rooms()[listRoom]; ok; _, ok = hub.Rooms()[listRoom] {
	}
	m.VM.Uid = "another-guest"
	f.Observe(cluster)
	f.step(ctx, false)
	assertNoMessage(t, client)
	if len(audits.Audits) != 1 || audits.Audits[0].Action != "portal_machine_detached" {
		t.Errorf("audits = %+v, want the detach row", audits.Audits)
	}
}

// One real socket through NewServer: the portal token opens /ws/portal, subscribes are
// decided by the portal's rules, and a person's ninth socket is refused.
func TestIntegrationPortalSocket(t *testing.T) {
	t.Parallel()
	dir := &portaltest.Directory{On: true}
	machine, _ := dir.Add()
	jwtSvc := auth.NewJWTService("test-secret-key-for-testing-only", 15*time.Minute, 168*time.Hour)
	portalHub := NewPortalHub(testLogger(), 0)
	portalHub.Run()
	hub := NewHub(testLogger(), 0)
	hub.Run()
	server := newTestServer(t, hub, jwtSvc, testLogger(), ServerConfig{PortalHub: portalHub, PortalSource: dir})
	t.Cleanup(func() {
		server.Shutdown()
		hub.Stop()
		portalHub.Stop()
	})
	port := startTestServer(t, server)

	user := uuid.New()
	var extensions string // what the last handshake agreed
	dial := func() (*gorillaws.Conn, error) {
		token, _, err := jwtSvc.GeneratePortalSocketToken(user, "", "", uuid.New(), time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		dialer := *gorillaws.DefaultDialer
		dialer.Subprotocols = []string{"nexara.token", "nexara.token." + token}
		dialer.EnableCompression = true
		conn, resp, err := dialer.Dial(fmt.Sprintf("ws://127.0.0.1:%d/ws/portal", port), nil)
		if resp != nil {
			extensions = resp.Header.Get("Sec-WebSocket-Extensions")
		}
		return conn, err
	}
	conn, err := dial()
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	if !strings.Contains(extensions, "permessage-deflate") {
		t.Errorf("the portal socket did not agree to compression: Sec-WebSocket-Extensions %q", extensions)
	}
	if msg := readMsg(t, conn, 2*time.Second); msg.Type != MsgTypeWelcome {
		t.Fatalf("first message %+v, want welcome", msg)
	}
	for _, tc := range []struct{ ch, wantType, wantMessage string }{
		{PortalMachineChannel(user, machine), MsgTypeSubscribed, ""},
		{PortalMachineChannel(uuid.New(), machine), MsgTypeError, "forbidden"},
		{PortalMachineChannel(user, uuid.New()), MsgTypeError, "forbidden"},
		{"cluster:" + portaltest.ClusterID.String() + ":metrics", MsgTypeError, "invalid channel format"},
	} {
		writeMsg(t, conn, IncomingMessage{Type: MsgTypeSubscribe, Channels: []string{tc.ch}})
		msg := readMsg(t, conn, 2*time.Second)
		if msg.Type != tc.wantType || msg.Message != tc.wantMessage {
			t.Errorf("subscribe %s: %+v, want %s %q", tc.ch, msg, tc.wantType, tc.wantMessage)
		}
	}

	conns := []*gorillaws.Conn{conn}
	t.Cleanup(func() {
		for _, c := range conns {
			_ = c.Close()
		}
	})
	for len(conns) < portalSocketsPerPerson {
		c, err := dial()
		if err != nil {
			t.Fatalf("socket %d: %v", len(conns)+1, err)
		}
		readMsg(t, c, 2*time.Second) // welcome: admitted and counted
		conns = append(conns, c)
	}
	over, err := dial()
	if err != nil {
		t.Fatalf("dial over the cap: %v", err)
	}
	conns = append(conns, over)
	expectPolicyClose(t, over, "a socket over the cap")

	// A frame naming more channels than a socket may hold closes it before any lookup.
	many := make([]string, maxPortalSubscriptions+1)
	for i := range many {
		many[i] = PortalMachineChannel(user, uuid.New())
	}
	writeMsg(t, conn, IncomingMessage{Type: MsgTypeSubscribe, Channels: many})
	expectPolicyClose(t, conn, "an oversized subscribe frame")
}

// expectPolicyClose reads until the server's Close, which must be 1008.
func expectPolicyClose(t *testing.T, conn *gorillaws.Conn, what string) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		_, _, err := conn.ReadMessage()
		if err == nil {
			continue
		}
		var ce *gorillaws.CloseError
		if !errors.As(err, &ce) || ce.Code != gorillaws.ClosePolicyViolation {
			t.Errorf("%s: %v, want close %d", what, err, gorillaws.ClosePolicyViolation)
		}
		return
	}
}
