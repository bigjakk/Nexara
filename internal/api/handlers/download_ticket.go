package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/redis/go-redis/v9"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// Nexara's one mechanism for a download too large to hold in memory.
//
// The SPA authenticates with a bearer header, which a link or an <a download>
// cannot carry, and a long-lived credential must never ride in a URL. So the
// feature's own route, authenticated as any, MINTS a ticket (Mint): 32 random
// bytes, kept in Redis only as a hash for a minute, with the user, the session
// or key that asked, every permission the feature checked, and the feature's
// payload. The browser then navigates to /api/v1/downloads/<ticket> (a hidden
// <a download>, so it streams to disk without the SPA holding the file), and the
// public redeem (Redeem) honours it once.
//
// The ticket is not enough on its own: the mint sets a cookie (downloadBinding,
// the OIDC flow's browser binding) whose secret only the minting browser holds,
// so a ticket copied out of a log, a Referer or a shared link is useless in
// another browser. The redeem takes the ticket from Redis only after the cookie
// matches, then asks again whether the credential is live and every permission
// the mint checked is still granted, so a sign-out or a revoked role in the
// minute between ends it. A feature registers a kind (RegisterKind) whose opener
// returns the body; Go streams it without buffering.

// DownloadPathPrefix is the redeem route's path; the binding cookie lives there.
const DownloadPathPrefix = "/api/v1/downloads/"

const downloadTTL = time.Minute

// maxDownloadRecordLen bounds what one mint parks in Redis.
const maxDownloadRecordLen = 16 << 10

// downloadBinding is set by the mint and read by the redeem.
var downloadBinding = browserBinding{prefix: "nexara_download", path: DownloadPathPrefix, ttl: downloadTTL}

// DownloadCheck is a permission the mint checked and the redeem checks again.
// An empty ScopeType is a global grant.
type DownloadCheck struct {
	Action    string    `json:"action"`
	Resource  string    `json:"resource"`
	ScopeType string    `json:"scope_type,omitempty"`
	ScopeID   uuid.UUID `json:"scope_id,omitempty"`
}

// DownloadGrant is what a kind's opener is given: who the ticket was minted for,
// and the payload the feature's mint stored.
type DownloadGrant struct {
	UserID uuid.UUID
	// APIKeyID is the key the ticket was minted with, when it was: the redeem sets
	// it as the request's key, so the opener's audit row names it as the mint's would.
	APIKeyID uuid.UUID
	Payload  json.RawMessage
}

// DownloadStream is what an opener returns: the body (closed when the browser
// is done or gone), its size or -1, and the file's name.
type DownloadStream struct {
	Body     io.ReadCloser
	Size     int64
	Filename string
}

// DownloadOpener starts a download for a ticket whose checks held. It audits the
// download itself, as the redeem is the only moment the file starts moving.
type DownloadOpener func(c fiber.Ctx, g DownloadGrant) (*DownloadStream, error)

// downloadStore is the part of Redis the tickets use.
type downloadStore interface {
	Set(ctx context.Context, key string, value any, expiration time.Duration) *redis.StatusCmd
	Get(ctx context.Context, key string) *redis.StringCmd
	GetDel(ctx context.Context, key string) *redis.StringCmd
	Incr(ctx context.Context, key string) *redis.IntCmd
	Decr(ctx context.Context, key string) *redis.IntCmd
	Expire(ctx context.Context, key string, expiration time.Duration) *redis.BoolCmd
}

const (
	// maxUserStreams is how many downloads one user may have streaming at once.
	maxUserStreams = 4
	// streamCountTTL ends a count a crashed replica never released.
	streamCountTTL = 30 * time.Minute
)

// downloadBindingSecure is whether the binding cookie is Secure: SECURE_COOKIES
// decides when it says always or never, and only auto reads the request's scheme,
// as the refresh cookie does (there is no configured address to read, unlike the
// SSO flow's redirect URI). The mint records the choice, and the redeem reads only
// the name that choice gives.
func downloadBindingSecure(c fiber.Ctx) bool {
	switch secureCookieMode() {
	case "always":
		return true
	case "never":
		return false
	}
	return c.Scheme() == "https"
}

// countedBody releases the user's stream slot once, when the body closes.
type countedBody struct {
	io.ReadCloser
	release func()
	once    sync.Once
}

func (b *countedBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(b.release)
	return err
}

// downloadAuthz is the part of the RBAC engine a redeem asks.
type downloadAuthz interface {
	HasPermission(ctx context.Context, userID uuid.UUID, action, resource, scopeType string, scopeID uuid.UUID) (bool, error)
	HasGlobalPermission(ctx context.Context, userID uuid.UUID, action, resource string) (bool, error)
}

// DownloadTickets mints and redeems download tickets.
type DownloadTickets struct {
	store downloadStore
	live  CredentialLiveness
	rbac  downloadAuthz
	kinds map[string]DownloadOpener
}

// NewDownloadTickets is the ticket service over Redis, the liveness query and
// the RBAC engine.
func NewDownloadTickets(store downloadStore, live CredentialLiveness, rbac downloadAuthz) *DownloadTickets {
	return &DownloadTickets{store: store, live: live, rbac: rbac, kinds: map[string]DownloadOpener{}}
}

// takeStream counts a stream for user and refuses the one past maxUserStreams.
func (t *DownloadTickets) takeStream(ctx context.Context, user uuid.UUID) (release func(), err error) {
	key := "download-streams:" + user.String()
	n, err := t.store.Incr(ctx, key).Result()
	if err != nil {
		return nil, fiber.NewError(fiber.StatusServiceUnavailable, "Downloads need Redis.")
	}
	release = func() { t.store.Decr(context.Background(), key) }
	if n > maxUserStreams {
		release()
		return nil, fiber.NewError(fiber.StatusTooManyRequests, "Too many downloads are running. Wait for one to finish.")
	}
	t.store.Expire(ctx, key, streamCountTTL)
	return release, nil
}

// RegisterKind names a kind of download and its opener. Called at start-up,
// before any request.
func (t *DownloadTickets) RegisterKind(kind string, open DownloadOpener) {
	t.kinds[kind] = open
}

// downloadRecord is what Redis keeps under the ticket's hash.
type downloadRecord struct {
	Kind      string          `json:"kind"`
	UserID    uuid.UUID       `json:"user_id"`
	SessionID uuid.UUID       `json:"session_id,omitempty"`
	APIKeyID  uuid.UUID       `json:"api_key_id,omitempty"`
	Checks    []DownloadCheck `json:"checks"`
	Binding   string          `json:"binding"`
	Payload   json.RawMessage `json:"payload"`
}

func downloadKey(ticket string) string {
	sum := sha256.Sum256([]byte(ticket))
	return "download:" + hex.EncodeToString(sum[:])
}

func (t *DownloadTickets) allowed(ctx context.Context, user uuid.UUID, checks []DownloadCheck) (bool, error) {
	for _, ch := range checks {
		var ok bool
		var err error
		if ch.ScopeType == "" {
			ok, err = t.rbac.HasGlobalPermission(ctx, user, ch.Action, ch.Resource)
		} else {
			ok, err = t.rbac.HasPermission(ctx, user, ch.Action, ch.Resource, ch.ScopeType, ch.ScopeID)
		}
		if err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

// Mint issues a ticket for the caller of a feature's route, answering
// {ticket, expires_in}. The caller's credential must be live now, and the
// caller must hold every check now; a ticket never carries more than its minter
// held. The ticket is for a kind registered with RegisterKind.
func (t *DownloadTickets) Mint(c fiber.Ctx, kind string, checks []DownloadCheck, payload any) error {
	if t == nil || t.store == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "Downloads need Redis.")
	}
	if _, ok := t.kinds[kind]; !ok {
		return fiber.NewError(fiber.StatusInternalServerError, "Unknown download kind")
	}
	cred, err := LiveCredential(c, t.live)
	if err != nil {
		return err
	}
	userID, _ := c.Locals("user_id").(uuid.UUID)
	if userID == uuid.Nil {
		return fiber.NewError(fiber.StatusUnauthorized, "Authentication required")
	}
	ok, err := t.allowed(c.Context(), userID, checks)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Permission check failed")
	}
	if !ok {
		return fiber.NewError(fiber.StatusForbidden, "Insufficient permissions")
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to start the download")
	}
	ticket, err := auth.GenerateRandomString(32)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to start the download")
	}
	secure := downloadBindingSecure(c)
	secret, record, err := newBinding(secure)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to start the download")
	}
	stored, err := json.Marshal(downloadRecord{
		Kind: kind, UserID: userID, SessionID: cred.SessionID, APIKeyID: cred.APIKeyID,
		Checks: checks, Binding: record, Payload: raw,
	})
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to start the download")
	}
	if len(stored) > maxDownloadRecordLen {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "This download request is too large.")
	}
	if err := t.store.Set(c.Context(), downloadKey(ticket), stored, downloadTTL).Err(); err != nil {
		slog.Warn("download ticket could not be stored", "error", err)
		return fiber.NewError(fiber.StatusServiceUnavailable, "Downloads need Redis.")
	}
	downloadBinding.set(c, ticket, secret, secure)
	return c.JSON(fiber.Map{"ticket": ticket, "expires_in": int(downloadTTL / time.Second)})
}

const downloadGoneMessage = "This download has expired or was already used. Start it again."

// Redeem is GET /api/v1/downloads/:ticket, a public route: the ticket and the
// browser's binding cookie are its credentials. The ticket is looked at first
// and claimed only once the cookie matches, so a copy of the link in another
// browser cannot use it up. Then the credential must still be live and every
// permission the mint checked still granted.
func (t *DownloadTickets) Redeem(c fiber.Ctx, p *apischema.Params) error {
	return t.redeem(c, p.String("ticket"))
}

func (t *DownloadTickets) redeem(c fiber.Ctx, ticket string) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	if t.store == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "Downloads need Redis.")
	}
	key := downloadKey(ticket)
	raw, err := t.store.Get(c.Context(), key).Result()
	if errors.Is(err, redis.Nil) {
		return fiber.NewError(fiber.StatusNotFound, downloadGoneMessage)
	}
	if err != nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "Downloads need Redis.")
	}
	var rec downloadRecord
	if json.Unmarshal([]byte(raw), &rec) != nil {
		return fiber.NewError(fiber.StatusNotFound, downloadGoneMessage)
	}
	if !downloadBinding.matches(c, ticket, rec.Binding) {
		return fiber.NewError(fiber.StatusForbidden, "This download was started in another browser.")
	}
	// Claimed: one redeem wins, whatever happens to it next.
	if _, err := t.store.GetDel(c.Context(), key).Result(); err != nil {
		if errors.Is(err, redis.Nil) {
			return fiber.NewError(fiber.StatusNotFound, downloadGoneMessage)
		}
		return fiber.NewError(fiber.StatusServiceUnavailable, "Downloads need Redis.")
	}
	downloadBinding.spend(c, ticket, rec.Binding)

	live, err := t.live.IsConsoleCredentialLive(c.Context(), db.IsConsoleCredentialLiveParams{
		UserID:    rec.UserID,
		SessionID: nullableDownloadUUID(rec.SessionID),
		ApiKeyID:  nullableDownloadUUID(rec.APIKeyID),
	})
	switch {
	case err != nil:
		return fiber.NewError(fiber.StatusServiceUnavailable, "Service temporarily unavailable")
	case !live:
		return fiber.NewError(fiber.StatusUnauthorized, sessionEndedMessage)
	}
	ok, err := t.allowed(c.Context(), rec.UserID, rec.Checks)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Permission check failed")
	}
	if !ok {
		return fiber.NewError(fiber.StatusForbidden, "Insufficient permissions")
	}
	open, known := t.kinds[rec.Kind]
	if !known {
		return fiber.NewError(fiber.StatusNotFound, downloadGoneMessage)
	}
	release, err := t.takeStream(c.Context(), rec.UserID)
	if err != nil {
		return err
	}
	if rec.APIKeyID != uuid.Nil {
		c.Locals(LocalsAPIKeyID, rec.APIKeyID)
	}
	stream, err := open(c, DownloadGrant{UserID: rec.UserID, APIKeyID: rec.APIKeyID, Payload: rec.Payload})
	if err != nil {
		release()
		return err
	}
	stream.Body = &countedBody{ReadCloser: stream.Body, release: release}
	c.Set(fiber.HeaderContentType, "application/octet-stream")
	c.Set(fiber.HeaderContentDisposition, attachmentDisposition(stream.Filename))
	c.Set("X-Content-Type-Options", "nosniff")
	return c.SendStream(stream.Body, int(stream.Size))
}

func nullableDownloadUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: id != uuid.Nil}
}

// attachmentDisposition is an attachment's header for name: an ASCII fallback
// with anything outside letters, digits and . _ - replaced, and the full name
// as an RFC 5987 UTF-8 value with every other byte percent-encoded, so a name
// can carry neither a quote, a control character nor a line break into the header.
func attachmentDisposition(name string) string {
	name = name[strings.LastIndexAny(name, `/\`)+1:]
	if name == "" {
		name = "download"
	}
	var ascii strings.Builder
	for _, r := range name {
		if r < 0x80 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._- ", r)) {
			ascii.WriteRune(r)
		} else {
			ascii.WriteByte('_')
		}
	}
	var star strings.Builder
	for _, b := range []byte(name) {
		if b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || strings.IndexByte("!#$&+-.^_`|~", b) >= 0 {
			star.WriteByte(b)
		} else {
			fmt.Fprintf(&star, "%%%02X", b)
		}
	}
	return `attachment; filename="` + ascii.String() + `"; filename*=UTF-8''` + star.String()
}
