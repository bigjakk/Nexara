package collector

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"math/big"
	"net"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The observer records edits made directly in Proxmox — in its GUI, its API or
// a node's shell — that reach no audit row because they ran no task: a guest's
// options, a pool's members, a storage definition, a node's DNS. Every
// OBJECT_OBSERVE_INTERVAL it reads each cluster's objects of the kinds in
// observer_kinds.go, compares each with what it read last (cluster_object_state,
// migrations/000124: HMAC tags, never values) and files what differs in
// cluster_object_changes (000119), observed_by 'observer': the object as its
// audit rows name it, the names of the fields that differ and the window
// between the two reads. Classification (observer_explain.go) then hides every
// change that something on record explains.
//
// A reading follows three rules:
//
//   - Three outcomes. A read that worked is compared. One that failed — a
//     timeout, a 5xx, a node that is not online — changes nothing, and the
//     object is compared again from its last reading once it is read. A kind
//     this Proxmox does not have, or that the token may not read, is skipped
//     for a day. A read that comes back empty where objects were is held for
//     one pass: an empty answer is read as "every object deleted" only twice.
//   - First sight is a baseline. A kind never read whole, a node's objects
//     never read, a guest never read, or anything read last under another
//     signature — the key, the Proxmox versions, and for the few kinds whose
//     answer a privilege shapes, that privilege (observeGates) — records
//     nothing. The token's privileges are no part of any other signature: a
//     change to them is filed as a change of its own (observeTokenPrivileges),
//     and the objects are compared as ever.
//   - Bounded. One pass per cluster at a time; at most two reads in flight and
//     ten starts a second; every read with its own timeout; guests spread over
//     the interval, the least recently read first, so a pass cut short resumes
//     where it stopped.

const (
	// ObjectObserveMinInterval is the floor under OBJECT_OBSERVE_INTERVAL.
	ObjectObserveMinInterval = time.Minute
	// ObjectObserveMaxInterval is its ceiling: the explanation look-back is
	// three intervals (observedLookback), and stays bounded only if they are.
	ObjectObserveMaxInterval = time.Hour

	observeMaxInFlight = 2
	observeMinGap      = 100 * time.Millisecond // at most ten reads started a second
	observeCallTimeout = 10 * time.Second
	observeGuestShare  = 0.8 // the share of the interval the guest reads are spread over
	observeSkipFor     = 24 * time.Hour
	observeGuestBatch  = 100
	observeAbortAfter  = 5 // consecutive reads the endpoint left unanswered — refused, timed out — that end a pass
	// observeNodeSkipAfter reads in a row a node leaves unanswered — the
	// endpoint proxies /nodes/{node} to it, and a hung node times them out —
	// skip that node for the rest of the pass, so one node cannot spend the
	// pass's reads before any other node's guest is read.
	observeNodeSkipAfter = 2

	// What one reading may cost: a kind listing more objects than
	// observeMaxObjects — or a parent's objects (an IP set's entries) more than
	// that, or a kind more than observeMaxKindObjects across all its parents —
	// is past its cap, and compared by presence and one tag of each whole
	// object (apply), its changes counted in one row a pass, with a notice in
	// the cluster's History once a day (noticeOverCap). The access kinds take
	// observeMaxAccessObjects: user.cfg rarely holds a tenth of it, and a pass
	// reading that many takes about a second (tagMemo). A reading that finds
	// more changes than observeMaxChanges in one kind files each, marked as one
	// bulk change (markBulk) so a History can show a mass rewrite as one, and
	// each is explained or not like any other.
	observeMaxObjects       = 10000
	observeMaxKindObjects   = 100000
	observeMaxAccessObjects = 20000
	observeMaxChanges       = 50
	// observePastCapNamed is how many ids a pass's row past the cap names of
	// each of what came, went and changed, picked at random: its counts are
	// exact.
	observePastCapNamed = 500

	// An object read changed in this many passes running is noisy — something
	// automated writes it — and from then on is recorded at most once an hour
	// with the hour's fields together, until a pass reads it unchanged.
	observeNoisyStreak = 12
	observeNoisyEvery  = time.Hour

	// A node with no version ever read for this many passes is filed in its
	// cluster's History once (noticeUnreadNodes).
	observeUnreadNodePasses = 12

	// observeUnsettled is the signature a guest still being made is stored
	// under: no reading has it, so the next is a baseline.
	observeUnsettled = "unsettled"

	// observeWholeField is the field name an object's whole tag is made under,
	// which no field of Proxmox's has.
	observeWholeField = "\x00whole"

	// observedClusterType is the type a change of the cluster as a whole is
	// filed under, cluster / <cluster id>: the token's privileges moved, a
	// kind that could not be compared. Its History reads it under view:cluster.
	observedClusterType = "cluster"

	// observedNoticesMark is the mark (cluster_object_baselines) the notices'
	// gates are kept in, as node_versions keeps the nodes' versions, so that a
	// restart files none of them again.
	observedNoticesMark = "observer_notices"

	// observeStateVersion is in every signature: a release that stores a field
	// another way (a member list kept as ids, not one tag) re-baselines once,
	// rather than reading the new form against the old as a change.
	observeStateVersion = "2"
)

// ObserverClient is the one Proxmox read the observer makes; *proxmox.Client
// has it.
type ObserverClient interface {
	ObserveRead(ctx context.Context, target proxmox.ObserveTarget) (json.RawMessage, error)
}

// ObserverClients returns a cluster's client: the shared client cache, in
// production, which also routes around an unreachable api_url.
type ObserverClients func(ctx context.Context, cluster db.Cluster) (ObserverClient, error)

// CachedObserverClients reads through the shared client cache: the clients
// every collector loop reuses, which route around an api_url node that is down.
func CachedObserverClients(cache *proxmox.ClientCache) ObserverClients {
	return func(ctx context.Context, cluster db.Cluster) (ObserverClient, error) {
		if cache == nil {
			return nil, errors.New("no Proxmox client cache")
		}
		return cache.Get(ctx, cluster.ID)
	}
}

// ObserverQueries is the observer's slice of the database.
type ObserverQueries interface {
	ListActiveClusters(ctx context.Context) ([]db.Cluster, error)
	ListNodesByCluster(ctx context.Context, clusterID uuid.UUID) ([]db.Node, error)
	ListVMsByCluster(ctx context.Context, clusterID uuid.UUID) ([]db.Vm, error)
	ListClusterObjectState(ctx context.Context, clusterID uuid.UUID) ([]db.ListClusterObjectStateRow, error)
	ListClusterObjectBaselines(ctx context.Context, clusterID uuid.UUID) ([]db.ListClusterObjectBaselinesRow, error)
	ListClusterObjectPresence(ctx context.Context, clusterID uuid.UUID) ([]db.ListClusterObjectPresenceRow, error)
	RecordObservedObjects(ctx context.Context, arg db.RecordObservedObjectsParams) error
	MarkObservedBulk(ctx context.Context, arg db.MarkObservedBulkParams) error
	DeleteClusterObjectState(ctx context.Context, arg db.DeleteClusterObjectStateParams) error
	ShowUnclassifiedObservedChanges(ctx context.Context, before time.Time) (int64, error)
}

// Observer is the loop's state between passes: what is skipped, what is held,
// which objects are noisy. What it read is in the database.
type Observer struct {
	queries    ObserverQueries
	clients    ObserverClients
	tags       *observeTagger
	interval   time.Duration
	logger     *slog.Logger
	gap        time.Duration // the least time between two reads' starts; tests zero it
	spread     bool          // whether guest reads are spaced over the interval; tests turn it off
	maxObjects int           // observeMaxObjects; tests lower it
	maxKind    int           // observeMaxKindObjects; tests lower it
	maxAccess  int           // observeMaxAccessObjects; tests lower it

	inflight sync.Map       // cluster ID -> struct{}{} while its pass runs
	passes   sync.WaitGroup // the passes running

	mu      sync.Mutex
	skips   map[string]time.Time    // skip key -> until when it is not read
	held    map[string]bool         // hold key -> an empty reading has been held once
	noisy   map[string]*noisyObject // object key -> how it has been changing
	lastSig map[uuid.UUID]string    // the cluster signature a cluster's last pass saw
	unread  map[string]int          // "cluster/node" -> passes in a row with no version ever read
	hung    map[string]bool         // "cluster/node" -> it stopped answering a pass, and has not answered since
	haMove  map[uuid.UUID]int       // passes left in which an HA group migration is Proxmox's (observeHA)
	// presence is, per cluster, what it holds of the objects it compares past
	// a cap (kind -> object -> presenceEntry): read once a process
	// (cluster_object_presence) and kept between passes, as it moves only when
	// an object does. A write that failed drops a cluster's, to be read again.
	presence map[uuid.UUID]map[string]map[string]presenceEntry
	// memo is, per cluster, the tags its last pass made, by object (tagMemo).
	memo map[uuid.UUID]map[string]tagMemo
}

// tagMemo is one object's tags as a pass made them, by kind/id, with the digest
// of the reading they were made of: an object read as it was then takes them
// rather than an HMAC of each field again (tagObject, wholeTag), which at the
// access kinds' cap is most of a pass. Held in memory only, for the objects the
// last pass tagged; the digest is never stored, so a reading cannot be tested
// against it from a dump.
type tagMemo struct {
	digest [sha256.Size]byte
	tags   *objectTags
	whole  string
}

// presenceEntry is what is held of an object past a cap: one tag of it whole,
// and the signature it was read under.
type presenceEntry struct {
	Tag       string `json:"tag"`
	Node      string `json:"node"`
	Signature string `json:"signature"`
}

// NewObserver builds the observer. It refuses an encryption key crypto.Tag
// refuses: without one there is nothing to make the tags with.
func NewObserver(queries ObserverQueries, encryptionKey string, clients ObserverClients, interval time.Duration, logger *slog.Logger) (*Observer, error) {
	tags, err := newObserveTagger(encryptionKey)
	if err != nil {
		return nil, err
	}
	if interval > ObjectObserveMaxInterval {
		logger.Warn("OBJECT_OBSERVE_INTERVAL is longer than an hour; observing every hour",
			"configured", interval)
		interval = ObjectObserveMaxInterval
	}
	return &Observer{
		queries:    queries,
		clients:    clients,
		tags:       tags,
		interval:   max(interval, ObjectObserveMinInterval),
		logger:     logger,
		gap:        observeMinGap,
		spread:     true,
		maxObjects: observeMaxObjects,
		maxKind:    observeMaxKindObjects,
		maxAccess:  observeMaxAccessObjects,
		presence:   map[uuid.UUID]map[string]map[string]presenceEntry{},
		memo:       map[uuid.UUID]map[string]tagMemo{},
		skips:      map[string]time.Time{},
		held:       map[string]bool{},
		noisy:      map[string]*noisyObject{},
		lastSig:    map[uuid.UUID]string{},
		unread:     map[string]int{},
		hung:       map[string]bool{},
		haMove:     map[uuid.UUID]int{},
	}, nil
}

// Interval is the cadence the loop should tick at, the floor and ceiling applied.
func (o *Observer) Interval() time.Duration { return o.interval }

// ObserveAll starts a pass for every active cluster whose previous pass has
// finished, and returns: one cluster's long guest walk never holds up another's
// pass, and a tick that finds a pass still running for a cluster skips that
// cluster rather than queueing a second pass.
func (o *Observer) ObserveAll(ctx context.Context) {
	clusters, err := o.queries.ListActiveClusters(ctx)
	if err != nil {
		o.logger.Warn("object observer: failed to list active clusters", "error", err)
		return
	}
	o.forgetQuietObjects(time.Now())
	o.forgetInactivePresence(clusters)
	showUnclassified(ctx, o.queries, o.logger)
	for _, cluster := range clusters {
		if _, busy := o.inflight.LoadOrStore(cluster.ID, struct{}{}); busy {
			continue
		}
		o.passes.Add(1)
		go func(cluster db.Cluster) {
			defer o.passes.Done()
			defer o.inflight.Delete(cluster.ID)
			defer func() {
				if r := recover(); r != nil {
					o.logger.Error("object observer pass panicked", "cluster_id", cluster.ID, "panic", r)
				}
			}()
			o.observeCluster(ctx, cluster)
		}(cluster)
	}
}

// Wait returns once every pass started so far has finished.
func (o *Observer) Wait() { o.passes.Wait() }

// observePass is one cluster's pass.
type observePass struct {
	o        *Observer
	cluster  db.Cluster
	client   ObserverClient
	lim      *observeLimiter
	sysAudit bool              // the token holds Sys.Audit on "/"
	privFP   string            // the token's privileges on "/", condensed
	privs    map[string]string // the token's privileges on "/": privilege -> propagate

	state     map[string]map[string]storedObject // kind -> object id -> stored reading
	baselines map[string]storedBaseline          // kind -> its mark
	notices   map[string]noticeGate              // notice key -> its gate (observedNoticesMark)
	// noticesStale: a write failed, or lost its reply and may have written
	// its gates, so notices may not be what is stored (noticesFresh).
	noticesStale bool
	// pastCap is what this pass read whole that its kind held past the cap,
	// "<kind>/<id>" -> when the kind went over: a parent's own objects, read
	// for the first time, appeared with it, while it could not be seen.
	pastCap map[string]time.Time
	// presence is the cluster's, the observer's own (Observer.presence).
	presence map[string]map[string]presenceEntry
	// versions condenses the Proxmox VE versions the cluster's nodes run, which
	// a cluster's kind's mark keeps beside its signature (markVersions), and
	// upgraded names the nodes whose version or kernel moved since the last
	// pass: what moves across either is filed during_upgrade (apply).
	versions string
	upgraded map[string]bool

	calls     atomic.Int64
	changes   atomic.Int64
	connFails atomic.Int64
	aborted   atomic.Bool

	nodeMu    sync.Mutex
	nodeFails map[string]int // node -> reads in a row it left unanswered this pass

	// memo is the tags the cluster's last pass made, and nextMemo this pass's,
	// which the next takes (tagMemo).
	memoMu         sync.Mutex
	memo, nextMemo map[string]tagMemo
}

type storedObject struct {
	tags      objectTags
	node      string
	signature string
	lastSeen  time.Time
}

type storedBaseline struct {
	signature string
	lastRead  time.Time
}

func (o *Observer) observeCluster(ctx context.Context, cluster db.Cluster) {
	started := time.Now()
	nodes, err := o.queries.ListNodesByCluster(ctx, cluster.ID)
	if err != nil {
		o.logger.Debug("object observer: list nodes", "cluster_id", cluster.ID, "error", err)
		return
	}
	var online []db.Node
	for _, n := range nodes {
		if n.Status == "online" {
			online = append(online, n)
		}
	}
	if len(online) == 0 {
		// Unreachable as far as the metrics pass knows: it reports that, and
		// every read here would only time out.
		return
	}
	client, err := o.clients(ctx, cluster)
	if err != nil {
		o.logger.Debug("object observer: build client", "cluster_id", cluster.ID, "error", err)
		return
	}
	p := &observePass{o: o, cluster: cluster, client: client, lim: newObserveLimiter(observeMaxInFlight)}
	if !p.probe(ctx) {
		return
	}
	if err := p.load(ctx); err != nil {
		o.logger.Debug("object observer: load state", "cluster_id", cluster.ID, "error", err)
		return
	}
	o.mu.Lock()
	p.memo, p.nextMemo = o.memo[cluster.ID], map[string]tagMemo{}
	o.mu.Unlock()
	defer func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		if o.memo == nil {
			o.memo = map[uuid.UUID]map[string]tagMemo{}
		}
		o.memo[cluster.ID] = p.nextMemo
	}()

	p.forgetDepartedNodes(ctx, nodes)
	versions, unread, upgraded := p.nodeVersions(ctx, nodes)
	p.versions, p.upgraded = observeSignature(versions), upgraded
	p.observeTokenPrivileges(ctx, len(upgraded) > 0)
	p.noticeUnreadNodes(ctx, nodes, unread)
	// The Proxmox versions are no part of a signature: a tag taken before an
	// upgrade compares with one taken after, and what moved is filed, marked
	// (apply). An upgrade can bring a kind skipped as unsupported, and a new
	// privilege one skipped as refused, so the skips go when either moves.
	clusterSig := observeSignature("cluster", o.tags.keyID, observeStateVersion)
	o.noticeSignature(cluster.ID, observeSignature(clusterSig, versions, p.privFP))
	p.observeHA(ctx, clusterSig)
	for _, k := range observeClusterKinds {
		p.observeClusterKind(ctx, k, clusterSig)
	}
	nodeSig := observeSignature("node", o.tags.keyID, observeStateVersion)
	for _, n := range online {
		if n.PveVersion == "" || n.KernelVersion == "" {
			continue // the inventory has not read this node since it came back
		}
		for _, k := range observeNodeKinds {
			p.observeNodeKind(ctx, k, n, nodeSig)
		}
	}
	p.observeGuests(ctx, online, observeSignature("guest", o.tags.keyID, observeStateVersion))

	o.logger.Debug("object observer pass",
		"cluster_id", cluster.ID,
		"calls", p.calls.Load(),
		"changes", p.changes.Load(),
		"aborted", p.aborted.Load(),
		"elapsed", time.Since(started).Round(time.Millisecond))
}

// probe reads the token's own privileges on "/". It is the pass's check that
// the cluster answers and the token is accepted — a pass that cannot read it
// reads nothing — and what the signature and the Sys.Audit gate come from.
func (p *observePass) probe(ctx context.Context) bool {
	raw, out := p.read(ctx, proxmox.ObservePermissionsRoot(), p.o.gap)
	if out != readOK {
		return false
	}
	var perms map[string]map[string]json.RawMessage
	if err := json.Unmarshal(raw, &perms); err != nil {
		return false
	}
	root := perms["/"]
	privs := make([]string, 0, len(root))
	p.privs = make(map[string]string, len(root))
	for priv, propagate := range root {
		v, _ := canonicalValue(propagate)
		privs = append(privs, priv+"="+v)
		p.privs[priv] = v
	}
	slices.Sort(privs)
	_, p.sysAudit = root["Sys.Audit"]
	p.privFP = observeSignature(privs...)
	return true
}

// observeGates names, for the kinds whose answer a privilege on "/" shapes
// rather than merely allows, that privilege: the ACME plugins are read only
// with Sys.Modify (pve-manager API2/ACMEPlugin.pm), and a container's env is
// returned only with VM.Config.Options (pve-container LXC.pm
// delete_read_restricted_options). Such a kind's signature carries the
// privilege, so its coming or going re-baselines that kind alone. A privilege
// granted below "/" is not seen here; that is a known edge.
var observeGates = map[string][]string{
	"acme_plugin": {"Sys.Modify"},
	"container":   {"VM.Config.Options"},
}

// kindSig is sig for one kind: with how the kind's fields are read
// (observeKindSchemas), and the privileges that gate it.
func (p *observePass) kindSig(kind, sig string) string {
	parts := make([]string, 0, 2+len(observeGates[kind]))
	parts = append(parts, sig, observeKindSchemas[kind])
	for _, priv := range observeGates[kind] {
		v, ok := p.privs[priv]
		if !ok {
			v = "-"
		}
		parts = append(parts, priv+"="+v)
	}
	return observeSignature(parts...)
}

// observeTokenPrivileges files a change when the cluster token's privileges on
// "/" are not what they were the pass before, and warns: a privilege granted or
// taken away changes what Proxmox shows the observer — a filtered list gains or
// loses objects — so the History says when that happened, under the cluster.
// The first reading is a baseline. The mark is kept with the kinds'
// (cluster_object_baselines), so a restart does not take a fresh one. A change
// in a pass whose node versions moved says so (detail.during_upgrade): an
// upgrade can bring privileges with it, and that is still a change to show.
func (p *observePass) observeTokenPrivileges(ctx context.Context, upgraded bool) {
	const kind = "token_privileges"
	mark, known := p.baselines[kind]
	if known && mark.signature == p.privFP {
		return
	}
	var batch recordBatch
	if known && mark.signature != "" {
		p.o.logger.Warn("object observer: the cluster token's privileges on / changed; objects a filtered list shows may come and go",
			"cluster_id", p.cluster.ID)
		row := noticeRow(observedClusterType, p.cluster.ID.String(), kind, []string{kind})
		if upgraded {
			row.Detail["during_upgrade"] = true
		}
		batch.record([]observedChangeRow{row})
	}
	readAt := time.Now()
	if p.write(ctx, kind, batch, readAt, p.privFP) {
		p.baselines[kind] = storedBaseline{signature: p.privFP, lastRead: readAt}
	}
}

// load reads what the cluster's objects were last read as.
func (p *observePass) load(ctx context.Context) error {
	rows, err := p.o.queries.ListClusterObjectState(ctx, p.cluster.ID)
	if err != nil {
		return err
	}
	p.state = map[string]map[string]storedObject{}
	for _, r := range rows {
		tags, err := parseObjectTags(r.Fields)
		if err != nil {
			continue // unreadable: the object is read again as a first sight
		}
		if p.state[r.Kind] == nil {
			p.state[r.Kind] = map[string]storedObject{}
		}
		p.state[r.Kind][r.ObjectID] = storedObject{tags: tags, node: r.Node, signature: r.Signature, lastSeen: r.LastSeenAt}
	}
	marks, err := p.o.queries.ListClusterObjectBaselines(ctx, p.cluster.ID)
	if err != nil {
		return err
	}
	p.baselines = map[string]storedBaseline{}
	for _, m := range marks {
		p.baselines[m.ResourceType] = storedBaseline{signature: m.Signature, lastRead: m.LastReadAt}
	}
	p.notices = map[string]noticeGate{}
	_ = json.Unmarshal([]byte(p.baselines[observedNoticesMark].signature), &p.notices)
	p.presence, err = p.o.presenceOf(ctx, p.cluster.ID)
	return err
}

// presenceOf is a cluster's presence, read from the database the first time a
// process (or a failed write) needs it.
func (o *Observer) presenceOf(ctx context.Context, cluster uuid.UUID) (map[string]map[string]presenceEntry, error) {
	o.mu.Lock()
	held, ok := o.presence[cluster]
	o.mu.Unlock()
	if ok {
		return held, nil
	}
	rows, err := o.queries.ListClusterObjectPresence(ctx, cluster)
	if err != nil {
		return nil, err
	}
	held = map[string]map[string]presenceEntry{}
	for _, r := range rows {
		if held[r.Kind] == nil {
			held[r.Kind] = map[string]presenceEntry{}
		}
		held[r.Kind][r.ObjectID] = presenceEntry{Tag: r.Tag, Node: r.Node, Signature: r.Signature}
	}
	o.mu.Lock()
	o.presence[cluster] = held
	o.mu.Unlock()
	return held, nil
}

// forgetPresence drops a cluster's presence after a write that failed: what
// the database holds is read again next pass.
func (o *Observer) forgetPresence(cluster uuid.UUID) {
	o.mu.Lock()
	delete(o.presence, cluster)
	o.mu.Unlock()
}

// forgetInactivePresence drops the presence of the clusters no longer active,
// read again should one be again.
func (o *Observer) forgetInactivePresence(active []db.Cluster) {
	keep := make(map[uuid.UUID]bool, len(active))
	for _, c := range active {
		keep[c.ID] = true
	}
	o.mu.Lock()
	maps.DeleteFunc(o.presence, func(id uuid.UUID, _ map[string]map[string]presenceEntry) bool { return !keep[id] })
	o.mu.Unlock()
}

func (p *observePass) observeClusterKind(ctx context.Context, k observeKind, sig string) {
	key := p.skipKey(k.kind, "")
	if p.o.skipped(key) {
		return
	}
	if k.sysAudit && !p.sysAudit {
		p.o.skip(key, "the cluster's token lacks Sys.Audit on /, and Proxmox answers this read in part without it")
		return
	}
	readAt := time.Now()
	readings, out := k.read(ctx, p)
	if !p.settle(key, out) {
		return
	}
	for _, rd := range readings {
		p.apply(ctx, rd, "", sig, readAt, time.Now())
	}
}

func (p *observePass) observeNodeKind(ctx context.Context, k observeNodeKind, node db.Node, sig string) {
	key := p.skipKey(k.kind, node.Name)
	if p.o.skipped(key) {
		return
	}
	readAt := time.Now()
	readings, out := k.read(ctx, p, node)
	if !p.settle(key, out) {
		return
	}
	for _, rd := range readings {
		p.apply(ctx, rd, node.Name, sig, readAt, time.Now())
	}
}

// settle acts on a read's outcome: true when there is a reading to compare.
func (p *observePass) settle(key string, out readOutcome) bool {
	switch out {
	case readOK:
		return true
	case readUnsupported:
		p.o.skip(key, "this Proxmox VE has no such objects")
	case readForbidden:
		p.o.skip(key, "the cluster's token may not read them")
	}
	return false
}

func (p *observePass) skipKey(kind, node string) string {
	return p.cluster.ID.String() + "/" + kind + "/" + node
}

// capScope is what the cap counts on its own: a reading, or for a kind of a
// parent's objects one parent's objects in it (kindReading.parentOf).
type capScope struct {
	parent  string
	key     string // its notice gate: too_many_objects/<kind>/<node>[/<parent>]
	listed  int
	cap     int       // what listed is held to
	over    bool      // past its cap in this reading
	wasOver bool      // past it before this reading (its gate)
	since   time.Time // the kind's last reading before it went over; zero for none
	// byKind: a parent's objects under their own cap, counted as one of a
	// kind past maxKind, whose own notice says so; the parent files none.
	byKind bool
	// Compared by presence (byPresence): the objects read, and of what is held
	// the ids that came, went and changed.
	current                 []observedObject
	added, removed, changed []string
	heldUnread              bool // one it holds, by presence or field by field, unread this reading
}

// byPresence says the scope is compared by presence and whole tags: past its
// cap, or coming back under it.
func (s *capScope) byPresence() bool { return s.over || s.wasOver }

// apply compares one reading with what is stored and writes the outcome: a
// node's reading (node set) covers that node's stored objects of the kind, a
// cluster's reading all of them.
//
// A scope past its cap (capScopes) is compared by presence and one tag of each
// object whole (comparePresence): what came, went and changed is counted in one
// row a pass, and an object is written only when it appears, changes or goes.
// What was held field by field keeps its rows: the pass that crosses the cap
// compares it so one last time, and the pass back under compares every object
// with those rows and names what changed, came or went since the last reading
// under the cap (while_over_cap), the scope being small enough again to name
// each.
func (p *observePass) apply(ctx context.Context, rd kindReading, node, sig string, readAt, doneAt time.Time) {
	if !p.noticesFresh(ctx) {
		return
	}
	sig = p.kindSig(rd.kind, sig)
	prev := map[string]storedObject{}
	for id, s := range p.state[rd.kind] {
		if node == "" || s.node == node {
			prev[id] = s
		}
	}
	held := map[string]presenceEntry{}
	for id, e := range p.presence[rd.kind] {
		if node == "" || e.Node == node {
			held[id] = e
		}
	}

	if !p.o.passEmpty(p.skipKey(rd.kind, node), len(rd.objects) == 0 && len(rd.unread) == 0 && len(prev)+len(held) > 0) {
		return
	}

	// Whether an object new to this reading was created, or is part of a
	// baseline: a cluster's kind was read whole under this signature before; a
	// node's objects were read under it before. whole is the last reading of
	// it under any signature: a scope with none takes its first reading past
	// the cap as its baseline.
	var (
		baselined         bool
		addedSince, whole time.Time
	)
	var upgrading bool // read last under other Proxmox versions (markVersions, upgraded)
	if node == "" {
		mark, read := p.baselines[rd.kind]
		base, versions := markVersions(mark.signature)
		baselined, addedSince = base == sig, mark.lastRead
		upgrading = baselined && versions != p.versions
		if read {
			whole = mark.lastRead
		}
	} else {
		upgrading = p.upgraded[node]
		for _, s := range prev {
			whole = maxTime(whole, s.lastSeen)
			if s.signature == sig {
				baselined, addedSince = true, maxTime(addedSince, s.lastSeen)
			}
		}
		if len(held) > 0 && whole.IsZero() {
			whole = readAt // held past the cap: read before
		}
	}
	scopes, gone := p.capScopes(rd, node, whole)
	scopeOf := func(id string) *capScope {
		if rd.parentOf == nil {
			return scopes[""]
		}
		return scopes[rd.parentOf(id)]
	}

	var (
		batch     recordBatch
		unchanged []string // read as stored, field by field
	)
	// Whether every object read is past its cap: none is compared field by
	// field this pass, so none reads the mark's time.
	allOver := len(rd.objects) > 0
	seen := make(map[string]bool, len(rd.objects))
	for _, obj := range rd.objects {
		if seen[obj.id] {
			// A listing that names one object twice (a config edited by hand)
			// is compared on its first: one statement may not write a row twice.
			continue
		}
		s := scopeOf(obj.id)
		old, existed := prev[obj.id]
		allOver = allOver && s.over
		if s.byPresence() {
			s.current = append(s.current, obj)
		}
		if s.over {
			seen[obj.id] = true
			// Held field by field, an object keeps its rows past the cap. Only
			// the pass that crosses compares it with them: its last row of its
			// own until the pass back under.
			if !existed || obj.shallow || s.wasOver {
				continue
			}
		}
		tags, err := p.tagObject(rd.kind, obj)
		if err != nil {
			if rd.unread == nil {
				rd.unread = map[string]bool{}
			}
			rd.unread[obj.id] = true
			continue
		}
		seen[obj.id] = true
		if s.over {
			d := diffTags(old.tags, tags)
			if len(d.fields) > 0 || old.signature != sig {
				batch.save(obj, tags, sig, readAt) // its rows as the cap found it
			}
			if old.signature == sig && len(d.fields) > 0 && !allIn(d.fields, rd.quiet) {
				batch.record(p.o.pace(p.objectKey(rd.kind, obj.id), changeRow(obj, "changed", d, p.lastSeen(rd.kind, node, old), doneAt), doneAt))
			}
			continue
		}
		// Back under the cap, what moved is compared with the rows kept since
		// the last reading under it.
		seenAt := p.lastSeen(rd.kind, node, old)
		if s.wasOver {
			seenAt = maxTime(old.lastSeen, s.since)
		}
		switch {
		case !existed:
			batch.save(obj, tags, sig, readAt)
			// One of a parent read whole for the first time since its kind was
			// past the cap appeared while it could not be seen; one of a scope
			// back under it, since the scope went over.
			since, pastCap := addedSince, s.wasOver
			if pastCap {
				since = s.since
			}
			if rd.parentOf != nil {
				if parentSince, ok := p.pastCapSince(rd.parentKind, rd.parentOf(obj.id)); ok && (!pastCap || parentSince.Before(since)) {
					since, pastCap = parentSince, true
				}
			}
			if obj.hardware || (pastCap && since.IsZero()) || (!pastCap && !baselined) {
				break
			}
			row := changeRow(obj, "added", tagDiff{joined: allMembers(tags.members)}, since, doneAt)
			if pastCap {
				row.Detail["while_over_cap"] = true
			}
			batch.record(p.o.pace(p.objectKey(rd.kind, obj.id), row, doneAt))
		case old.signature != sig:
			batch.save(obj, tags, sig, readAt)
		default:
			d := diffTags(old.tags, tags)
			if len(d.fields) == 0 {
				unchanged = append(unchanged, obj.id)
				batch.record(p.o.quiet(p.objectKey(rd.kind, obj.id)))
				continue
			}
			batch.save(obj, tags, sig, readAt)
			if !allIn(d.fields, rd.quiet) {
				row := changeRow(obj, "changed", d, seenAt, doneAt)
				if s.wasOver {
					row.Detail["while_over_cap"] = true
				}
				batch.record(p.o.pace(p.objectKey(rd.kind, obj.id), row, doneAt))
			}
		}
	}
	var children map[string]int // childrenOf, once a parent goes
	for id, old := range prev {
		s := scopeOf(id)
		if rd.unread[id] && s != nil {
			s.heldUnread = true
		}
		if seen[id] || rd.unread[id] {
			continue
		}
		// Past the cap, what is kept field by field stays as the crossing
		// left it: presence counts it gone, and the pass back under names it.
		if s != nil && s.over && s.wasOver && !rd.forget[id] {
			continue
		}
		batch.removed = append(batch.removed, id)
		if rd.forget[id] {
			continue
		}
		flushed := p.o.quiet(p.objectKey(rd.kind, id))
		batch.record(flushed)
		seenAt := p.lastSeen(rd.kind, node, old)
		if s != nil && s.wasOver {
			seenAt = maxTime(old.lastSeen, s.since)
		}
		if old.signature == sig && !p.wasHardware(rd.kind, id, old) {
			obj := removedObject(rd.kind, id, old.node)
			row := changeRow(obj, "removed", tagDiff{left: allMembers(old.tags.members)}, seenAt, doneAt)
			if s != nil && s.wasOver {
				row.Detail["while_over_cap"] = true
			}
			if rd.childKind != "" {
				if children == nil {
					children = p.childrenOf(rd)
				}
				if n := children[id]; n > 0 {
					row.Detail["children"] = n
				}
			}
			batch.record([]observedChangeRow{row})
		}
	}

	// What is held by presence: compared per scope, and a parent gone takes
	// its objects with it, silently (its own removal says how many).
	heldIn := map[string][]string{}
	for id := range held {
		switch k := ""; {
		case rd.forget[id]:
			batch.presenceRemoved = append(batch.presenceRemoved, id)
		case rd.unread[id]:
			if s := scopeOf(id); s != nil {
				s.heldUnread = true
			}
		default:
			if rd.parentOf != nil {
				k = rd.parentOf(id)
			}
			heldIn[k] = append(heldIn[k], id)
		}
	}
	var notices []observedChangeRow
	gates := map[string]*noticeGate{}
	for k := range gone {
		gates[k] = nil
	}
	for _, key := range slices.Sorted(maps.Keys(scopes)) {
		s := scopes[key]
		if !s.byPresence() {
			continue
		}
		p.comparePresence(&batch, rd, s, held, heldIn[key], prev, sig)
		if row, ok := p.pastCapRow(rd.kind, node, s); ok {
			notices = append(notices, row)
		}
		switch gate, given := p.notices[s.key]; {
		case s.byKind:
			if !given {
				gates[s.key] = &noticeGate{Since: s.since} // over, and never noticed on its own
			}
		case s.over && (!given || time.Since(gate.Given) >= observeSkipFor):
			notices = append(notices, p.noticeOverCap(rd.kind, node, s))
			gates[s.key] = &noticeGate{Since: s.since, Given: time.Now()}
		case !s.over:
			if !gate.Given.IsZero() {
				notices = append(notices, p.noticeBackUnderCap(rd.kind, node, s))
			}
			gates[s.key] = nil
			if s.heldUnread {
				// Back under with one it holds unread: the gate stays, without
				// its notice, until the one is compared too.
				gates[s.key] = &noticeGate{Since: s.since}
			}
		}
	}

	// A cluster's kind read whole moves its mark, and the mark's time is when
	// each object read as stored was last seen (lastSeen), so none is touched
	// one by one; a node's reading, or one that left an object unread, touches
	// each. A kind whose every object read is past its cap writes nothing for a
	// reading that moved nothing, its mark included: none reads that time (the
	// rows kept past the cap are compared back under from the crossing).
	mark := ""
	if node == "" && len(rd.unread) == 0 {
		mark = sig + "/" + p.versions
	} else {
		batch.touched = unchanged
	}
	if allOver && batch.empty() && len(notices) == 0 && len(gates) == 0 && p.baselines[rd.kind].signature == mark {
		mark = ""
	}
	if upgrading {
		for _, r := range batch.changes {
			r.Detail["during_upgrade"] = true
		}
		for _, r := range notices {
			if r.Detail["notice"] == "changed_past_cap" {
				r.Detail["during_upgrade"] = true
			}
		}
	}
	p.markBulk(rd.kind, batch.changes, uuid.NewString(), upgrading)
	batch.record(notices)
	next := p.notices
	if len(gates) > 0 {
		next = maps.Clone(p.notices)
		if next == nil {
			next = map[string]noticeGate{}
		}
		for k, g := range gates {
			if g == nil {
				delete(next, k)
			} else {
				next[k] = *g
			}
		}
		encoded, err := json.Marshal(next)
		if err != nil {
			return
		}
		batch.notices = string(encoded)
	}
	if !p.write(ctx, rd.kind, batch, readAt, mark) {
		return
	}
	p.notices = next
	if mark != "" {
		p.baselines[rd.kind] = storedBaseline{signature: mark, lastRead: readAt}
	}
}

// lastSeen is when an object was last read as it is stored: its own time or,
// for a cluster's kind, the kind's last reading whole if later, which read it
// unchanged without touching it (apply).
func (p *observePass) lastSeen(kind, node string, old storedObject) time.Time {
	if node != "" {
		return old.lastSeen
	}
	return maxTime(old.lastSeen, p.baselines[kind].lastRead)
}

// comparePresence compares a scope's objects with what is held of them, one tag
// each whole: an id not held came (unless this reading is the scope's first,
// its baseline), one held and not read went, a tag that moved changed. Past the
// cap what came or changed is written to presence, what went taken out. Held
// field by field too, an object is counted only from the pass after the one
// that crosses, which compared it on its own. Back under, presence goes: apply
// compares each object with its rows and names what moved, and what is counted
// is only what went that it holds no rows of.
func (p *observePass) comparePresence(batch *recordBatch, rd kindReading, s *capScope, held map[string]presenceEntry, heldIDs []string, prev map[string]storedObject, sig string) {
	baseline := s.over && !s.wasOver && s.since.IsZero()
	read := make(map[string]bool, len(s.current))
	for _, obj := range s.current {
		read[obj.id] = true
		if !s.over {
			p.notePastCap(rd.kind, obj.id, s.since)
			continue
		}
		tag, err := p.wholeTag(rd.kind, obj)
		if err != nil {
			continue
		}
		e, isHeld := held[obj.id]
		_, fieldByField := prev[obj.id]
		write := true
		switch {
		case fieldByField && !s.wasOver:
			// The pass that crosses compared it field by field.
		case !isHeld:
			if !baseline && !obj.hardware {
				s.added = append(s.added, obj.id)
			}
		case e.Signature != sig:
			// Read under another signature: its new tag, and no count.
		case e.Tag != tag:
			s.changed = append(s.changed, obj.id)
		default:
			write = false
		}
		if write {
			batch.presence = append(batch.presence, observedPresenceRow{ObjectID: obj.id, Node: obj.node, Tag: tag, Signature: sig})
		}
	}
	for _, id := range heldIDs {
		if !read[id] {
			if _, kept := prev[id]; s.over || !kept {
				s.removed = append(s.removed, id)
			}
		}
		if !read[id] || !s.over {
			batch.presenceRemoved = append(batch.presenceRemoved, id)
		}
	}
}

// pastCapRow is a scope's one row a pass past the cap: what came, went and
// changed, counted exactly, and of each at most observePastCapNamed ids, picked
// at random so no flood can choose which are named. It is a notice: never
// explained, it names no field and no member. None when nothing moved.
func (p *observePass) pastCapRow(kind, node string, s *capScope) (observedChangeRow, bool) {
	if len(s.added)+len(s.removed)+len(s.changed) == 0 {
		return observedChangeRow{}, false
	}
	row := p.kindNotice(kind, node, s, "changed_past_cap")
	row.Detail["while_over_cap"] = true
	for name, ids := range map[string][]string{"added": s.added, "removed": s.removed, "changed": s.changed} {
		row.Detail[name] = len(ids)
		row.Detail[name+"_ids"] = sampleIDs(ids, observePastCapNamed)
	}
	return row, true
}

// sampleIDs is at most n of ids, picked at random, sorted.
func sampleIDs(ids []string, n int) []string {
	out := slices.Clone(ids)
	if len(out) > n {
		// The first n of a shuffle, drawn from crypto/rand: what a flood
		// names cannot be steered.
		for i := range n {
			j, err := rand.Int(rand.Reader, big.NewInt(int64(len(out)-i)))
			if err != nil {
				break
			}
			k := i + int(j.Int64())
			out[i], out[k] = out[k], out[i]
		}
		out = out[:n]
	}
	slices.Sort(out)
	return out
}

// wholeTag is one tag of an object whole: of everything read of it, its fields,
// lists and members; of one read shallow (past the cap, by what its listing
// says of it alone), of that. A kept object is never read shallow, nor one
// read shallow kept, while its scope is past the cap.
func (p *observePass) wholeTag(kind string, obj observedObject) (string, error) {
	key, digest := kind+"/"+obj.id, readingDigest(obj)
	if m, ok := p.remembered(key, digest); ok && m.whole != "" {
		return m.whole, nil
	}
	content := map[string]any{"fields": obj.fields, "lists": obj.lists, "members": obj.members}
	if obj.shallow {
		content = map[string]any{"listing": obj.fields}
	}
	b, err := json.Marshal(content)
	if err != nil {
		return "", err
	}
	whole, err := p.o.tags.tag(p.cluster.ID, kind, obj.id, observeWholeField, string(b))
	if err == nil {
		p.remember(key, digest, func(m *tagMemo) { m.whole = whole })
	}
	return whole, err
}

// childrenOf is how many objects each parent of rd's kind holds, field by
// field or by presence: a parent gone takes its own with it, and its removal
// says how many rather than filing each.
func (p *observePass) childrenOf(rd kindReading) map[string]int {
	out := map[string]int{}
	for _, id := range p.heldIDs(rd.childKind) {
		out[rd.childParentOf(id)]++
	}
	return out
}

// accessKinds are user.cfg's: its users, groups, tokens and roles, and the ACL.
var accessKinds = []string{"pve_acl", "pve_user", "pve_group", "pve_token", "pve_role"}

// capFor is a kind's cap: the access kinds' is what user.cfg holds in practice.
func (p *observePass) capFor(kind string) int {
	if slices.Contains(accessKinds, kind) {
		return p.o.maxAccess
	}
	return p.o.maxObjects
}

// capScopes is what the cap counts in a reading, each with its gate: the
// reading as a whole or, for a kind of a parent's objects, each parent whose
// objects it read (kindReading.parents) on its own, so one IP set past the cap
// leaves every other set's entries compared field by field — unless the kind is
// past maxKind across all its parents, which puts every parent with objects past
// it (byKind) and is the kind's own scope's notice: that scope holds none of the
// objects. whole is the kind's last reading: a scope going over keeps it in its
// gate. gone drops the gates of parents no longer listed.
func (p *observePass) capScopes(rd kindReading, node string, whole time.Time) (scopes map[string]*capScope, gone map[string]bool) {
	key := "too_many_objects/" + rd.kind + "/" + node
	limit := p.capFor(rd.kind)
	scopes = map[string]*capScope{"": {key: key, listed: max(len(rd.objects), rd.listed), cap: limit}}
	if rd.parentOf != nil {
		scopes[""].cap = p.o.maxKind
		for _, obj := range rd.objects {
			parent := rd.parentOf(obj.id)
			if scopes[parent] == nil {
				scopes[parent] = &capScope{parent: parent, key: key + "/" + parent, cap: limit}
			}
			scopes[parent].listed++
		}
		for parent, read := range rd.parents {
			if read && scopes[parent] == nil {
				scopes[parent] = &capScope{parent: parent, key: key + "/" + parent, cap: limit}
			}
		}
		for k := range p.notices {
			if parent, ok := strings.CutPrefix(k, key+"/"); ok {
				if _, listed := rd.parents[parent]; !listed {
					if gone == nil {
						gone = map[string]bool{}
					}
					gone[k] = true
				}
			}
		}
	}
	pastKind := scopes[""].listed > scopes[""].cap
	for k, s := range scopes {
		gate, was := p.notices[s.key]
		s.over, s.wasOver, s.since = s.listed > s.cap, was, gate.Since
		if k != "" && pastKind && s.listed > 0 && !s.over {
			s.over, s.byKind = true, true
		}
		if s.over && !was {
			s.since = whole
		}
	}
	return scopes, gone
}

// notePastCap and pastCapSince keep what this pass read whole that its kind
// held past the cap, for its own objects read after it (observePass.pastCap).
func (p *observePass) notePastCap(kind, id string, since time.Time) {
	if since.IsZero() {
		return
	}
	if p.pastCap == nil {
		p.pastCap = map[string]time.Time{}
	}
	p.pastCap[kind+"/"+id] = since
}

func (p *observePass) pastCapSince(kind, id string) (time.Time, bool) {
	since, ok := p.pastCap[kind+"/"+id]
	return since, ok
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// markBulk marks the changes of one kind a reading found, when there are more
// than observeMaxChanges, with one id and their count in their detail (bulk,
// bulk_size): something rewrote the lot, and a History can show them as one.
// Across an upgrade (upgrading) any two are one, but for the access and the
// firewall kinds, which no upgrade rewrites: an edit of who may do what, timed
// to an upgrade, is not folded into it. Each is still filed, and explained or
// not on its own.
func (p *observePass) markBulk(kind string, rows []observedChangeRow, id string, upgrading bool) {
	acrossUpgrade := upgrading && len(rows) >= 2 && !slices.Contains(accessKinds, kind) && !strings.HasPrefix(kind, "firewall_")
	if len(rows) <= observeMaxChanges && !acrossUpgrade {
		return
	}
	p.o.logger.Info("object observer: more changes of a kind in one reading than are shown one by one, or across an upgrade; marked as one",
		"cluster_id", p.cluster.ID, "kind", kind, "changes", len(rows), "during_upgrade", upgrading)
	for _, r := range rows {
		r.Detail["bulk"], r.Detail["bulk_size"] = id, len(rows)
	}
}

// noticeOverCap is the notice, once a day while it lasts, that a kind (or a
// parent's objects: detail.parent) lists more objects than are compared field
// by field: they are compared by presence and counted (pastCapRow). Its gate
// goes in the same statement (apply).
func (p *observePass) noticeOverCap(kind, node string, s *capScope) observedChangeRow {
	p.o.logger.Warn("object observer: a kind lists more objects than are compared field by field; counting its changes",
		"cluster_id", p.cluster.ID, "kind", kind, "node", node, "parent", s.parent, "objects", s.listed)
	row := p.kindNotice(kind, node, s, "too_many_objects")
	row.Detail["objects"], row.Detail["cap"] = s.listed, s.cap
	return row
}

// noticeBackUnderCap is the notice, once, that a kind (or a parent's objects)
// is back under the cap and compared field by field again; its gate goes with
// it, in the same statement.
func (p *observePass) noticeBackUnderCap(kind, node string, s *capScope) observedChangeRow {
	p.o.logger.Info("object observer: a kind is back under the cap; compared field by field again",
		"cluster_id", p.cluster.ID, "kind", kind, "node", node, "parent", s.parent)
	return p.kindNotice(kind, node, s, "back_under_cap")
}

// kindNotice is a kind's notice (noticeRow) at its target (noticeTarget), with
// the node of a node's reading, and the parent of a parent's objects.
func (p *observePass) kindNotice(kind, node string, s *capScope, notice string) observedChangeRow {
	resourceType, resourceID := p.noticeTarget(kind, node)
	row := noticeRow(resourceType, resourceID, notice, []string{kind})
	if node != "" {
		row.Node, row.Detail["node"] = node, node
	}
	if s.parent != "" {
		row.Detail["parent"] = s.parent
	}
	return row
}

// noticeTarget is where a kind's notice, or its row past the cap, is filed:
// under the type the kind's own objects file under (removedObject), which is
// read under that type's own View — a row past the cap names ids, which no one
// may read under another kind's — at an id a History of it reads: the
// cluster's for a kind of the cluster, whose History reads every type filed in
// it; cluster for the cluster's firewall rule set and options; for a node's
// objects the node — its options, DNS and time at node / <node>, its
// interfaces at network / <node>, its ACME settings at acme_config / <node> —
// or its firewall rules at firewall_rule / node/<node>. Only the cluster's own
// notices (token_privileges, node_never_read, guests_read_in_turns) file
// under cluster / <cluster>.
func (p *observePass) noticeTarget(kind, node string) (resourceType, resourceID string) {
	resourceType = removedObject(kind, "", node).resourceType
	switch kind {
	case "firewall_rule", "firewall_options":
		return resourceType, "cluster"
	case "node_options", "node_dns", "node_time", "network", "acme_config":
		return resourceType, node
	case "node_firewall":
		return resourceType, "node/" + node
	}
	return resourceType, p.cluster.ID.String()
}

// saveNotices files rows, notices, with the notice gates as changes leaves them
// (a key to its new gate, or to nil to drop it) in one statement, and moves
// p.notices to them only once that went through: a notice is never filed
// without its gate kept, so a restart does not file it again, nor a gate moved
// without its notice filed, so a failed write is the next pass's to try again.
func (p *observePass) saveNotices(ctx context.Context, changes map[string]*noticeGate, rows ...observedChangeRow) {
	if !p.noticesFresh(ctx) {
		return
	}
	gates := maps.Clone(p.notices)
	if gates == nil {
		gates = map[string]noticeGate{}
	}
	for key, gate := range changes {
		if gate == nil {
			delete(gates, key)
		} else {
			gates[key] = *gate
		}
	}
	encoded, err := json.Marshal(gates)
	if err == nil && p.write(ctx, observedNoticesMark, recordBatch{changes: rows}, time.Now(), string(encoded)) {
		p.notices = gates
	}
}

// noticesFresh reads the notice gates again once a write failed or lost its
// reply — which may have written its own — so the next write of them does not
// undo that one's, and says whether it could; a reading that would write them
// is left for the next pass when it cannot.
func (p *observePass) noticesFresh(ctx context.Context) bool {
	if !p.noticesStale {
		return true
	}
	marks, err := p.o.queries.ListClusterObjectBaselines(ctx, p.cluster.ID)
	if err != nil {
		return false
	}
	notices := map[string]noticeGate{}
	for _, m := range marks {
		if m.ResourceType == observedNoticesMark {
			_ = json.Unmarshal([]byte(m.Signature), &notices)
		}
	}
	p.notices, p.noticesStale = notices, false
	return true
}

// capListing keeps a listing whose every object costs a read of its own to the
// cap: past it, only the objects held field by field are read on (the pass
// that crosses the cap compares them so a last time), the rest by what the
// listing says of them alone (shallow), and the count it listed goes with the
// reading (kindReading.listed), so the kind is compared as one past the cap.
func (p *observePass) capListing(kind string, items []map[string]json.RawMessage, idOf func(map[string]json.RawMessage) string) (kept, shallow []map[string]json.RawMessage, listed int) {
	if len(items) <= p.capFor(kind) {
		return items, nil, 0
	}
	for _, item := range items {
		if _, held := p.state[kind][idOf(item)]; held {
			kept = append(kept, item)
		} else {
			shallow = append(shallow, item)
		}
	}
	return kept, shallow, len(items)
}

// tagObject tags each of an object's fields, or takes the tags the last pass
// made of the same reading (tagMemo).
func (p *observePass) tagObject(kind string, obj observedObject) (objectTags, error) {
	key, digest := kind+"/"+obj.id, readingDigest(obj)
	if m, ok := p.remembered(key, digest); ok && m.tags != nil {
		return *m.tags, nil
	}
	out, err := p.makeTags(kind, obj)
	if err == nil {
		p.remember(key, digest, func(m *tagMemo) { m.tags = &out })
	}
	return out, err
}

// remembered is the memo of the object at key, taken into this pass's, when it
// was made of the reading digest names.
func (p *observePass) remembered(key string, digest [sha256.Size]byte) (tagMemo, bool) {
	p.memoMu.Lock()
	defer p.memoMu.Unlock()
	m, ok := p.nextMemo[key]
	if !ok || m.digest != digest {
		if m, ok = p.memo[key]; !ok || m.digest != digest {
			return tagMemo{}, false
		}
		p.nextMemo[key] = m
	}
	return m, true
}

// remember keeps in this pass's memo what set adds of the object at key, of the
// reading digest names.
func (p *observePass) remember(key string, digest [sha256.Size]byte, set func(*tagMemo)) {
	p.memoMu.Lock()
	defer p.memoMu.Unlock()
	if p.nextMemo == nil {
		return
	}
	m := p.nextMemo[key]
	if m.digest != digest {
		m = tagMemo{digest: digest}
	}
	set(&m)
	p.nextMemo[key] = m
}

// readingDigest is a digest of all that is read of an object: its fields,
// lists and members, and whether it was read shallow, each part length-prefixed
// in sorted order.
func readingDigest(obj observedObject) [sha256.Size]byte {
	h := sha256.New()
	part := func(s string) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(s)))
		h.Write(n[:])
		h.Write([]byte(s))
	}
	part(strconv.FormatBool(obj.shallow))
	for _, f := range slices.Sorted(maps.Keys(obj.fields)) {
		part("f")
		part(f)
		part(obj.fields[f])
	}
	for name, lists := range map[string]map[string][]string{"l": obj.lists, "m": obj.members} {
		for _, f := range slices.Sorted(maps.Keys(lists)) {
			part(name)
			part(f)
			part(strconv.Itoa(len(lists[f])))
			for _, v := range lists[f] {
				part(v)
			}
		}
	}
	var out [sha256.Size]byte
	h.Sum(out[:0])
	return out
}

// makeTags tags each of an object's fields.
func (p *observePass) makeTags(kind string, obj observedObject) (objectTags, error) {
	out := objectTags{scalar: make(map[string]string, len(obj.fields)), lists: map[string][]string{}}
	for f, v := range obj.fields {
		t, err := p.o.tags.tag(p.cluster.ID, kind, obj.id, f, v)
		if err != nil {
			return objectTags{}, err
		}
		out.scalar[f] = t
	}
	for f, items := range obj.lists {
		list := make([]string, 0, len(items))
		for _, v := range items {
			// An item's tag does not depend on its place, so a rule moved or
			// inserted above leaves the others' tags as they were.
			t, err := p.o.tags.tag(p.cluster.ID, kind, obj.id, f, v)
			if err != nil {
				return objectTags{}, err
			}
			list = append(list, t)
		}
		out.lists[f] = list
	}
	if len(obj.members) > 0 {
		out.members = obj.members
	}
	return out, nil
}

// wasHardware says whether a stored network interface was a physical NIC, which
// vanishes with nobody editing: its stored type is the tag "eth" would have.
func (p *observePass) wasHardware(kind, id string, old storedObject) bool {
	if kind != "network" {
		return false
	}
	eth, err := p.o.tags.tag(p.cluster.ID, kind, id, "type", "eth")
	return err == nil && old.tags.scalar["type"] == eth
}

func (p *observePass) objectKey(kind, id string) string {
	return p.cluster.ID.String() + "/" + kind + "/" + id
}

// removedObject is the identity a removed object's change is filed under: a
// node's own objects are the node's, everything else its kind's.
func removedObject(kind, id, node string) observedObject {
	resourceType := kind
	switch kind {
	case "node_options", "node_dns", "node_time":
		resourceType = "node"
	case "node_firewall":
		return observedObject{id: id, resourceType: "firewall_rule", resourceID: "node/" + id, node: node}
	}
	return observedObject{id: id, resourceType: resourceType, resourceID: id, node: node}
}

// observeGuests reads every guest on an online node, the least recently read
// first, through two workers, spaced so the walk fills most of the interval.
// A guest is changed or not: its first sight, or a reading under another
// signature, is its baseline, and one that leaves the inventory is forgotten —
// creating, cloning, restoring and destroying a guest are tasks, already in its
// History.
func (p *observePass) observeGuests(ctx context.Context, online []db.Node, sig string) {
	guests, err := p.o.queries.ListVMsByCluster(ctx, p.cluster.ID)
	if err != nil {
		p.o.logger.Debug("object observer: list guests", "cluster_id", p.cluster.ID, "error", err)
		return
	}
	nodeByID := make(map[uuid.UUID]string, len(online))
	for _, n := range online {
		nodeByID[n.ID] = n.Name
	}
	lastRead := func(g db.Vm) time.Time {
		return p.state[guestKind(g.Type)][guestID(g)].lastSeen
	}
	sort.SliceStable(guests, func(i, j int) bool { return lastRead(guests[i]).Before(lastRead(guests[j])) })
	walk := guests
	const turns = "guests_read_in_turns"
	if len(walk) > p.o.maxObjects {
		// Past the cap a pass reads the least recently read, so every guest is
		// still compared, in turns, at most maxObjects reads a pass; the
		// cluster's History says so when it starts.
		walk = walk[:p.o.maxObjects]
		if _, on := p.notices[turns]; !on {
			p.o.logger.Warn("object observer: more guests than one pass reads; reading them in turns",
				"cluster_id", p.cluster.ID, "guests", len(guests), "cap", p.o.maxObjects)
			row := noticeRow(observedClusterType, p.cluster.ID.String(), turns, []string{"guests"})
			row.Detail["guests"], row.Detail["per_pass"] = len(guests), p.o.maxObjects
			now := time.Now()
			p.saveNotices(ctx, map[string]*noticeGate{turns: {Since: now, Given: now}}, row)
		}
	} else if _, on := p.notices[turns]; on {
		p.saveNotices(ctx, map[string]*noticeGate{turns: nil})
	}

	gap := p.o.gap
	if p.o.spread && len(walk) > 0 {
		gap = max(gap, time.Duration(observeGuestShare*float64(p.o.interval)/float64(len(walk))))
	}

	type result struct {
		guest          db.Vm
		node           string
		config         map[string]json.RawMessage
		out            readOutcome
		readAt, doneAt time.Time
	}
	jobs := make(chan db.Vm)
	results := make(chan result)
	var workers sync.WaitGroup
	for range observeMaxInFlight {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for g := range jobs {
				node := nodeByID[g.NodeID]
				r := result{guest: g, node: node, out: readFailed, readAt: time.Now()}
				if target, err := proxmox.ObserveGuestConfig(node, g.Type, int(g.Vmid)); err == nil {
					r.config, r.out = p.readObjectGap(ctx, target, gap)
				}
				r.doneAt = time.Now()
				results <- r
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, g := range walk {
			node, online := nodeByID[g.NodeID]
			if !online || p.nodeSkipped(node) || p.o.skipped(p.skipKey("guest", guestID(g))) {
				continue
			}
			if p.aborted.Load() || ctx.Err() != nil {
				return
			}
			select {
			case jobs <- g:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		workers.Wait()
		close(results)
	}()

	batches := map[string]*recordBatch{"vm": {}, "container": {}}
	// A pass is the guests' reading for a bulk: its rows are written a batch at
	// a time, and marked once it is done (MarkObservedBulk).
	filed := map[string][]uuid.UUID{}
	pending := map[string]int{}
	flush := func(kind string) {
		b := batches[kind]
		if p.write(ctx, kind, *b, time.Now(), "") {
			for _, c := range b.changes {
				if id, err := uuid.Parse(c.ID); err == nil {
					filed[kind] = append(filed[kind], id)
				}
			}
		}
		batches[kind], pending[kind] = &recordBatch{}, 0
	}
	refused := 0
	for r := range results {
		kind := guestKind(r.guest.Type)
		switch r.out {
		case readOK:
		case readForbidden:
			// A token scoped to some guests is refused the rest: skipped for a
			// day each, logged once for all of them below.
			p.o.skipSilently(p.skipKey("guest", guestID(r.guest)))
			refused++
			continue
		default:
			continue
		}
		p.applyGuest(batches[kind], kind, guestObject(r.guest, r.node, r.config), p.kindSig(kind, sig), r.readAt, r.doneAt)
		pending[kind]++
		if pending[kind] >= observeGuestBatch {
			flush(kind)
		}
	}
	for kind := range batches {
		if pending[kind] > 0 {
			flush(kind)
		}
		if ids := filed[kind]; len(ids) > observeMaxChanges {
			p.o.logger.Info("object observer: more guest changes in one pass than are shown one by one; marked as one",
				"cluster_id", p.cluster.ID, "kind", kind, "changes", len(ids))
			if err := p.o.queries.MarkObservedBulk(ctx, db.MarkObservedBulkParams{
				Ids: ids, Bulk: uuid.NewString(), BulkSize: int32(min(len(ids), math.MaxInt32)), //nolint:gosec // clamped on this line
			}); err != nil {
				p.o.logger.Debug("object observer: mark a bulk", "cluster_id", p.cluster.ID, "error", err)
			}
		}
	}
	if refused > 0 {
		p.o.logger.Info("object observer: the cluster's token may not read some guests' configurations; not reading them for a day",
			"cluster_id", p.cluster.ID, "guests", refused)
	}
	if ctx.Err() == nil {
		p.forgetGuests(ctx, guests)
	}
}

// applyGuest compares one guest's configuration with its last reading. A
// batch's touched rows carry their own read time, so they are saved rather than
// touched: guests in one batch were read up to a minute apart.
func (p *observePass) applyGuest(batch *recordBatch, kind string, obj observedObject, sig string, readAt, doneAt time.Time) {
	tags, err := p.tagObject(kind, obj)
	if err != nil {
		return
	}
	old, existed := p.state[kind][obj.id]
	if obj.unsettled && (!existed || old.signature == observeUnsettled) {
		// A guest being made, on its first sight or still unsettled since:
		// stored under a signature no reading has, so the first read once it
		// is made is its baseline. A guest already known is compared, lock or
		// not, or an edit made between setting such a lock by hand and
		// clearing it would land in a baseline unseen.
		batch.save(obj, tags, observeUnsettled, readAt)
		return
	}
	if existed && old.signature == sig {
		d := diffTags(old.tags, tags)
		if len(d.fields) == 0 {
			batch.save(obj, tags, sig, readAt)
			batch.record(p.o.quiet(p.objectKey(kind, obj.id)))
			return
		}
		row := changeRow(obj, "changed", d, old.lastSeen, doneAt)
		if p.upgraded[obj.node] {
			row.Detail["during_upgrade"] = true
		}
		batch.record(p.o.pace(p.objectKey(kind, obj.id), row, doneAt))
	}
	batch.save(obj, tags, sig, readAt)
}

// forgetGuests drops the stored readings of guests no longer in the inventory
// under that type. The inventory keeps a guest for a few minutes after it
// vanishes, so a migration's cutover is not mistaken for this.
func (p *observePass) forgetGuests(ctx context.Context, guests []db.Vm) {
	present := map[string]bool{}
	for _, g := range guests {
		present[guestKind(g.Type)+"/"+guestID(g)] = true
	}
	for _, kind := range []string{"vm", "container"} {
		var gone []string
		for id := range p.state[kind] {
			if !present[kind+"/"+id] {
				gone = append(gone, id)
			}
		}
		if len(gone) == 0 {
			continue
		}
		if err := p.o.queries.DeleteClusterObjectState(ctx, db.DeleteClusterObjectStateParams{
			ClusterID: p.cluster.ID, Kind: kind, ObjectIds: gone,
		}); err != nil {
			p.o.logger.Debug("object observer: forget guests", "cluster_id", p.cluster.ID, "error", err)
		}
	}
}

func guestID(g db.Vm) string { return fmt.Sprint(g.Vmid) }

// --- reads ---

type readOutcome int

const (
	readOK readOutcome = iota
	readFailed
	readUnsupported
	readForbidden
)

// observeOutcomeOf sorts a read's error into the three outcomes. A 404 is a
// failure, not "unsupported": no Proxmox answers an unknown path with one (it
// answers 501), so a 404 comes from something in between
// (IsHARulesUnsupportedError gives the evidence).
func observeOutcomeOf(err error) readOutcome {
	switch {
	case err == nil:
		return readOK
	case errors.Is(err, proxmox.ErrForbidden):
		return readForbidden
	case proxmox.IsHARulesUnsupportedError(err), proxmox.IsGroupsMigratedError(err):
		return readUnsupported
	default:
		return readFailed
	}
}

// observeUnanswered is a read the cluster did not answer: a connection
// refused or dropped, or a timeout — of the dial, the headers or the body.
func observeUnanswered(err error) bool {
	var ne net.Error
	return errors.Is(err, proxmox.ErrConnectionFailed) || errors.Is(err, context.DeadlineExceeded) ||
		(errors.As(err, &ne) && ne.Timeout())
}

func (p *observePass) read(ctx context.Context, target proxmox.ObserveTarget, gap time.Duration) (json.RawMessage, readOutcome) {
	raw, out, _ := p.readWithError(ctx, target, gap)
	return raw, out
}

// readWithError is read, with the error the outcome was sorted from.
func (p *observePass) readWithError(ctx context.Context, target proxmox.ObserveTarget, gap time.Duration) (json.RawMessage, readOutcome, error) {
	if p.aborted.Load() {
		return nil, readFailed, errors.New("pass ended")
	}
	node := target.Node()
	if node != "" && p.nodeSkipped(node) {
		return nil, readFailed, errors.New("the node is not answering this pass")
	}
	release, err := p.lim.acquire(ctx, gap)
	if err != nil {
		return nil, readFailed, err
	}
	defer release()
	callCtx, cancel := context.WithTimeout(ctx, observeCallTimeout)
	defer cancel()
	p.calls.Add(1)
	raw, err := p.client.ObserveRead(callCtx, target)
	switch {
	case ctx.Err() != nil:
		// The pass is ending: no read of it says anything of the cluster.
	case !observeUnanswered(err):
		p.connFails.Store(0)
		if node != "" {
			if readUnanswered(ctx, err) {
				// The endpoint answered that its node did not (595, 596).
				p.nodeUnanswered(node)
			} else {
				p.nodeAnswered(node)
			}
		}
	case node != "" && !errors.Is(err, proxmox.ErrConnectionFailed):
		// The endpoint took the read, and the node it proxies to did not
		// answer: that node's reads stop, the pass goes on.
		p.nodeUnanswered(node)
	default:
		if node != "" && errors.Is(err, proxmox.ErrNoAnswerInTime) {
			// Sent, and its node never answered: pveproxy can wait on a hung
			// node past observeCallTimeout, and the client then reports the
			// endpoint. The node stops for the pass; the endpoint's count goes
			// on too, so an endpoint that hangs itself still ends the pass.
			p.nodeUnanswered(node)
		}
		if p.connFails.Add(1) >= observeAbortAfter && p.aborted.CompareAndSwap(false, true) {
			p.o.logger.Debug("object observer: cluster stopped answering, pass ended",
				"cluster_id", p.cluster.ID)
		}
	}
	out := observeOutcomeOf(err)
	if out != readOK {
		p.o.logger.Debug("object observer: read", "cluster_id", p.cluster.ID, "target", target.String(), "error", err)
		return nil, out, err
	}
	return raw, readOK, nil
}

// nodeSkipped reports whether node has left observeNodeSkipAfter reads in a
// row unanswered this pass.
func (p *observePass) nodeSkipped(node string) bool {
	p.nodeMu.Lock()
	defer p.nodeMu.Unlock()
	return p.nodeFails[node] >= observeNodeSkipAfter
}

// nodeUnanswered counts a read node left unanswered, and at
// observeNodeSkipAfter in a row skips it for the rest of the pass, warning
// the first pass it stops answering.
func (p *observePass) nodeUnanswered(node string) {
	p.nodeMu.Lock()
	if p.nodeFails == nil {
		p.nodeFails = map[string]int{}
	}
	p.nodeFails[node]++
	skipped := p.nodeFails[node] == observeNodeSkipAfter
	p.nodeMu.Unlock()
	if !skipped {
		return
	}
	key := p.cluster.ID.String() + "/" + node
	p.o.mu.Lock()
	already := p.o.hung[key]
	p.o.hung[key] = true
	p.o.mu.Unlock()
	log := p.o.logger.Warn
	if already {
		log = p.o.logger.Debug
	}
	log("object observer: a node is not answering; its objects and guests are not read this pass",
		"cluster_id", p.cluster.ID, "node", node)
}

// nodeAnswered is a read node answered: its count starts again, and a node
// that had stopped answering is logged as back.
func (p *observePass) nodeAnswered(node string) {
	p.nodeMu.Lock()
	delete(p.nodeFails, node)
	p.nodeMu.Unlock()
	key := p.cluster.ID.String() + "/" + node
	p.o.mu.Lock()
	was := p.o.hung[key]
	delete(p.o.hung, key)
	p.o.mu.Unlock()
	if was {
		p.o.logger.Info("object observer: a node answers again", "cluster_id", p.cluster.ID, "node", node)
	}
}

// readList reads a listing. An answer that is not a list — null, nothing —
// is a failed read, never an empty one.
func (p *observePass) readList(ctx context.Context, target proxmox.ObserveTarget) ([]map[string]json.RawMessage, readOutcome) {
	raw, out := p.read(ctx, target, p.o.gap)
	if out != readOK {
		return nil, out
	}
	items, ok := decodeList(raw)
	if !ok {
		return nil, readFailed
	}
	return items, readOK
}

func decodeList(raw json.RawMessage) ([]map[string]json.RawMessage, bool) {
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil || items == nil {
		return nil, false
	}
	return items, true
}

// forgetKind drops everything held of one of the cluster's kinds, recording
// nothing.
func (p *observePass) forgetKind(ctx context.Context, kind string) {
	prefix := "too_many_objects/" + kind + "/"
	p.forgetHeld(ctx, kind, slices.Collect(maps.Keys(p.state[kind])), slices.Collect(maps.Keys(p.presence[kind])),
		func(gate string) bool { return strings.HasPrefix(gate, prefix) })
}

// forgetHeld drops, recording nothing, what is held of some of a kind's
// objects, field by field (state) and by presence, and the notice gates drop
// names, in one statement.
func (p *observePass) forgetHeld(ctx context.Context, kind string, state, presence []string, drop func(gate string) bool) {
	batch := recordBatch{removed: state, presenceRemoved: presence}
	next := maps.Clone(p.notices)
	maps.DeleteFunc(next, func(gate string, _ noticeGate) bool { return drop(gate) })
	if len(next) != len(p.notices) {
		encoded, err := json.Marshal(next)
		if err != nil {
			return
		}
		batch.notices = string(encoded)
	}
	if batch.empty() || !p.write(ctx, kind, batch, time.Now(), "") {
		return
	}
	if batch.notices != "" {
		p.notices = next
	}
	for _, id := range state {
		delete(p.state[kind], id)
	}
}

// allIn reports whether every field is in set: a change set made only of
// fields a reading keeps quiet.
func allIn(fields []string, set map[string]bool) bool {
	if len(set) == 0 {
		return false
	}
	for _, f := range fields {
		if !set[f] {
			return false
		}
	}
	return true
}

func (p *observePass) readObject(ctx context.Context, target proxmox.ObserveTarget) (map[string]json.RawMessage, readOutcome) {
	return p.readObjectGap(ctx, target, p.o.gap)
}

func (p *observePass) readObjectGap(ctx context.Context, target proxmox.ObserveTarget, gap time.Duration) (map[string]json.RawMessage, readOutcome) {
	raw, out := p.read(ctx, target, gap)
	if out != readOK {
		return nil, out
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil, readFailed
	}
	return obj, readOK
}

// observeLimiter bounds a pass's reads: at most n in flight, and each start at
// least the caller's gap after the one before.
type observeLimiter struct {
	slots chan struct{}
	mu    sync.Mutex
	next  time.Time
}

func newObserveLimiter(n int) *observeLimiter {
	return &observeLimiter{slots: make(chan struct{}, n)}
}

func (l *observeLimiter) acquire(ctx context.Context, gap time.Duration) (func(), error) {
	l.mu.Lock()
	now := time.Now()
	start := l.next
	if start.Before(now) {
		start = now
	}
	l.next = start.Add(gap)
	l.mu.Unlock()
	if wait := time.Until(start); wait > 0 {
		t := time.NewTimer(wait)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return nil, ctx.Err()
		}
	}
	select {
	case l.slots <- struct{}{}:
		return func() { <-l.slots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// --- writes ---

// observedChangeRow is one row for cluster_object_changes, as
// RecordObservedObjects decodes it. Never a value: field names, and for a list
// how many items came and went. The members that joined or left a list of
// other objects' ids go in columns no reader selects, for the classification.
type observedChangeRow struct {
	ID            string         `json:"id"` // the row's own, so a pass can mark its guests' rows a bulk after
	ResourceType  string         `json:"resource_type"`
	ResourceID    string         `json:"resource_id"`
	Vmid          *int32         `json:"vmid"`
	Change        string         `json:"change"`
	Fields        []string       `json:"fields"`
	Detail        map[string]any `json:"detail"`
	Node          string         `json:"node"`
	MembersJoined []string       `json:"members_joined"`
	MembersLeft   []string       `json:"members_left"`
	LastSeenAt    time.Time      `json:"last_seen_at"`
	ObservedAt    time.Time      `json:"observed_at"`
}

type observedStateRow struct {
	ObjectID   string     `json:"object_id"`
	Fields     objectTags `json:"fields"`
	Node       string     `json:"node"`
	Signature  string     `json:"signature"`
	LastSeenAt time.Time  `json:"last_seen_at"`
}

type recordBatch struct {
	changes []observedChangeRow
	states  []observedStateRow
	removed []string
	touched []string
	// presence and presenceRemoved are the objects past a cap that came or
	// changed, and went; notices the gates the batch leaves, "" for none moved.
	presence        []observedPresenceRow
	presenceRemoved []string
	notices         string
}

// observedPresenceRow is one object held past a cap: its whole tag.
type observedPresenceRow struct {
	ObjectID  string `json:"object_id"`
	Node      string `json:"node"`
	Tag       string `json:"tag"`
	Signature string `json:"signature"`
}

func (b *recordBatch) empty() bool {
	return len(b.changes) == 0 && len(b.states) == 0 && len(b.removed) == 0 && len(b.touched) == 0 &&
		len(b.presence) == 0 && len(b.presenceRemoved) == 0 && b.notices == ""
}

func (b *recordBatch) save(obj observedObject, tags objectTags, sig string, readAt time.Time) {
	b.states = append(b.states, observedStateRow{ObjectID: obj.id, Fields: tags, Node: obj.node, Signature: sig, LastSeenAt: readAt})
}

func (b *recordBatch) record(rows []observedChangeRow) { b.changes = append(b.changes, rows...) }

func changeRow(obj observedObject, change string, d tagDiff, lastSeen, observed time.Time) observedChangeRow {
	row := observedChangeRow{
		ID:           uuid.NewString(),
		ResourceType: obj.resourceType, ResourceID: obj.resourceID, Change: change, Fields: nonNil(d.fields),
		Detail: map[string]any{}, Node: obj.node, MembersJoined: nonNil(d.joined), MembersLeft: nonNil(d.left),
		LastSeenAt: lastSeen, ObservedAt: observed,
	}
	if len(d.counts) > 0 {
		row.Detail["counts"] = d.counts
	}
	if len(d.appeared) > 0 {
		row.Detail["fields_appeared"] = d.appeared
	}
	if obj.vmid != 0 {
		vmid := obj.vmid
		row.Vmid = &vmid
	}
	return row
}

// noticeGate is a notice's gate: when its condition began, and when its notice
// was last filed.
type noticeGate struct {
	Since time.Time `json:"since"`
	Given time.Time `json:"given"`
}

// noticeRow is a notice: the observer's own word on a cluster or a kind (its
// token's privileges moved, a kind it cannot hold whole), filed as a point
// event, seen as it is filed, that no audit row explains (detail.notice).
func noticeRow(resourceType, resourceID, notice string, fields []string) observedChangeRow {
	now := time.Now()
	row := changeRow(observedObject{id: resourceID, resourceType: resourceType, resourceID: resourceID}, "changed",
		tagDiff{fields: fields}, now, now)
	row.Detail["notice"] = notice
	return row
}

// write records one batch in one statement; mark is the signature to mark the
// kind read whole under, or "". It reports whether the write went through: a
// failed write is logged, and the next pass compares against the old reading
// and finds the same changes again.
func (p *observePass) write(ctx context.Context, kind string, b recordBatch, seenAt time.Time, mark string) bool {
	if b.empty() && mark == "" {
		return true
	}
	changes, err := json.Marshal(nonNilRows(b.changes))
	if err != nil {
		return false
	}
	states, err := json.Marshal(nonNilRows(b.states))
	if err != nil {
		return false
	}
	presence, err := json.Marshal(nonNilRows(b.presence))
	if err != nil {
		return false
	}
	if p.cluster.ID == uuid.Nil {
		// Never a NULL-cluster row from here: only a global kind's trigger may
		// write one (migrations/000125), and a zero UUID names no cluster.
		return false
	}
	if err := p.o.queries.RecordObservedObjects(ctx, db.RecordObservedObjectsParams{
		ClusterID:       p.cluster.ID,
		Kind:            kind,
		Changes:         changes,
		States:          states,
		Removed:         nonNil(b.removed),
		Touched:         nonNil(b.touched),
		SeenAt:          seenAt,
		Baseline:        mark,
		Presence:        presence,
		PresenceRemoved: nonNil(b.presenceRemoved),
		Notices:         b.notices,
	}); err != nil {
		p.o.logger.Warn("object observer: record a reading",
			"cluster_id", p.cluster.ID, "kind", kind, "error", err)
		if len(b.presence) > 0 || len(b.presenceRemoved) > 0 {
			p.o.forgetPresence(p.cluster.ID)
		}
		p.noticesStale = true
		return false
	}
	p.changes.Add(int64(len(b.changes)))
	if len(b.presence) > 0 || len(b.presenceRemoved) > 0 {
		if p.presence[kind] == nil {
			p.presence[kind] = map[string]presenceEntry{}
		}
		for _, id := range b.presenceRemoved {
			delete(p.presence[kind], id)
		}
		for _, r := range b.presence {
			p.presence[kind][r.ObjectID] = presenceEntry{Tag: r.Tag, Node: r.Node, Signature: r.Signature}
		}
	}
	return true
}

// nonNilRows is rows, or an empty list for none: json.Marshal writes a nil slice
// as null, which jsonb_to_recordset refuses, and the whole write with it.
func nonNilRows[T any](rows []T) []T {
	if rows == nil {
		return []T{}
	}
	return rows
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// --- state between passes ---

// skipped reports whether key is being skipped.
func (o *Observer) skipped(key string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	until, ok := o.skips[key]
	if ok && time.Now().After(until) {
		delete(o.skips, key)
		return false
	}
	return ok
}

// skip stops reading key for a day, logging it once.
func (o *Observer) skip(key, why string) {
	o.mu.Lock()
	_, already := o.skips[key]
	o.skips[key] = time.Now().Add(observeSkipFor)
	o.mu.Unlock()
	if !already {
		o.logger.Info("object observer: not reading these objects for a day", "what", key, "reason", why)
	}
}

// skipSilently is skip without the log line, for a caller that logs a count.
func (o *Observer) skipSilently(key string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.skips[key] = time.Now().Add(observeSkipFor)
}

// noticeSignature clears a cluster's skips when its signature moves: an upgrade
// can bring a kind, a new privilege can open one.
func (o *Observer) noticeSignature(cluster uuid.UUID, sig string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if old, ok := o.lastSig[cluster]; ok && old != sig {
		prefix := cluster.String() + "/"
		for key := range o.skips {
			if strings.HasPrefix(key, prefix) {
				delete(o.skips, key)
			}
		}
	}
	o.lastSig[cluster] = sig
}

// passEmpty decides whether a reading may be compared. An empty reading where
// objects were stored is held the first time — the answer of a node whose
// config filesystem was not mounted is as empty as a cluster whose last pool
// was deleted — and believed the second.
func (o *Observer) passEmpty(key string, empty bool) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !empty {
		delete(o.held, key)
		return true
	}
	if o.held[key] {
		delete(o.held, key)
		return true
	}
	o.held[key] = true
	return false
}

// startHAMigration marks this pass and the next as the passes in which a
// cluster's HA groups were migrated to rules.
func (o *Observer) startHAMigration(cluster uuid.UUID) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.haMove[cluster] = 2
	o.logger.Info("object observer: the cluster's HA groups were migrated to rules; recorded as nothing",
		"cluster_id", cluster)
}

func (o *Observer) haMigrating(cluster uuid.UUID) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.haMove[cluster] > 0
}

func (o *Observer) endHAPass(cluster uuid.UUID) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.haMove[cluster] > 0 {
		o.haMove[cluster]--
	}
}

// noisyObject is how one object has been changing.
type noisyObject struct {
	streak   int                // passes running in which it was read changed
	held     *observedChangeRow // the change being gathered while it is noisy
	lastEmit time.Time
}

// pace decides what to record of a change: the change itself, until the object
// has changed observeNoisyStreak passes running; then at most one row an hour,
// its fields those of the hour's changes together.
func (o *Observer) pace(key string, ch observedChangeRow, now time.Time) []observedChangeRow {
	o.mu.Lock()
	defer o.mu.Unlock()
	n := o.noisy[key]
	if n == nil {
		n = &noisyObject{}
		o.noisy[key] = n
	}
	n.streak++
	if n.streak <= observeNoisyStreak {
		n.lastEmit = now
		return []observedChangeRow{ch}
	}
	if n.held == nil {
		held := ch
		n.held = &held
	} else {
		n.held.Fields = unionSorted(n.held.Fields, ch.Fields)
		n.held.MembersJoined = unionSorted(n.held.MembersJoined, ch.MembersJoined)
		n.held.MembersLeft = unionSorted(n.held.MembersLeft, ch.MembersLeft)
		n.held.Detail = sumCounts(n.held.Detail, ch.Detail)
		n.held.ObservedAt = ch.ObservedAt
	}
	if now.Sub(n.lastEmit) < observeNoisyEvery {
		return nil
	}
	out := *n.held
	n.held, n.lastEmit = nil, now
	return []observedChangeRow{out}
}

// quiet is an object read unchanged, or gone: its streak ends, and a change
// gathered while it was noisy is recorded now.
func (o *Observer) quiet(key string) []observedChangeRow {
	o.mu.Lock()
	defer o.mu.Unlock()
	n := o.noisy[key]
	if n == nil {
		return nil
	}
	delete(o.noisy, key)
	if n.held == nil {
		return nil
	}
	return []observedChangeRow{*n.held}
}

// forgetQuietObjects drops the streaks of objects not changed for a day: an
// object no longer read (its guest gone, its node removed) would keep one.
func (o *Observer) forgetQuietObjects(now time.Time) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for key, n := range o.noisy {
		if n.held == nil && now.Sub(n.lastEmit) > observeSkipFor {
			delete(o.noisy, key)
		}
	}
}

func unionSorted(a, b []string) []string {
	out := slices.Concat(a, b)
	slices.Sort(out)
	return slices.Compact(nonNil(out))
}

// sumCounts is a held row's detail with a later change's list counts added:
// an hour's row says how many items came and went in the hour.
func sumCounts(held, next map[string]any) map[string]any {
	nc, _ := next["counts"].(map[string]listCount)
	if len(nc) == 0 {
		return held
	}
	hc, _ := held["counts"].(map[string]listCount)
	sum := make(map[string]listCount, len(hc)+len(nc))
	for k, c := range hc {
		sum[k] = c
	}
	for k, c := range nc {
		s := sum[k]
		sum[k] = listCount{Added: s.Added + c.Added, Removed: s.Removed + c.Removed, Moved: s.Moved + c.Moved}
	}
	out := make(map[string]any, len(held))
	for k, v := range held {
		out[k] = v
	}
	out["counts"] = sum
	return out
}

// nodeKinds are the kinds whose objects belong to a node.
var nodeKinds = []string{"network", "node_options", "acme_config", "node_dns", "node_time", "node_firewall"}

// forgetDepartedNodes drops, recording nothing, what is held of the objects of
// nodes that have left the cluster, and their kinds' notice gates: no reading
// would ever compare them again, and one of a node of that name added later is
// its first.
func (p *observePass) forgetDepartedNodes(ctx context.Context, nodes []db.Node) {
	member := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		member[n.Name] = true
	}
	for _, kind := range nodeKinds {
		var state, presence []string
		for id, s := range p.state[kind] {
			if s.node != "" && !member[s.node] {
				state = append(state, id)
			}
		}
		for id, e := range p.presence[kind] {
			if e.Node != "" && !member[e.Node] {
				presence = append(presence, id)
			}
		}
		prefix := "too_many_objects/" + kind + "/"
		p.forgetHeld(ctx, kind, state, presence, func(gate string) bool {
			rest, ok := strings.CutPrefix(gate, prefix)
			node, _, _ := strings.Cut(rest, "/")
			return ok && node != "" && !member[node]
		})
	}
}

// nodeVersions is the Proxmox versions the cluster's nodes run, which a
// cluster's kind's mark keeps (markVersions), and the nodes none is known for.
// The collector writes a node it cannot reach with no versions, so such a node
// counts with the versions it last had, kept with the kinds' marks
// (cluster_object_baselines, kind node_versions) to outlast a restart: a node
// going down or coming back is no upgrade. A node never seen with versions is
// left out, so a member Nexara never reached holds nothing back; the day it is
// read, a version none of the others runs marks what the cluster's kinds then
// find as during an upgrade, as an upgrade would.
//
// upgraded names the nodes that run another version, or kernel, than they
// last did.
func (p *observePass) nodeVersions(ctx context.Context, nodes []db.Node) (versions string, unread []string, upgraded map[string]bool) {
	const kind = "node_versions"
	last := map[string]nodeVersion{}
	stored := p.baselines[kind].signature
	_ = json.Unmarshal([]byte(stored), &last)
	vs := make([]string, 0, len(nodes))
	upgraded = map[string]bool{}
	for _, n := range nodes {
		if n.PveVersion != "" {
			now := nodeVersion{PVE: n.PveVersion, Kernel: n.KernelVersion}
			if v, ok := last[n.Name]; ok && v != now {
				upgraded[n.Name] = true
			}
			last[n.Name] = now
		}
		v, ok := last[n.Name]
		if !ok {
			unread = append(unread, n.Name)
			continue
		}
		vs = append(vs, v.PVE)
	}
	if b, err := json.Marshal(last); err == nil && string(b) != stored && len(last) > 0 {
		readAt := time.Now()
		if p.write(ctx, kind, recordBatch{}, readAt, string(b)) {
			p.baselines[kind] = storedBaseline{signature: string(b), lastRead: readAt}
		}
	}
	slices.Sort(vs)
	return strings.Join(slices.Compact(vs), " "), unread, upgraded
}

// nodeVersion is what a node runs, as node_versions keeps it.
type nodeVersion struct {
	PVE    string `json:"pve"`
	Kernel string `json:"kernel"`
}

// markVersions splits a cluster's kind's mark into its signature and the
// Proxmox versions it was read under: "<signature>/<versions>".
func markVersions(mark string) (signature, versions string) {
	signature, versions, _ = strings.Cut(mark, "/")
	return signature, versions
}

// noticeUnreadNodes counts the passes in a row each node has gone with no
// version ever read, and once that is observeUnreadNodePasses warns and files
// it in the cluster's History: what such a node holds is not compared, and a
// node a few passes new is just not inventoried yet.
func (p *observePass) noticeUnreadNodes(ctx context.Context, nodes []db.Node, unread []string) {
	o := p.o
	o.mu.Lock()
	var due []string
	for _, n := range nodes {
		key := p.cluster.ID.String() + "/" + n.Name
		if !slices.Contains(unread, n.Name) {
			delete(o.unread, key)
			continue
		}
		o.unread[key]++
		if o.unread[key] >= observeUnreadNodePasses {
			due = append(due, n.Name)
		}
	}
	o.mu.Unlock()
	var rows []observedChangeRow
	gates := map[string]*noticeGate{}
	id := p.cluster.ID.String()
	for _, name := range due {
		key := "node_never_read/" + name
		if _, given := p.notices[key]; given {
			continue // filed before a restart: a node once read never comes back here
		}
		o.logger.Warn("object observer: a node of the cluster has never been read; what it holds is not compared",
			"cluster_id", p.cluster.ID, "node", name, "passes", observeUnreadNodePasses)
		row := noticeRow(observedClusterType, id, "node_never_read", []string{"nodes"})
		row.Detail["node"] = name
		rows = append(rows, row)
		now := time.Now()
		gates[key] = &noticeGate{Since: now, Given: now}
	}
	if len(rows) > 0 {
		p.saveNotices(ctx, gates, rows...)
	}
}
