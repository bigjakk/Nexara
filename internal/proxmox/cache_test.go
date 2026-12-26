package proxmox

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/bigjakk/nexara/internal/castore"
	"github.com/bigjakk/nexara/internal/castore/castoretest"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// testEncryptionKey is a 32-byte hex AES-256 key.
const testCacheEncryptionKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// fakeQueries lets the cache talk to in-memory cluster/pbs rows whose
// api_url points at a httptest backend.
type fakeQueries struct {
	mu           sync.Mutex
	clusters     map[uuid.UUID]db.Cluster
	pbsServers   map[uuid.UUID]db.PbsServer
	endpoints    map[uuid.UUID][]db.ListNodeEndpointsRow
	clusterCalls int32
	pbsCalls     int32
}

// Empty by default, which is the "no evidence" case: SelectClusterEndpoint
// then leaves the configured api_url alone, so every existing cache test keeps
// exercising exactly the endpoint it always did.
func (q *fakeQueries) ListNodeEndpoints(_ context.Context, clusterID uuid.UUID) ([]db.ListNodeEndpointsRow, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.endpoints[clusterID], nil
}

func (q *fakeQueries) GetCluster(_ context.Context, id uuid.UUID) (db.Cluster, error) {
	atomic.AddInt32(&q.clusterCalls, 1)
	q.mu.Lock()
	defer q.mu.Unlock()
	c, ok := q.clusters[id]
	if !ok {
		return db.Cluster{}, errors.New("not found")
	}
	return c, nil
}

func (q *fakeQueries) GetPBSServer(_ context.Context, id uuid.UUID) (db.PbsServer, error) {
	atomic.AddInt32(&q.pbsCalls, 1)
	q.mu.Lock()
	defer q.mu.Unlock()
	s, ok := q.pbsServers[id]
	if !ok {
		return db.PbsServer{}, errors.New("not found")
	}
	return s, nil
}

func (q *fakeQueries) setCluster(c db.Cluster) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.clusters[c.ID] = c
}

func (q *fakeQueries) setPBS(s db.PbsServer) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pbsServers[s.ID] = s
}

func newFakeQueries() *fakeQueries {
	return &fakeQueries{
		clusters:   make(map[uuid.UUID]db.Cluster),
		pbsServers: make(map[uuid.UUID]db.PbsServer),
	}
}

// quietLogger returns a logger that swallows everything; keeps test
// output clean while still exercising slog code paths inside the cache.
func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// newCacheBackedTestServer spins up an httptest server that responds with
// a Proxmox-shaped envelope to /api2/json/version. Returns the server URL
// and a counter you can read to assert how many requests landed.
func newCacheBackedTestServer(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]string{"version": "8.1.3"}})
		_ = r
	}))
	t.Cleanup(srv.Close)
	return srv.URL, &hits
}

func makeTestCluster(t *testing.T, apiURL string) db.Cluster {
	t.Helper()
	id := uuid.New()
	enc, err := crypto.Encrypt("token-secret-value", testCacheEncryptionKey)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	return db.Cluster{
		ID:                   id,
		Name:                 "test",
		ApiUrl:               apiURL,
		TokenID:              "user@pam!test",
		TokenSecretEncrypted: enc,
		TlsFingerprint:       "",
		IsActive:             true,
	}
}

func makeTestPBSServer(t *testing.T, apiURL string) db.PbsServer {
	t.Helper()
	id := uuid.New()
	enc, err := crypto.Encrypt("pbs-token-secret", testCacheEncryptionKey)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	return db.PbsServer{
		ID:                   id,
		Name:                 "test-pbs",
		ApiUrl:               apiURL,
		TokenID:              "user@pbs!test",
		TokenSecretEncrypted: enc,
		TlsFingerprint:       "",
	}
}

// TestClientCache_HitReturnsSameInstance — the headline test: two Get calls
// for the same cluster must return the SAME pointer, and the underlying
// queries must only fire once. This is the load-bearing behaviour for
// connection-pool reuse.
func TestClientCache_HitReturnsSameInstance(t *testing.T) {
	url, _ := newCacheBackedTestServer(t)
	q := newFakeQueries()
	cluster := makeTestCluster(t, url)
	q.setCluster(cluster)

	cache := NewClientCache(q, testCacheEncryptionKey, nil, quietLogger())
	t.Cleanup(cache.Close)

	c1, err := cache.Get(context.Background(), cluster.ID)
	if err != nil {
		t.Fatalf("Get #1: %v", err)
	}
	c2, err := cache.Get(context.Background(), cluster.ID)
	if err != nil {
		t.Fatalf("Get #2: %v", err)
	}
	if c1 != c2 {
		t.Errorf("Get returned a different *Client on second call; cache is not active")
	}
	if got := atomic.LoadInt32(&q.clusterCalls); got != 1 {
		t.Errorf("expected 1 GetCluster call, got %d", got)
	}
}

// TestClientCache_PBSHitReturnsSameInstance mirrors the PVE happy path for PBS.
func TestClientCache_PBSHitReturnsSameInstance(t *testing.T) {
	url, _ := newCacheBackedTestServer(t)
	q := newFakeQueries()
	server := makeTestPBSServer(t, url)
	q.setPBS(server)

	cache := NewClientCache(q, testCacheEncryptionKey, nil, quietLogger())
	t.Cleanup(cache.Close)

	c1, err := cache.GetPBS(context.Background(), server.ID)
	if err != nil {
		t.Fatalf("GetPBS #1: %v", err)
	}
	c2, err := cache.GetPBS(context.Background(), server.ID)
	if err != nil {
		t.Fatalf("GetPBS #2: %v", err)
	}
	if c1 != c2 {
		t.Errorf("GetPBS returned a different *PBSClient on second call")
	}
	if got := atomic.LoadInt32(&q.pbsCalls); got != 1 {
		t.Errorf("expected 1 GetPBSServer call, got %d", got)
	}
}

// A cached PBS client bounds its connect as a cached PVE one does
// (cachedDialTimeout): unbounded, a PBS that went silent held each call of its
// sync for the kernel's connect timeout, about two minutes.
func TestClientCache_PBSDialIsBounded(t *testing.T) {
	t.Parallel()
	silentListener(t, "127.0.0.6:8007")
	q := newFakeQueries()
	server := makeTestPBSServer(t, "https://127.0.0.6:8007")
	q.setPBS(server)
	cache := NewClientCache(q, testCacheEncryptionKey, nil, quietLogger())
	cache.dialTimeout = 200 * time.Millisecond
	t.Cleanup(cache.Close)

	client, err := cache.GetPBS(context.Background(), server.ID)
	if err != nil {
		t.Fatalf("GetPBS: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second) // 50x the bound
	defer cancel()
	if _, err := client.GetDatastores(ctx); err == nil || ctx.Err() != nil {
		t.Errorf("GetDatastores = %v, the caller's deadline %v; want the dial to give up first", err, ctx.Err())
	}
}

// TestClientCache_InvalidateForcesRebuild — after Invalidate the next Get
// rebuilds, hitting the DB again and (importantly) returning a fresh client
// instance. Prevents accidental "Invalidate is a no-op" regressions.
func TestClientCache_InvalidateForcesRebuild(t *testing.T) {
	url, _ := newCacheBackedTestServer(t)
	q := newFakeQueries()
	cluster := makeTestCluster(t, url)
	q.setCluster(cluster)

	cache := NewClientCache(q, testCacheEncryptionKey, nil, quietLogger())
	t.Cleanup(cache.Close)

	c1, err := cache.Get(context.Background(), cluster.ID)
	if err != nil {
		t.Fatalf("Get #1: %v", err)
	}
	cache.Invalidate(cluster.ID)
	c2, err := cache.Get(context.Background(), cluster.ID)
	if err != nil {
		t.Fatalf("Get #2: %v", err)
	}
	if c1 == c2 {
		t.Errorf("Invalidate did not force a rebuild; same instance returned")
	}
	if got := atomic.LoadInt32(&q.clusterCalls); got != 2 {
		t.Errorf("expected 2 GetCluster calls after invalidation, got %d", got)
	}
}

// A cached client holds the CAs it was built with, so a change of the imported ones must rebuild
// it: a removed CA would otherwise stay trusted for ten minutes. Not parallel: they are the process's.
func TestClientCache_AChangeOfTheTrustedCAsRebuilds(t *testing.T) {
	t.Cleanup(func() { castore.Set(nil) })
	q := newFakeQueries()
	cluster, server := makeTestCluster(t, "https://192.0.2.10:8006"), makeTestPBSServer(t, "https://192.0.2.20:8007")
	q.setCluster(cluster)
	q.setPBS(server)
	cache := NewClientCache(q, testCacheEncryptionKey, nil, quietLogger())
	t.Cleanup(cache.Close)
	get := func() (*Client, *PBSClient) {
		t.Helper()
		pve, err := cache.Get(context.Background(), cluster.ID)
		if err != nil {
			t.Fatal(err)
		}
		pbs, err := cache.GetPBS(context.Background(), server.ID)
		if err != nil {
			t.Fatal(err)
		}
		if pve.tlsCfg.RootCAs != castore.Roots() || pbs.tlsCfg.RootCAs != castore.Roots() {
			t.Error("a cached client trusts other CAs than the imported ones")
		}
		return pve, pbs
	}
	get()
	castore.Set([]*x509.Certificate{castoretest.New(t, "root01", nil, time.Hour).Cert})
	pve, pbs := get()
	if again, pbsAgain := get(); again != pve || pbsAgain != pbs {
		t.Error("the clients are rebuilt though nothing changed")
	}
	castore.Set(nil)
	get()
}

// TestClientCache_InvalidateAllDropsBoth — both PVE and PBS entries must drop.
func TestClientCache_InvalidateAllDropsBoth(t *testing.T) {
	url, _ := newCacheBackedTestServer(t)
	q := newFakeQueries()
	cluster := makeTestCluster(t, url)
	pbs := makeTestPBSServer(t, url)
	q.setCluster(cluster)
	q.setPBS(pbs)

	cache := NewClientCache(q, testCacheEncryptionKey, nil, quietLogger())
	t.Cleanup(cache.Close)

	c1, _ := cache.Get(context.Background(), cluster.ID)
	p1, _ := cache.GetPBS(context.Background(), pbs.ID)
	cache.InvalidateAll()
	c2, _ := cache.Get(context.Background(), cluster.ID)
	p2, _ := cache.GetPBS(context.Background(), pbs.ID)

	if c1 == c2 {
		t.Errorf("InvalidateAll did not force PVE rebuild")
	}
	if p1 == p2 {
		t.Errorf("InvalidateAll did not force PBS rebuild")
	}
}

// TestClientCache_PublishInvalidationLocalAlwaysDrops — even when redis is nil
// the in-process cache MUST drop. Prevents the bug where someone wires
// PublishInvalidation but forgets the local drop pathway and only the
// other-replica peers see it (would silently serve stale creds locally).
func TestClientCache_PublishInvalidationLocalAlwaysDrops(t *testing.T) {
	url, _ := newCacheBackedTestServer(t)
	q := newFakeQueries()
	cluster := makeTestCluster(t, url)
	q.setCluster(cluster)

	cache := NewClientCache(q, testCacheEncryptionKey, nil /* no redis */, quietLogger())
	t.Cleanup(cache.Close)

	c1, _ := cache.Get(context.Background(), cluster.ID)
	cache.PublishInvalidation(context.Background(), CacheKindPVE, cluster.ID)
	c2, _ := cache.Get(context.Background(), cluster.ID)
	if c1 == c2 {
		t.Errorf("PublishInvalidation(redis=nil) did not invalidate local entry")
	}
}

// TestClientCache_SubscriberPropagatesAcrossInstances — the cross-replica
// scenario. Two ClientCache instances share a miniredis-backed
// *redis.Client. Cache A's PublishInvalidation must drop cache B's entry
// after pub/sub fans out.
func TestClientCache_SubscriberPropagatesAcrossInstances(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	url, _ := newCacheBackedTestServer(t)
	q := newFakeQueries()
	cluster := makeTestCluster(t, url)
	q.setCluster(cluster)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cacheA := NewClientCache(q, testCacheEncryptionKey, rdb, quietLogger())
	cacheB := NewClientCache(q, testCacheEncryptionKey, rdb, quietLogger())
	t.Cleanup(cacheA.Close)
	t.Cleanup(cacheB.Close)

	cacheB.StartSubscriber(ctx)

	// Warm cacheB.
	bClient1, err := cacheB.Get(ctx, cluster.ID)
	if err != nil {
		t.Fatalf("cacheB.Get: %v", err)
	}

	// Publish from cacheA.
	cacheA.PublishInvalidation(ctx, CacheKindPVE, cluster.ID)

	// Wait for the subscriber to drain the message. miniredis delivers
	// pub/sub synchronously but the goroutine handoff is async.
	deadline := time.Now().Add(2 * time.Second)
	for {
		bClient2, err := cacheB.Get(ctx, cluster.ID)
		if err != nil {
			t.Fatalf("cacheB.Get post-publish: %v", err)
		}
		if bClient2 != bClient1 {
			break // cacheB has dropped & rebuilt
		}
		if time.Now().After(deadline) {
			t.Fatalf("cacheB never invalidated after pub/sub message")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestClientCache_SubscriberIgnoresMalformed — defence-in-depth: a malformed
// payload on the channel must not crash the subscriber. Send junk first,
// then a valid invalidation; the valid one must still take effect.
func TestClientCache_SubscriberIgnoresMalformed(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	url, _ := newCacheBackedTestServer(t)
	q := newFakeQueries()
	cluster := makeTestCluster(t, url)
	q.setCluster(cluster)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cache := NewClientCache(q, testCacheEncryptionKey, rdb, quietLogger())
	t.Cleanup(cache.Close)
	cache.StartSubscriber(ctx)

	// Warm.
	c1, _ := cache.Get(ctx, cluster.ID)

	// Junk payloads.
	_ = rdb.Publish(ctx, CacheChannel, "not json").Err()
	_ = rdb.Publish(ctx, CacheChannel, `{"kind":"unknown","id":"abc"}`).Err()
	_ = rdb.Publish(ctx, CacheChannel, `{"kind":"pve","id":"not-a-uuid"}`).Err()
	// Valid invalidation.
	payload, _ := json.Marshal(invalidateMessage{Kind: CacheKindPVE, ID: cluster.ID.String()})
	_ = rdb.Publish(ctx, CacheChannel, string(payload)).Err()

	deadline := time.Now().Add(2 * time.Second)
	for {
		c2, _ := cache.Get(ctx, cluster.ID)
		if c2 != c1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("subscriber did not process valid message after malformed ones")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestClientCache_SignatureRebuildOnCredentialChange — if the cluster row's
// fields change BUT the cached entry hasn't expired AND no invalidation
// was published, the cache should rebuild on the next request after the
// TTL expires. We simulate by setting a tiny TTL via direct map mutation.
func TestClientCache_TTLForcesRebuild(t *testing.T) {
	url, _ := newCacheBackedTestServer(t)
	q := newFakeQueries()
	cluster := makeTestCluster(t, url)
	q.setCluster(cluster)

	cache := NewClientCache(q, testCacheEncryptionKey, nil, quietLogger())
	t.Cleanup(cache.Close)

	c1, _ := cache.Get(context.Background(), cluster.ID)

	// Backdate the entry so its age exceeds cacheTTL.
	cache.mu.Lock()
	if entry, ok := cache.pve[cluster.ID]; ok {
		entry.builtAt = time.Now().Add(-cacheTTL - time.Minute)
	}
	cache.mu.Unlock()

	c2, _ := cache.Get(context.Background(), cluster.ID)
	if c1 == c2 {
		t.Errorf("expired entry was not rebuilt; same client returned")
	}
}

// TestClientCache_NilSafe — the cache must tolerate nil receivers and nil
// inputs without panicking. Defensive: many call sites today don't yet
// know how to react if the cache wasn't wired (e.g. the partial-construction
// test scenarios), and the rule is fail-safe rather than fail-loud.
func TestClientCache_NilSafe(t *testing.T) {
	var c *ClientCache
	c.Invalidate(uuid.New())
	c.InvalidatePBS(uuid.New())
	c.InvalidateAll()
	c.PublishInvalidation(context.Background(), CacheKindPVE, uuid.New())
	c.StartSubscriber(context.Background())
	c.Close()

	if _, err := c.Get(context.Background(), uuid.New()); err == nil {
		t.Errorf("Get on nil cache should error, got nil")
	}
	if _, err := c.GetPBS(context.Background(), uuid.New()); err == nil {
		t.Errorf("GetPBS on nil cache should error, got nil")
	}
}

// TestClientCache_DecryptionFailureSurfaces — if the encryption key in the
// cache doesn't match the key used to encrypt the cluster's token secret,
// Get returns an error rather than caching anything bogus.
func TestClientCache_DecryptionFailureSurfaces(t *testing.T) {
	url, _ := newCacheBackedTestServer(t)
	q := newFakeQueries()
	cluster := makeTestCluster(t, url)
	q.setCluster(cluster)

	wrongKey := "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	cache := NewClientCache(q, wrongKey, nil, quietLogger())
	t.Cleanup(cache.Close)

	if _, err := cache.Get(context.Background(), cluster.ID); err == nil {
		t.Fatal("expected decryption error, got nil")
	}

	// And the cache must NOT have stored a partial entry.
	cache.mu.RLock()
	defer cache.mu.RUnlock()
	if _, ok := cache.pve[cluster.ID]; ok {
		t.Errorf("cache stored an entry despite decryption failure")
	}
}

// TestClientCache_ConcurrentGetSinglesByID — N goroutines requesting
// the same cluster simultaneously after a fresh start must all receive
// the SAME *Client and must trigger only one DB lookup. Defends against
// a regression where the singleflight wrapping in Get is removed.
func TestClientCache_ConcurrentGetSinglesByID(t *testing.T) {
	url, _ := newCacheBackedTestServer(t)
	q := newFakeQueries()
	cluster := makeTestCluster(t, url)
	q.setCluster(cluster)

	cache := NewClientCache(q, testCacheEncryptionKey, nil, quietLogger())
	t.Cleanup(cache.Close)

	const goroutines = 16
	results := make([]*Client, goroutines)
	var wg sync.WaitGroup
	wg.Add(goroutines)
	for i := 0; i < goroutines; i++ {
		go func(idx int) {
			defer wg.Done()
			client, err := cache.Get(context.Background(), cluster.ID)
			if err != nil {
				t.Errorf("goroutine %d: Get error %v", idx, err)
				return
			}
			results[idx] = client
		}(i)
	}
	wg.Wait()

	first := results[0]
	if first == nil {
		t.Fatal("first result was nil")
	}
	for i, c := range results {
		if c != first {
			t.Errorf("goroutine %d got a different *Client; singleflight not active", i)
		}
	}
	// Singleflight should collapse to 1 build, but a small number of
	// follow-on calls landing after the build completed will each
	// pass the read-lock fast path and not increment the DB counter.
	// A regression that disables singleflight would push this number
	// up toward 16; cap at 4 as a generous but tight upper bound.
	if got := atomic.LoadInt32(&q.clusterCalls); got > 4 {
		t.Errorf("expected ≤4 GetCluster calls under singleflight, got %d", got)
	}
}

// TestPVESignatureChangesWithCredentials — the signature helper must
// produce different output for any field change. This is a regression
// guard for the defence-in-depth signature comparison in case TTL fires
// long before a missed invalidation.
func TestPVESignatureChangesWithCredentials(t *testing.T) {
	base := db.Cluster{
		ID:                   uuid.New(),
		ApiUrl:               "https://h:8006",
		TokenID:              "user@pam!t",
		TokenSecretEncrypted: "encA",
		TlsFingerprint:       "fpA",
	}
	baseSig := pveSignature(base)

	mutators := []struct {
		name string
		fn   func(*db.Cluster)
	}{
		{"api_url", func(c *db.Cluster) { c.ApiUrl = "https://other:8006" }},
		{"token_id", func(c *db.Cluster) { c.TokenID = "user@pam!other" }},
		{"token_secret", func(c *db.Cluster) { c.TokenSecretEncrypted = "encB" }},
		{"fingerprint", func(c *db.Cluster) { c.TlsFingerprint = "fpB" }},
	}
	for _, m := range mutators {
		t.Run(m.name, func(t *testing.T) {
			mutated := base
			m.fn(&mutated)
			if pveSignature(mutated) == baseSig {
				t.Errorf("signature unchanged after mutating %s", m.name)
			}
		})
	}
}

// TestClientCache_FailsOverToHealthyMember — the API layer used to have no
// failover at all, so a cluster whose api_url node was rebooting (or serving a
// rotated certificate) lost every live Proxmox call while the collector kept
// working through another member. The cache is where that asymmetry is closed,
// so this pins that a client really is built against the substitute.
func TestClientCache_FailsOverToHealthyMember(t *testing.T) {
	newCache := func(t *testing.T, cluster db.Cluster, eps []db.ListNodeEndpointsRow) (*ClientCache, *fakeQueries) {
		t.Helper()
		q := newFakeQueries()
		q.setCluster(cluster)
		q.endpoints = map[uuid.UUID][]db.ListNodeEndpointsRow{cluster.ID: eps}
		cache := NewClientCache(q, testCacheEncryptionKey, nil, quietLogger())
		t.Cleanup(cache.Close)
		return cache, q
	}

	t.Run("offline primary yields a client aimed at a live member", func(t *testing.T) {
		cluster := makeTestCluster(t, "https://10.0.0.1:8006/")
		cluster.TlsFingerprint = "AA:BB"
		cache, q := newCache(t, cluster, []db.ListNodeEndpointsRow{
			{Name: "pve1", Address: "10.0.0.1", SslFingerprint: "AA:BB", Status: "offline"},
			{Name: "pve2", Address: "10.0.0.2", SslFingerprint: "CC:DD", Status: "online"},
		})

		client, err := cache.Get(context.Background(), cluster.ID)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if got := client.baseURL; got != "https://10.0.0.2:8006" {
			t.Errorf("baseURL = %q, want the live member", got)
		}

		// The address alone is not enough. Members present distinct
		// certificates, so a client that took the substitute's URL while
		// keeping the cluster's pin would fail every handshake in production
		// and still pass an assertion on baseURL. The pin lives inside a
		// VerifyPeerCertificate closure, so check the selection that fed it.
		chosen := clusterEndpoint(context.Background(), q, cluster, nil)
		if chosen.TLSFingerprint != "CC:DD" {
			t.Errorf("TLSFingerprint = %q, want the member's own CC:DD", chosen.TLSFingerprint)
		}
	})

	t.Run("healthy primary is still used verbatim", func(t *testing.T) {
		// The failure mode that would matter most: silently redirecting a
		// perfectly good cluster somewhere the operator never configured.
		cluster := makeTestCluster(t, "https://10.0.0.1:8006/")
		cluster.TlsFingerprint = "AA:BB"
		cache, _ := newCache(t, cluster, []db.ListNodeEndpointsRow{
			{Name: "pve1", Address: "10.0.0.1", SslFingerprint: "AA:BB", Status: "online"},
			{Name: "pve2", Address: "10.0.0.2", SslFingerprint: "CC:DD", Status: "online"},
		})

		client, err := cache.Get(context.Background(), cluster.ID)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if got := client.baseURL; got != "https://10.0.0.1:8006" {
			t.Errorf("baseURL = %q, want the configured endpoint", got)
		}
	})
}

// TestClientCache_UnreachableEndpointIsReplaced pins the live failover: a
// request through a cached client that cannot connect drops the entry, and the
// next Get treats that endpoint as offline for unreachableWindow, choosing
// exactly what SelectClusterEndpoint chooses for an offline primary.
func TestClientCache_UnreachableEndpointIsReplaced(t *testing.T) {
	t.Parallel()
	// 127.0.0.3:8006 and 127.0.0.4:8006 refuse; 192.0.2.x is never dialled.
	for _, addr := range []string{"127.0.0.3:8006", "127.0.0.4:8006"} {
		if conn, err := net.Dial("tcp", addr); err == nil {
			_ = conn.Close()
			skipUnlessCI(t, "something listens on %s", addr)
		}
	}
	const primary = "https://127.0.0.3:8006"
	member := func(name, addr, fp, status string) db.ListNodeEndpointsRow {
		return db.ListNodeEndpointsRow{Name: name, Address: addr, SslFingerprint: fp, Status: status}
	}
	setup := func(t *testing.T, apiURL string, eps ...db.ListNodeEndpointsRow) (*ClientCache, uuid.UUID, *time.Time) {
		cluster := makeTestCluster(t, apiURL)
		cluster.TlsFingerprint = "AA:AA"
		q := newFakeQueries()
		q.setCluster(cluster)
		q.endpoints = map[uuid.UUID][]db.ListNodeEndpointsRow{cluster.ID: eps}
		cache := NewClientCache(q, testCacheEncryptionKey, nil, quietLogger())
		now := time.Unix(1_700_000_000, 0)
		cache.now = func() time.Time { return now }
		// Short, so the silent row's dial times out quickly; getAndFail's
		// deadline is far longer, so a dial left unbounded fails that row.
		cache.dialTimeout = 200 * time.Millisecond
		t.Cleanup(cache.Close)
		return cache, cluster.ID, &now
	}
	// getAndFail returns where the next Get points (base URL, pin) and sends a
	// request through that client when it points at a refusing loopback
	// address; a 192.0.2.x one is never dialled.
	getAndFail := func(t *testing.T, cache *ClientCache, id uuid.UUID) (string, string) {
		t.Helper()
		client, err := cache.Get(context.Background(), id)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		cache.mu.RLock()
		sig := strings.Split(cache.pve[id].signature, "|")
		cache.mu.RUnlock()
		if strings.HasPrefix(sig[1], "https://127.") {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = client.do(ctx, "/version", nil)
		}
		return sig[1], sig[2]
	}

	t.Run("selection after a refused request", func(t *testing.T) {
		for _, tt := range []struct {
			name, apiURL string
			eps          []db.ListNodeEndpointsRow
			want         []string // base URL, pin of each successive Get
			silent       bool     // the api_url drops SYNs instead of refusing
		}{
			{"silent member primary", "https://127.0.0.5:8006", []db.ListNodeEndpointsRow{
				member("pve-01", "127.0.0.5", "AA:AA", "online"),
				member("pve-02", "192.0.2.12", "BB:BB", "online"),
			}, []string{"https://127.0.0.5:8006", "AA:AA", "https://192.0.2.12:8006", "BB:BB"}, true},
			{"refused member primary, then a refused alternate", primary, []db.ListNodeEndpointsRow{
				member("pve-01", "127.0.0.3", "AA:AA", "online"),
				member("pve-02", "127.0.0.4", "BB:BB", "online"),
				member("pve-03", "192.0.2.13", "CC:CC", "online"),
			}, []string{primary, "AA:AA", "https://127.0.0.4:8006", "BB:BB", "https://192.0.2.13:8006", "CC:CC"}, false},
			{"a VIP is not a member", "https://127.0.0.3:8006", []db.ListNodeEndpointsRow{
				member("pve-02", "192.0.2.12", "BB:BB", "online"),
			}, []string{primary, "AA:AA", primary, "AA:AA"}, false},
			{"no alternate without a pin, nor one not online", primary, []db.ListNodeEndpointsRow{
				member("pve-01", "127.0.0.3", "AA:AA", "online"),
				member("pve-02", "192.0.2.12", "", "online"),
				member("pve-03", "192.0.2.13", "CC:CC", "unknown"),
			}, []string{primary, "AA:AA", primary, "AA:AA"}, false},
		} {
			t.Run(tt.name, func(t *testing.T) {
				if tt.silent {
					silentListener(t, "127.0.0.5:8006")
				}
				cache, id, _ := setup(t, tt.apiURL, tt.eps...)
				for i := 0; i < len(tt.want); i += 2 {
					if base, pin := getAndFail(t, cache, id); base != tt.want[i] || pin != tt.want[i+1] {
						t.Errorf("Get %d = %s pinned %s, want %s pinned %s", i/2+1, base, pin, tt.want[i], tt.want[i+1])
					}
				}
			})
		}
	})

	t.Run("a cluster with no pin, whose certificate no trusted CA vouches for", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.7:8006")
		if err != nil {
			skipUnlessCI(t, "127.0.0.7:8006 is taken: %v", err)
		}
		srv := httptest.NewUnstartedServer(http.NotFoundHandler())
		_ = srv.Listener.Close()
		srv.Listener = ln
		srv.StartTLS()
		t.Cleanup(srv.Close)
		cache, id, _ := setup(t, "https://127.0.0.7:8006",
			member("pve-01", "127.0.0.7", "AA:AA", "online"), member("pve-02", "192.0.2.12", "BB:BB", "online"))
		q := cache.queries.(*fakeQueries)
		cluster, _ := q.GetCluster(context.Background(), id)
		cluster.TlsFingerprint = ""
		q.setCluster(cluster)
		getAndFail(t, cache, id)
		if base, pin := getAndFail(t, cache, id); base != "https://192.0.2.12:8006" || pin != "BB:BB" {
			t.Errorf("Get = %s pinned %s, want the other member, pinned to its own", base, pin)
		}
	})

	t.Run("after the window the database decides again", func(t *testing.T) {
		cache, id, now := setup(t, primary,
			member("pve-01", "127.0.0.3", "AA:AA", "online"), member("pve-02", "192.0.2.12", "BB:BB", "online"))
		getAndFail(t, cache, id)
		if base, _ := getAndFail(t, cache, id); base != "https://192.0.2.12:8006" {
			t.Fatalf("inside the window Get = %s, want the alternate", base)
		}
		*now = now.Add(unreachableWindow)
		if base, _ := getAndFail(t, cache, id); base != primary {
			t.Errorf("after the window Get = %s, want the primary the database calls online", base)
		}
	})

	t.Run("a held host's failures change nothing", func(t *testing.T) {
		// Nothing to fail over to: the rebuilt client points at the held host.
		cache, id, _ := setup(t, primary, member("pve-01", "127.0.0.3", "AA:AA", "online"))
		getAndFail(t, cache, id)
		held, _ := cache.Get(context.Background(), id)
		_ = held.do(context.Background(), "/version", nil)
		if again, _ := cache.Get(context.Background(), id); again != held {
			t.Error("a failure on a host already held dropped and rebuilt the client")
		}
	})

	t.Run("a stale client's failure leaves the current entry", func(t *testing.T) {
		cache, id, _ := setup(t, primary, member("pve-01", "127.0.0.3", "AA:AA", "online"))
		current, _ := cache.Get(context.Background(), id)
		cache.endpointUnreachable(id, &Client{}, "192.0.2.99")
		if again, _ := cache.Get(context.Background(), id); again != current {
			t.Error("another client's failure dropped the cached one")
		}
	})

	t.Run("an answer is not unreachable", func(t *testing.T) {
		for name, srv := range map[string]*httptest.Server{
			// The pin set below is not this server's certificate.
			"certificate mismatch": httptest.NewTLSServer(http.NotFoundHandler()),
			"HTTP 503": httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusServiceUnavailable)
			})),
		} {
			t.Cleanup(srv.Close)
			cache, id, _ := setup(t, srv.URL)
			first, _ := cache.Get(context.Background(), id)
			if err := first.do(context.Background(), "/version", nil); err == nil {
				t.Fatalf("%s: the request succeeded", name)
			}
			if again, _ := cache.Get(context.Background(), id); again != first || len(cache.unreachable) != 0 {
				t.Errorf("%s dropped the cached client or held its endpoint unreachable", name)
			}
		}
	})
}

// skipUnlessCI skips a test whose fixed loopback addresses are taken on a
// developer machine, and fails it under CI, where they must be free.
func skipUnlessCI(t *testing.T, format string, args ...any) {
	t.Helper()
	if os.Getenv("CI") != "" {
		t.Fatalf(format, args...)
	}
	t.Skipf(format, args...)
}
