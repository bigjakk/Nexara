package backupjobs

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/singleflight"
)

const (
	// DefaultTTL is how long a cluster's answer is fresh. Coverage reads it on
	// every load; a job's own change through this Nexara forgets it at once
	// (Forget), while a guest a job picks up by its all or pool setting shows
	// within this.
	DefaultTTL = 2 * time.Minute
	// maxStale is how long an answer may still be served while a newer one is
	// read, or once newer reads have failed: past it, the cluster's guests
	// read as unknown rather than as an old answer.
	maxStale = 15 * time.Minute
	// failureTTL is how long a failed read stands before the next is tried,
	// so a cluster that does not answer does not hold up every load in turn.
	failureTTL = 30 * time.Second
	// readTimeout bounds one read, which callers asking during it share.
	readTimeout = 20 * time.Second
)

// Cache keeps each cluster's Membership, and has callers that ask during a
// read share it. A nil Cache reads every time.
type Cache struct {
	ttl time.Duration
	now func() time.Time
	// onStore, when set, runs once a read has stored what it found and no
	// caller can join it any longer. Tests wait on it.
	onStore func()

	mu     sync.Mutex
	held   map[uuid.UUID]heldRead
	epochs map[uuid.UUID]uint64 // bumped by Forget
	reads  singleflight.Group
}

// heldRead is a cluster's last answer, and the last read that failed.
type heldRead struct {
	m        Membership
	answered bool      // m is an answer
	at       time.Time // when m was read
	err      error     // the last read's error, nil when it worked
	failedAt time.Time
}

// NewCache returns a cache whose answers are fresh for ttl.
func NewCache(ttl time.Duration) *Cache {
	return &Cache{ttl: ttl, now: time.Now, held: map[uuid.UUID]heldRead{}, epochs: map[uuid.UUID]uint64{}}
}

// Get answers for a cluster:
//   - a fresh answer at once;
//   - an older one, up to maxStale, at once as well, while a read with client
//     replaces it for the callers after;
//   - with none, the read's answer, waiting for it only until ctx is done;
//   - within failureTTL of a failed read, that failure, unless an older
//     answer can still be served.
//
// A read is shared by every caller asking while it runs, so it is no one
// caller's: it runs on its own, bounded by readTimeout, and is kept when it
// ends.
func (c *Cache) Get(ctx context.Context, clusterID uuid.UUID, client Client) (Membership, error) {
	if c == nil {
		return Read(ctx, client)
	}
	now := c.now()
	c.mu.Lock()
	h, held := c.held[clusterID]
	epoch := c.epochs[clusterID]
	c.mu.Unlock()
	usable := held && h.answered && now.Sub(h.at) < maxStale
	if usable && now.Sub(h.at) < c.ttl {
		return h.m, nil
	}
	if held && h.err != nil && now.Sub(h.failedAt) < failureTTL {
		if usable {
			return h.m, nil
		}
		return Membership{}, h.err
	}

	// A Forget during a read moves the key on, so a caller after it does not
	// share the read that began before the change, and that read is not kept.
	key := clusterID.String() + "/" + strconv.FormatUint(epoch, 10)
	reading := c.reads.DoChan(key, func() (any, error) {
		readCtx, cancel := context.WithTimeout(context.Background(), readTimeout)
		defer cancel()
		m, err := Read(readCtx, client)
		c.store(clusterID, epoch, m, err)
		// Kept, so a caller from now on is answered from it, or reads anew:
		// none joins a read that has finished.
		c.reads.Forget(key)
		if c.onStore != nil {
			c.onStore()
		}
		return m, err
	})
	if usable {
		return h.m, nil
	}
	select {
	case r := <-reading:
		if r.Err != nil {
			return Membership{}, r.Err
		}
		m, _ := r.Val.(Membership)
		return m, nil
	case <-ctx.Done():
		return Membership{}, ctx.Err()
	}
}

// store keeps a read's answer, or its failure beside the last answer, unless
// a Forget came after the read began.
func (c *Cache) store(clusterID uuid.UUID, epoch uint64, m Membership, err error) {
	c.mu.Lock()
	if c.epochs[clusterID] == epoch {
		h := c.held[clusterID]
		if err == nil {
			h = heldRead{m: m, answered: true, at: c.now()}
		} else {
			h.err, h.failedAt = err, c.now()
		}
		c.held[clusterID] = h
	}
	c.mu.Unlock()
}

// Forget drops a cluster's answer, after one of its jobs was created, changed
// or deleted, so the next caller waits for a read rather than an old answer.
func (c *Cache) Forget(clusterID uuid.UUID) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.held, clusterID)
	c.epochs[clusterID]++
}
