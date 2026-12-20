package handlers

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"mime/multipart"
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/pvefield"
)

// StorageHandler handles storage pool read endpoints.
//
// Every audit row a storage action writes — here, in storage_templates.go,
// virtio_win.go and vm_import.go — names the storage by its Proxmox id:
// resource_id and details.storage hold the name, and details.node says which
// node a node-scoped action ran on. Never by the storage_pools row the request
// addressed. That row is one node's view of the storage, and the collector
// prunes and re-inserts it (DeleteStaleStoragePools drops a node's rows once it
// has been unseen for the grace window), so the UUID an audit row recorded
// resolves until it doesn't — the vms.id trap again — while the storage id is
// what Proxmox calls the storage on every node. audit_identity_guard_test.go
// fails a row written with the literal type "storage" and keyed any other way;
// it reads literals only, so the virtio-win config save (its type is computed)
// and the collector's insert are outside it, held by their own tests.
type StorageHandler struct {
	queries       *db.Queries
	encryptionKey string
	eventPub      *events.Publisher
	// uploadStall bounds each read of a streamed upload's body; zero means
	// proxmox.UploadStallTimeout (see stallBoundedBody).
	uploadStall time.Duration
}

// SetUploadStall replaces the bound on each read of a streamed upload's body;
// tests shorten it.
func (h *StorageHandler) SetUploadStall(d time.Duration) { h.uploadStall = d }

func (h *StorageHandler) uploadStallTimeout() time.Duration {
	if h.uploadStall == 0 {
		return proxmox.UploadStallTimeout
	}
	return h.uploadStall
}

// NewStorageHandler creates a new storage handler.
func NewStorageHandler(queries *db.Queries, encryptionKey string, eventPub *events.Publisher) *StorageHandler {
	return &StorageHandler{queries: queries, encryptionKey: encryptionKey, eventPub: eventPub}
}

type storageResponse struct {
	ID        uuid.UUID `json:"id"`
	ClusterID uuid.UUID `json:"cluster_id"`
	NodeID    uuid.UUID `json:"node_id"`
	Storage   string    `json:"storage"`
	Type      string    `json:"type"`
	Content   string    `json:"content"`
	Active    bool      `json:"active"`
	Enabled   bool      `json:"enabled"`
	Shared    bool      `json:"shared"`
	Total     int64     `json:"total"`
	Used      int64     `json:"used"`
	Avail     int64     `json:"avail"`

	LastSeenAt time.Time `json:"last_seen_at"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func toStorageResponse(s db.StoragePool) storageResponse {
	return storageResponse{
		ID:         s.ID,
		ClusterID:  s.ClusterID,
		NodeID:     s.NodeID,
		Storage:    s.Storage,
		Type:       s.Type,
		Content:    s.Content,
		Active:     s.Active,
		Enabled:    s.Enabled,
		Shared:     s.Shared,
		Total:      s.Total,
		Used:       s.Used,
		Avail:      s.Avail,
		LastSeenAt: s.LastSeenAt,
		CreatedAt:  s.CreatedAt,
		UpdatedAt:  s.UpdatedAt,
	}
}

type storageContentResponse struct {
	Volid   string `json:"volid"`
	Format  string `json:"format"`
	Size    int64  `json:"size"`
	CTime   int64  `json:"ctime"`
	Content string `json:"content"`
	VMID    int    `json:"vmid,omitempty"`

	// As Proxmox's Content views show them, to whoever may list the storage
	// (Datastore.Audit there; view:storage here): a guest volume's kind, a
	// linked clone's base, the estimate that stands for an unknown size, the
	// space used, and a backup's notes (first line), protection, encryption
	// and last verification (ok or failed; the last two from PBS only).
	VType           string `json:"vtype,omitempty"`
	Parent          string `json:"parent,omitempty"`
	ApproximateSize *int64 `json:"approximate_size,omitempty"`
	Used            int64  `json:"used,omitempty"`
	Notes           string `json:"notes,omitempty"`
	Protected       bool   `json:"protected,omitempty"`
	Encrypted       bool   `json:"encrypted,omitempty"`
	VerifyState     string `json:"verify_state,omitempty"`
	// The key's fingerprint, when PBS names one (Proxmox's "Key fingerprint" tooltip),
	// and when the last verification task started (epoch seconds).
	EncryptionFingerprint string `json:"encryption_fingerprint,omitempty"`
	VerifiedAt            int64  `json:"verified_at,omitempty"`
}

// keyFingerprintPattern is what Proxmox's GUI takes for a fingerprint in the
// encrypted field (Utils.js render_backup_encryption); anything else, "1"
// included, is an encrypted backup with no key to name.
var keyFingerprintPattern = regexp.MustCompile(`^[a-fA-F0-9]{2}:`)

// newStorageContentResponse is one listed volume as the content route answers it.
func newStorageContentResponse(item proxmox.StorageContent) storageContentResponse {
	r := storageContentResponse{
		Volid:     item.Volid,
		Format:    item.Format,
		Size:      int64(item.Size),
		CTime:     int64(item.CTime),
		Content:   item.Content,
		VMID:      int(item.VMID),
		VType:     item.VType,
		Parent:    item.Parent,
		Used:      int64(item.Used),
		Notes:     item.Notes,
		Protected: bool(item.Protected),
		// The key's fingerprint, or "1" (PBS); Proxmox's BackupView shows Yes or No.
		Encrypted: item.Encrypted != "" && item.Encrypted != "0",
	}
	if item.ApproximateSize != nil {
		size := int64(*item.ApproximateSize)
		r.ApproximateSize = &size
	}
	if keyFingerprintPattern.MatchString(string(item.Encrypted)) {
		r.EncryptionFingerprint = string(item.Encrypted)
	}
	if item.Verification != nil {
		r.VerifyState = item.Verification.State
		if t, ok := proxmox.UPIDStartTime(item.Verification.UPID); ok {
			r.VerifiedAt = t
		}
	}
	return r
}

type uploadResponse struct {
	UPID   string `json:"upid"`
	Status string `json:"status"`
}

type deleteContentResponse struct {
	UPID   string `json:"upid"`
	Status string `json:"status"`
}

// ListByCluster handles GET /api/v1/clusters/:cluster_id/storage.
func (h *StorageHandler) ListByCluster(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	pools, err := h.queries.ListStoragePoolsByCluster(c.Context(), clusterID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list storage pools")
	}

	// `pool`, not `p`: the handler's own p is the *apischema.Params, and a
	// loop variable that shadows it is the name registry_paramkey_guard_test
	// scans for.
	resp := make([]storageResponse, len(pools))
	for i, pool := range pools {
		resp[i] = toStorageResponse(pool)
	}

	return RespondItems(c, resp)
}

// GetContent handles GET /api/v1/clusters/:cluster_id/storage/:storage_id/content.
func (h *StorageHandler) GetContent(c fiber.Ctx, p *apischema.Params) error {
	pool, pxClient, err := h.resolveStorage(c, p)
	if err != nil {
		return err
	}

	node, err := h.queries.GetNode(c.Context(), pool.NodeID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to get node for storage pool")
	}

	items, err := pxClient.GetStorageContent(c.Context(), node.Name, pool.Storage)
	if err != nil {
		return mapProxmoxError(err)
	}

	resp := make([]storageContentResponse, len(items))
	for i, item := range items {
		resp[i] = newStorageContentResponse(item)
	}

	return RespondItems(c, resp)
}

// uploadContentAllowed reports whether a caller holding the given cluster-scoped grants may
// upload the given content type. ISO/CT-template uploads are a storage-management action;
// OVA (import) uploads are permitted for either manage:storage or manage:vm_import. The
// decision is isolated here so its security-load-bearing branches are unit-tested and stay
// correct across refactors of the streaming multipart loop that calls it.
func uploadContentAllowed(content string, canStorage, canImport bool) bool {
	switch content {
	case "iso", "vztmpl":
		return canStorage
	case "import":
		return canStorage || canImport
	default:
		return false
	}
}

// ParseMultipartContentType reports whether a Content-Type names a multipart
// body — the kind UploadFile streams — and, when it does, the parameters it
// carries, the boundary among them: mime.ParseMediaType reads it without an
// error, and the media type, which it returns in lower case, begins
// "multipart/".
//
// UploadFile asks it of every upload, and the api package asks it too, to
// decide which bodies the server's bounds on a request body — the body read
// deadline, the 10 MiB body-size guard and the refusal of chunked bodies —
// leave to this handler (isStreamedUpload). One function for both, so the
// server never exempts a body this handler would not stream, nor bounds one
// it would.
func ParseMultipartContentType(contentType string) (params map[string]string, ok bool) {
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil || !strings.HasPrefix(mediaType, "multipart/") {
		return nil, false
	}
	return params, true
}

// UploadFile handles POST /api/v1/clusters/:cluster_id/storage/:storage_id/upload.
//
// This handler uses streaming multipart parsing to avoid buffering the entire
// file in memory. With StreamRequestBody enabled on the server, fasthttp
// provides a body stream for every request that has a body, whatever
// BodyLimit is. We parse the multipart stream directly and pipe the file part
// to Proxmox.
//
// The frontend must send form fields in order: content, filesize,
// checksum-algorithm and checksum (both or neither), file. A field after the
// file is never read.
func (h *StorageHandler) UploadFile(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	// The route declares Permissions{Deferred} and installs no middleware, so
	// this IS the gate. Coarse first: ISO/CT-template uploads require
	// manage:storage; OVA (import) uploads are also reachable with
	// manage:vm_import. The exact content type only arrives inside the
	// multipart stream, so resolve both grants up front and enforce
	// per-content below.
	canStorage, err := hasClusterPerm(c, "manage", "storage", clusterID)
	if err != nil {
		return err
	}
	canImport, err := hasClusterPerm(c, "manage", "vm_import", clusterID)
	if err != nil {
		return err
	}
	if !canStorage && !canImport {
		return fiber.NewError(fiber.StatusForbidden, "Insufficient permissions")
	}

	pool, pxClient, err := h.resolveStorage(c, p)
	if err != nil {
		return err
	}

	node, err := h.queries.GetNode(c.Context(), pool.NodeID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to get node for storage pool")
	}

	// Parse the multipart boundary from the Content-Type header.
	params, ok := ParseMultipartContentType(c.Get("Content-Type"))
	if !ok {
		return fiber.NewError(fiber.StatusBadRequest, "Expected multipart form data")
	}
	boundary := params["boundary"]
	if boundary == "" {
		return fiber.NewError(fiber.StatusBadRequest, "Missing multipart boundary")
	}

	// Get the body stream. Under StreamRequestBody fasthttp provides one for
	// every request with a body — at most 8 KiB prefetched, the rest still on
	// the connection. It is nil only when there is none to read: a request
	// with no body framing, or one whose stream c.Body() already drained, and
	// then the in-memory buffer is all there is.
	// Fiber v3: the underlying fasthttp.RequestCtx is c.RequestCtx() (c.Context()
	// now returns the Go context.Context).
	bodyStream := c.RequestCtx().RequestBodyStream()
	if bodyStream == nil {
		bodyStream = bytes.NewReader(c.Body())
	} else if conn := c.RequestCtx().Conn(); conn != nil {
		bodyStream = stallBoundedBody{r: bodyStream, conn: conn, stall: h.uploadStallTimeout()}
	}

	mr := multipart.NewReader(bodyStream, boundary)

	var uploadContent string
	var fileSize int64
	var checksum proxmox.UploadChecksum

	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			if isReadTimeout(err) {
				return uploadStalledInBrowser(h.uploadStallTimeout())
			}
			return fiber.NewError(fiber.StatusBadRequest, "Failed to parse multipart form")
		}

		switch part.FormName() {
		case "content":
			val, _ := io.ReadAll(io.LimitReader(part, 64))
			uploadContent = strings.TrimSpace(string(val))

		case "filesize":
			val, _ := io.ReadAll(io.LimitReader(part, 32))
			fileSize, _ = strconv.ParseInt(strings.TrimSpace(string(val)), 10, 64)

		case "checksum-algorithm":
			val, _ := io.ReadAll(io.LimitReader(part, 64))
			checksum.Algorithm = strings.TrimSpace(string(val))

		case "checksum":
			// A sha512 digest is 128 hex digits; UploadToStorage refuses one
			// without its algorithm, before any of the file is sent.
			val, _ := io.ReadAll(io.LimitReader(part, 1024))
			checksum.Value = strings.TrimSpace(string(val))

		case "file":
			filename := filepath.Base(part.FileName())
			// Rejected here rather than after the upload lands, so we never
			// create a volume whose id the delete endpoint would refuse.
			if err := proxmox.ValidateStorageFilename(filename); err != nil {
				return mapProxmoxError(err)
			}
			switch uploadContent {
			case "iso", "vztmpl", "import":
				// valid content type
			default:
				return fiber.NewError(fiber.StatusBadRequest, "content must be 'iso', 'vztmpl', or 'import'")
			}
			// Per-content permission enforcement (see uploadContentAllowed). This runs before
			// any byte is streamed to Proxmox — a manage:vm_import-only caller cannot upload
			// an ISO/CT-template, only an OVA (import).
			if !uploadContentAllowed(uploadContent, canStorage, canImport) {
				return fiber.NewError(fiber.StatusForbidden, "Insufficient permissions")
			}
			if fileSize <= 0 {
				return fiber.NewError(fiber.StatusBadRequest, "filesize field is required before file")
			}

			// Wrap the part reader in a large buffer to reduce syscalls.
			// multipart.Part does byte-level boundary scanning; buffering
			// amortises that overhead across 256KB chunks.
			bufferedPart := bufio.NewReaderSize(part, 256*1024)

			// Stream the file part directly to Proxmox without buffering.
			upid, uploadErr := pxClient.UploadToStorage(c.Context(), node.Name, pool.Storage, uploadContent, filename, checksum, bufferedPart, fileSize)
			if uploadErr != nil {
				return mapUploadError(uploadErr, h.uploadStallTimeout())
			}

			TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
				ClusterID:    pool.ClusterID,
				Node:         node.Name,
				ResourceType: "storage",
				ResourceID:   pool.Storage,
				ResourceName: pool.Storage,
				Action:       "upload",
				UPID:         upid,
				Description:  "Upload " + filename,
				Extra:        map[string]any{"storage": pool.Storage, "filename": filename},
			})

			return c.JSON(uploadResponse{
				UPID:   upid,
				Status: "dispatched",
			})

		default:
			// Discard unknown form fields.
			_, _ = io.Copy(io.Discard, part)
		}
	}

	return fiber.NewError(fiber.StatusBadRequest, "No file provided in upload")
}

// stallBoundedBody is the upload's body stream with each read bounded at stall
// from when it starts. closeConnectionsLeftMidBody (internal/api) arms no read
// deadline for a streamed upload, since an ISO streams for as long as it takes;
// this bounds a browser that stops sending instead, so a read of the stream
// cannot be held open for ever: proxmox.Client's upload waits for its read in
// progress before it returns, and the handler must return for fasthttp to
// recycle the stream. A read the deadline cuts leaves the stream attached, so
// the connection is closed after the answer.
type stallBoundedBody struct {
	r     io.Reader
	conn  net.Conn
	stall time.Duration
}

func (b stallBoundedBody) Read(p []byte) (int, error) {
	_ = b.conn.SetReadDeadline(time.Now().Add(b.stall))
	return b.r.Read(p)
}

func isReadTimeout(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

func uploadStalledInBrowser(stall time.Duration) error {
	return fiber.NewError(fiber.StatusRequestTimeout, fmt.Sprintf(
		"Upload stopped: no data arrived from the browser for %s. Upload the file again.", stallWords(stall)))
}

// stallWords says a stall bound in plain words: "2 minutes".
func stallWords(d time.Duration) string {
	if d >= time.Minute && d%time.Minute == 0 {
		return fmt.Sprintf("%d minutes", d/time.Minute)
	}
	return d.String()
}

// mapUploadError answers a failed streamed upload. A stall or a broken read of
// the browser's body is not Proxmox failing, so it does not get
// mapProxmoxError's "Failed to connect to Proxmox".
func mapUploadError(err error, stall time.Duration) error {
	switch {
	case errors.Is(err, proxmox.ErrUploadStalled):
		return fiber.NewError(fiber.StatusBadGateway, fmt.Sprintf(
			"Upload stopped: Proxmox took no data for %s. Check the network between Nexara and Proxmox, "+
				"then upload the file again.", stallWords(proxmox.UploadStallTimeout)))
	case errors.Is(err, proxmox.ErrUploadBodyRead) && isReadTimeout(err):
		return uploadStalledInBrowser(stall)
	case errors.Is(err, proxmox.ErrUploadBodyRead):
		return fiber.NewError(fiber.StatusBadRequest,
			"Upload stopped before the whole file arrived. Upload the file again.")
	}
	return mapProxmoxError(err)
}

// DeleteContent handles DELETE /api/v1/clusters/:cluster_id/storage/:storage_id/content/:volume.
func (h *StorageHandler) DeleteContent(c fiber.Ctx) error {
	clusterID, err := clusterIDFromParam(c)
	if err != nil {
		return err
	}
	// Still hand-placed, and it has to be: this is the one storage route the
	// registry cannot declare, because its volume id is a greedy wildcard
	// segment (see registerStorageEndpoints in internal/api/registry_storage.go).
	if err := requireClusterPerm(c, "delete", "storage", clusterID); err != nil {
		return err
	}

	pool, pxClient, err := h.resolveStorageLegacy(c)
	if err != nil {
		return err
	}

	node, err := h.queries.GetNode(c.Context(), pool.NodeID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to get node for storage pool")
	}

	rawVolume := c.Params("*")
	if rawVolume == "" {
		return fiber.NewError(fiber.StatusBadRequest, "volume is required")
	}
	volume, err := url.PathUnescape(rawVolume)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid volume ID")
	}

	if err := contentDeleteRefusal(c.Context(), volume, pool.Shared, pool.NodeID,
		func(ctx context.Context, vmid int32) (db.Vm, error) {
			return h.queries.GetVMByClusterAndVmid(ctx, db.GetVMByClusterAndVmidParams{ClusterID: pool.ClusterID, Vmid: vmid})
		}); err != nil {
		return err
	}

	log.Printf("DELETE storage content: node=%s storage=%s volume=%q", node.Name, pool.Storage, volume)
	upid, err := pxClient.DeleteStorageContent(c.Context(), node.Name, pool.Storage, volume)
	if err != nil {
		log.Printf("DELETE storage content error: %v", err)
		return mapProxmoxError(err)
	}

	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    pool.ClusterID,
		Node:         node.Name,
		ResourceType: "storage",
		ResourceID:   pool.Storage,
		ResourceName: pool.Storage,
		Action:       "delete_content",
		UPID:         upid,
		Description:  "Delete " + volume,
		Extra:        map[string]any{"storage": pool.Storage, "volume": volume},
	})

	return c.JSON(deleteContentResponse{
		UPID:   upid,
		Status: "dispatched",
	})
}

// storageConfigResponse wraps the Proxmox storage config for frontend consumption.
//
// Build it with newStorageConfigResponse — never with a bare composite literal.
// The constructor is the one place the write-only credentials are dropped, and
// TestGuard_StorageConfigResponseHasOneConstructor
// (proxmox_read_credentials_test.go) fails if any other function declaration
// in the package, tests aside, writes a composite literal whose type is
// spelled storageConfigResponse.
type storageConfigResponse struct {
	proxmox.StorageConfig
	// Other is the section's keys no field models, shown read-only: for a type
	// without a form, with the rest; for one with a form, below it. Credential-
	// looking keys are never in it.
	Other map[string]string `json:"other,omitempty"`
}

// credentialish are the substrings that make a json field name look like it carries something a caller
// could authenticate with. Deliberately broad: a false positive costs one keptFields line with a
// reason, a false negative is a published secret. It cannot catch a credential whose name says
// nothing: proxmox.ACMEPlugin.Data (DNS provider credentials, blanked by hand in acme.go) and
// proxmox.AccessDomain.TFA (a realm's two-factor string, Yubico API key and all; now reduced to its
// type by the client and accessDomainForRead, and pinned by TestAccessDomainFieldSet, since
// readStructs cannot list a struct with no credential-shaped field). Its second consumer,
// TestGuard_CredentialBearingTypesRedactTheirRenderings, reads it too: one vocabulary, not two.
var credentialish = []string{
	"password", "passwd", "pass", "token", "secret", "key", "keyring", "passphrase",
	"credential", "pubkey", "privkey", "psk", "apitoken", "ticket", "salt",
	"auth", "cert", "fingerprint",
}

func isCredentialish(jsonName string) bool {
	lower := strings.ToLower(jsonName)
	for _, needle := range credentialish {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

// mayHoldSecret reports whether a storage key could carry a credential: the shared
// credentialish vocabulary, minus skip-cert-verification, a plain flag that "cert" matches.
func mayHoldSecret(key string) bool {
	return key != "skip-cert-verification" && isCredentialish(key)
}

// storageSectionMasks reports whether newStorageConfigResponse withholds a value of this section.
func storageSectionMasks(cfg proxmox.StorageConfig) bool {
	if cfg.Password != "" || cfg.Keyring != "" {
		return true
	}
	if cfg.Type != "pbs" && (cfg.EncryptionKey != "" || cfg.MasterPubkey != "" || cfg.FingerprintPBS != "") {
		return true
	}
	for k := range cfg.Other {
		if mayHoldSecret(k) {
			return true
		}
	}
	return false
}

// withholdDigestWhenAnySectionMasks drops the digest of a read when any section of storage.cfg
// withholds a value: the digest covers the whole file (Config.pm), so an unmasked store's read would
// otherwise let a guess at another store's withheld value be checked offline. A list that could not be
// read (listErr), or one of a file changed since the read (another digest), fails closed.
func withholdDigestWhenAnySectionMasks(resp *storageConfigResponse, all []proxmox.StorageConfig, listErr error) {
	if resp.Digest == "" {
		return
	}
	if listErr != nil {
		resp.Digest = ""
		return
	}
	for _, s := range all {
		if storageSectionMasks(s) || s.Digest != resp.Digest {
			resp.Digest = ""
			return
		}
	}
}

// newStorageConfigResponse is the body of GET .../storage/:storage_id/config,
// with password and keyring blanked — the same rule metric_servers.go applies
// to the InfluxDB token, and the same reason: the route is gated on
// view:storage, which every built-in Viewer holds.
//
// password (cifs, pbs, esxi) and keyring (rbd, cephfs) are blanked as defence
// in depth, not because Proxmox returns them. Each plugin lists them among its
// sensitive-properties (pve-storage 8.3.5 on; before that Config.pm
// hard-coded the same keys), API2/Storage/Config.pm extracts those before the
// section is written, and the plugin keeps them under /etc/pve/priv — so the
// storage.cfg section this read returns should never carry either. Blanking
// costs nothing on a GET the editor round-trips, because both halves already
// treat an absent value as "leave the stored one alone": storagePluginForm
// drops an empty value rather than sending it, EditStorageDialog submits a
// loaded field only when its value differs from the one it loaded, and it
// never loads the keyring at all — that field starts empty and is sent only
// when the operator types one. They are `omitempty`, so blanking drops the key
// rather than publishing an empty string that reads as "there is no password
// set".
//
// Deliberately NOT blanked:
//
//   - encryption-key (pbs) is the key's FINGERPRINT on this read, not the key.
//     PBSPlugin's add and update hooks store the key itself under
//     /etc/pve/priv and write `$decoded_key->{fingerprint} || 1` into
//     storage.cfg (pve-storage src/PVE/Storage/PBSPlugin.pm), and the edit
//     dialog shows it as the sign that client-side encryption is on. An
//     earlier version blanked it, which dropped that signal and protected
//     nothing.
//   - fingerprint is the PBS server's TLS certificate fingerprint, which the
//     edit dialog reads and shows, and master-pubkey is a PUBLIC key (stored as
//     1 in storage.cfg once set) — PBS encrypts a copy of the backup key to it
//     so the private half can recover it.
func newStorageConfigResponse(cfg proxmox.StorageConfig) storageConfigResponse {
	masked := storageSectionMasks(cfg)
	cfg.Password = ""
	cfg.Keyring = ""
	// Only a pbs storage has a key of its own on this read; a plugin that reuses
	// the name must not hand one out.
	if cfg.Type != "pbs" {
		cfg.EncryptionKey = ""
		cfg.MasterPubkey = ""
		cfg.FingerprintPBS = ""
	}
	// Every other key Proxmox returned (Config.pm read: the plugin's keys, a
	// third-party plugin's too), less those that look like a credential.
	var other map[string]string
	for k, v := range cfg.Other {
		if mayHoldSecret(k) {
			continue
		}
		if other == nil {
			other = map[string]string{}
		}
		other[k] = v
	}
	// A read that withheld a value withholds the digest too: it is the SHA-1 of
	// storage.cfg, which every view:storage reader can otherwise rebuild, so
	// handed out it would let a guess at the withheld value be checked offline.
	// The editor then saves without one, which Proxmox accepts.
	if masked {
		cfg.Digest = ""
	}
	return storageConfigResponse{StorageConfig: cfg, Other: other}
}

// StorageTypes are the Proxmox storage plugin types POST
// /clusters/:cluster_id/storage accepts, in the order the storage dialog
// offers them.
//
// These are the built-in types the dialog has a form for. The route's `type`
// is not an enum of them: a third-party plugin Proxmox lists (origin custom)
// is accepted too, which storageWriteClient checks against Proxmox itself.
var StorageTypes = []string{
	"dir", "btrfs", "nfs", "cifs", "glusterfs",
	"lvm", "lvmthin", "zfspool", "zfs",
	"iscsi", "nvmeof", "iscsidirect", "rbd", "cephfs", "pbs",
}

// StorageDownloadContents are the content kinds POST
// .../storage/:storage_id/download-url accepts. Exported for the same
// reason, and it is the same three the upload route's per-content
// permission decision switches on (see uploadContentAllowed).
var StorageDownloadContents = []string{"iso", "vztmpl", "import"}

// nodeStorageResponse is one storage as GET .../nodes/:node_name/storage
// answers it: its status on the node and, asked with format, the formats a new
// volume on it may take and whether a volume is picked from those that exist.
type nodeStorageResponse struct {
	Storage        string                  `json:"storage"`
	Type           string                  `json:"type"`
	Content        string                  `json:"content"`
	Enabled        bool                    `json:"enabled"`
	Active         bool                    `json:"active"`
	Shared         bool                    `json:"shared"`
	Total          int64                   `json:"total"`
	Used           int64                   `json:"used"`
	Avail          int64                   `json:"avail"`
	Formats        *proxmox.StorageFormats `json:"formats,omitempty"`
	SelectExisting bool                    `json:"select_existing,omitempty"`
}

// ListNodeStorage handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/storage:
// the storages the node sees, filtered as Proxmox's GET /nodes/{node}/storage
// filters them, which also leaves out the ones the token may not audit.
func (h *StorageHandler) ListNodeStorage(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	q := proxmox.NodeStorageQuery{Content: p.String("content"), Target: p.String("target_node")}
	q.Enabled, _ = p.OptBool("enabled")
	q.Format, _ = p.OptBool("format")
	pxClient, err := CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
	if err != nil {
		return err
	}
	storages, err := pxClient.ListNodeStorage(c.Context(), p.String("node_name"), q)
	if err != nil {
		return mapProxmoxError(err)
	}
	resp := make([]nodeStorageResponse, len(storages))
	for i, s := range storages {
		resp[i] = nodeStorageResponse{
			Storage: s.Storage, Type: s.Type, Content: s.Content,
			Enabled: s.Enabled != 0, Active: s.Active != 0, Shared: s.Shared != 0,
			Total: s.Total, Used: s.Used, Avail: s.Avail,
			Formats: s.Formats, SelectExisting: s.SelectExisting,
		}
	}
	return RespondItems(c, resp)
}

// GetConfig handles GET /api/v1/clusters/:cluster_id/storage/:storage_id/config.
// Returns the Proxmox-level storage configuration (paths, servers, etc.).
func (h *StorageHandler) GetConfig(c fiber.Ctx, p *apischema.Params) error {
	pool, pxClient, err := h.resolveStorage(c, p)
	if err != nil {
		return err
	}

	cfg, err := pxClient.GetStorageConfig(c.Context(), pool.Storage)
	if err != nil {
		return mapStorageMissingError(pool.Storage, err)
	}

	resp := newStorageConfigResponse(*cfg)
	if resp.Digest != "" {
		all, listErr := pxClient.ListStorageConfigs(c.Context())
		withholdDigestWhenAnySectionMasks(&resp, all, listErr)
	}
	return c.JSON(resp)
}

// iscsiTargetResponse is one discovered target from an iSCSI portal scan.
type iscsiTargetResponse struct {
	Target string `json:"target"`
	Portal string `json:"portal"`
}

// ScanISCSI handles GET /api/v1/clusters/:cluster_id/scan/iscsi?portal=.
// It runs Proxmox's iSCSI discovery against the portal so the Add Storage dialog
// can offer the advertised target IQNs instead of making the operator type one,
// mirroring the PVE GUI's target dropdown.
//
// Discovery makes the node open an outbound connection to a caller-supplied
// address (an SSRF-shaped primitive), so it is gated on manage:storage — the same
// bar as creating the storage it precedes — not the lower view:storage.
//
// The scan runs from any online node. Which node answers doesn't change the
// result, but reachability is not guaranteed on a segmented network — a portal
// only some nodes can see reports no targets, and manual entry stays available
// for exactly that case.
func (h *StorageHandler) ScanISCSI(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	// Trimmed here rather than in the schema: apischema does not normalize a
	// plain string, and ValidateISCSIPortal owns the rest of the rule — no
	// whitespace, no control characters, no "/?#".
	portal := strings.TrimSpace(p.String("portal"))
	if err := proxmox.ValidateISCSIPortal(portal); err != nil {
		return mapProxmoxError(err)
	}

	pxClient, nodeName, err := h.resolveOnlineNode(c, clusterID)
	if err != nil {
		return err
	}

	targets, err := pxClient.ScanISCSI(c.Context(), nodeName, portal)
	if err != nil {
		return mapProxmoxError(err)
	}

	resp := make([]iscsiTargetResponse, len(targets))
	for i, t := range targets {
		resp[i] = iscsiTargetResponse{Target: t.Target, Portal: t.Portal}
	}
	return RespondItems(c, resp)
}

// storagePluginForm flattens a validated `params` object into the Proxmox
// form fields a storage create or update sends.
//
// "storage" and "type" are dropped because both bodies name them
// separately (and Proxmox marks the backend-identifying options of several
// plugins fixed, refusing a PUT that carries them). An EMPTY value is
// dropped rather than sent, which is what the storage dialog relies on to
// mean "leave this setting alone" — sending "" would clear it instead.
func storagePluginForm(params map[string]string) url.Values {
	form := url.Values{}
	for k, v := range params {
		if k != "storage" && k != "type" && v != "" {
			form.Set(k, v)
		}
	}
	return form
}

// storageWriteResponse is the body of a successful storage create or update.
type storageWriteResponse struct {
	Status  string `json:"status"`
	Storage string `json:"storage"`
	// GeneratedEncryptionKey is the PBS client encryption key Proxmox generated
	// for this request's encryption-key=autogen, and it is absent from every
	// other response — including one for a request that carried a key of its
	// own. It is the operator's one chance to take a copy. Nexara keeps none:
	// not in the database, the audit row, an event or a log line. Proxmox keeps
	// it only on the cluster, so without a copy the backups encrypted with it
	// cannot be restored if the cluster is lost.
	GeneratedEncryptionKey string `json:"generated_encryption_key,omitempty"`
}

// respondStorageWrite writes a create or update response. One that carries a
// generated key is marked no-store, so that no cache between Nexara and the
// operator keeps a copy of the one response the key is handed over in.
func respondStorageWrite(c fiber.Ctx, status int, resp storageWriteResponse) error {
	if resp.GeneratedEncryptionKey != "" {
		c.Set(fiber.HeaderCacheControl, "no-store")
	}
	return c.Status(status).JSON(resp)
}

// encryptionKeyChange says in words what a storage write did to a PBS
// encryption key — "generated", "supplied" or "removed" — or "" when it did
// not touch one. It is what the audit row records instead of the key:
// view:audit is granted to every Viewer by default, and a key the operator
// supplied is as much the whole secret as one Proxmox generated.
//
// Only a pbs storage has a key to touch, and for any other type the row must
// not claim a key changed. A Proxmox before pve-storage 8.3.5 takes
// encryption-key from a write to any storage type and drops it:
// API2/Storage/Config.pm extracted one hard-coded sensitive-property list for
// every type, and of the built-in plugins only PBSPlugin's hooks read the key.
// A current one refuses it for the other built-in types, which all declare
// their own sensitive-properties, but still takes and drops it for a plugin
// that declares none (the fallback in sensitive_properties, pve-storage
// src/PVE/Storage/Plugin.pm).
func encryptionKeyChange(storageType string, form url.Values, deleteOptions []string) string {
	switch {
	case storageType != "pbs":
		return ""
	case slices.Contains(deleteOptions, "encryption-key"):
		return "removed"
	case !form.Has("encryption-key"):
		return ""
	case form.Get("encryption-key") == proxmox.PBSEncryptionKeyAutogen:
		return "generated"
	default:
		return "supplied"
	}
}

// Create handles POST /api/v1/clusters/:cluster_id/storage.
//
// Its permission is Deferred (storageCreateDeferredReason): manage:storage on
// the cluster in the path, then, for a pbs_server_id, the server's own grants,
// which pbsSourceSettings checks.
func (h *StorageHandler) Create(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	if err := requireClusterPerm(c, "manage", "storage", clusterID); err != nil {
		return err
	}

	// The schema's storage-id format refuses an empty name and its pattern bounds
	// the type's spelling; whether the type exists is storageWriteClient's check.
	storage, storageType := p.String("storage"), p.String("type")
	params, err := stringMap("params", p.Object("params"))
	if err != nil {
		return err
	}

	form := storagePluginForm(params)
	if err := requireStoragePrunePerm(c, clusterID, form); err != nil {
		return err
	}
	var pxClient *proxmox.Client
	pbsServerID, fromPBSServer := p.OptString("pbs_server_id")
	if fromPBSServer {
		pbsID, err := parseParamUUID(pbsServerID)
		if err != nil {
			return err
		}
		settings, cluster, err := h.pbsSourceSettings(c, clusterID, pbsID, storageType, form)
		if err != nil {
			return err
		}
		for k := range settings {
			form.Set(k, settings.Get(k))
		}
		// The stored token goes only to the URL and pinned certificate the
		// pairing was checked against (see pbsSourceSettings).
		if pxClient, err = clusterRowClient(cluster, h.encryptionKey, time.Minute); err != nil {
			return err
		}
	} else if pxClient, err = h.createProxmoxClient(c, clusterID); err != nil {
		return err
	}
	form.Set("storage", storage)
	form.Set("type", storageType)

	// A type that is not a built-in one is a third-party plugin Proxmox must
	// list; its secrets are scrubbed from a refusal (storageWriteClient).
	if pxClient, err = storageWriteClient(c.Context(), pxClient, storageType, form, true); err != nil {
		return err
	}
	result, err := pxClient.CreateStorage(c.Context(), form)
	if err != nil {
		return mapProxmoxError(err)
	}

	audit := map[string]string{"storage": storage, "resource_name": storage, "type": storageType}
	if change := encryptionKeyChange(storageType, form, nil); change != "" {
		audit["encryption_key"] = change
	}
	// Whose token the storage was given, by id alone: the server's name is
	// view:pbs's to show, and every view:audit holder reads this row.
	if fromPBSServer {
		audit["pbs_server_id"] = pbsServerID
	}
	details, _ := json.Marshal(audit)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "storage", storage, "create", details)

	return respondStorageWrite(c, fiber.StatusCreated, storageWriteResponse{
		Status:                 "created",
		Storage:                storage,
		GeneratedEncryptionKey: result.GeneratedEncryptionKey.Reveal(),
	})
}

// requireStoragePrunePerm holds a storage's own prune-backups, the retention
// vzdump prunes by when a backup names none, to delete:backup when it would
// prune: anything but keep-all, as a backup job's own retention is.
func requireStoragePrunePerm(c fiber.Ctx, clusterID uuid.UUID, form url.Values) error {
	retention := form.Get("prune-backups")
	if retention == "" || pruneKeepsAll(retention) {
		return nil
	}
	return requireBackupPrunePerm(c, clusterID, true)
}

const storageStaleMessage = "The storage configuration changed since it was read, so nothing was saved."

// Update handles PUT /api/v1/clusters/:cluster_id/storage/:storage_id.
func (h *StorageHandler) Update(c fiber.Ctx, p *apischema.Params) error {
	pool, pxClient, err := h.resolveStorage(c, p)
	if err != nil {
		return err
	}

	params, err := stringMap("params", p.Object("params"))
	if err != nil {
		return err
	}
	form := storagePluginForm(params)
	if err := requireStoragePrunePerm(c, pool.ClusterID, form); err != nil {
		return err
	}
	// Read the way Proxmox reads its own lists, so the audit row's "removed"
	// is decided on the names Proxmox will act on. Which names may be cleared
	// is Proxmox's call; proxmox.UpdateStorage forwards any of them.
	deleteOptions := proxmox.SplitStorageDeleteList(p.String("delete"))

	// The digest of the read the form came from. A stale one is Proxmox's own
	// refusal, which becomes a 409 the dialog can offer a reload for.
	if digest, ok := p.OptString("digest"); ok && digest != "" {
		form.Set("digest", digest)
	}

	before := readBefore(c.Context(), pxClient)(proxmox.ObjectStorage(pool.Storage))
	if pxClient, err = storageWriteClient(c.Context(), pxClient, pool.Type, form, false); err != nil {
		return err
	}
	result, err := pxClient.UpdateStorage(c.Context(), pool.Storage, form, deleteOptions)
	if err != nil {
		return mapProxmoxDieError(fiber.StatusConflict, storageStaleMessage, staleDigestPhrases, err)
	}

	sent := auditSentOf(form)
	sent.cleared = append(sent.cleared, deleteOptions...)
	audit := auditFields(map[string]any{"storage": pool.Storage, "resource_name": pool.Storage}, sent, before, pvefield.Storage)
	if change := encryptionKeyChange(pool.Type, form, deleteOptions); change != "" {
		audit["encryption_key"] = change
	}
	details, _ := json.Marshal(audit)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(pool.ClusterID), "storage", pool.Storage, "update", details)

	return respondStorageWrite(c, fiber.StatusOK, storageWriteResponse{
		Status:                 "updated",
		Storage:                pool.Storage,
		GeneratedEncryptionKey: result.GeneratedEncryptionKey.Reveal(),
	})
}

// mapStorageMissingError answers 404 for a storage already removed from
// Proxmox, which a read or a delete of it dies with (pve-storage Storage.pm
// storage_config: "storage '<id>' does not exist"), where Nexara's list has not
// caught up.
func mapStorageMissingError(storage string, err error) error {
	return mapMissingObjectError("No storage by that name on Proxmox — the list may be out of date",
		[]string{"storage '" + strings.ToLower(storage) + "' does not exist"}, err)
}

// Delete handles DELETE /api/v1/clusters/:cluster_id/storage/:storage_id.
func (h *StorageHandler) Delete(c fiber.Ctx, p *apischema.Params) error {
	pool, pxClient, err := h.resolveStorage(c, p)
	if err != nil {
		return err
	}

	if err := pxClient.DeleteStorage(c.Context(), pool.Storage); err != nil {
		return mapStorageMissingError(pool.Storage, err)
	}

	// Remove from local DB immediately so it doesn't appear stale.
	// Storage is cluster-level, so delete all rows for this name across nodes.
	_ = h.queries.DeleteStoragePoolsByName(c.Context(), db.DeleteStoragePoolsByNameParams{
		ClusterID: pool.ClusterID,
		Storage:   pool.Storage,
	})

	// The type is recorded because nothing else will say what this was once the
	// storage and its pool rows are gone.
	details, _ := json.Marshal(map[string]string{"storage": pool.Storage, "resource_name": pool.Storage, "type": pool.Type})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(pool.ClusterID), "storage", pool.Storage, "delete", details)

	return c.JSON(fiber.Map{
		"status":  "deleted",
		"storage": pool.Storage,
	})
}

// resolveStorage loads the storage pool named by a registry route's path
// parameters and creates a Proxmox client for its cluster.
//
// Both ids arrive validated — cluster_id and storage_id are declared with
// apischema's uuid format — so a parse failure here means the declaration
// and this call disagree, which is what parseParamUUID reports as a 500.
func (h *StorageHandler) resolveStorage(c fiber.Ctx, p *apischema.Params) (db.StoragePool, *proxmox.Client, error) {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return db.StoragePool{}, nil, err
	}
	storageID, err := parseParamUUID(p.String("storage_id"))
	if err != nil {
		return db.StoragePool{}, nil, err
	}
	return h.resolveStorageByID(c, clusterID, storageID)
}

// resolveStorageLegacy is resolveStorage for the ONE storage route still
// registered in router.go: DELETE .../storage/:storage_id/content/*, whose
// greedy wildcard the parameter schema cannot describe. See
// registerStorageEndpoints in internal/api/registry_storage.go for why it
// is not declared. It reads the same two ids straight off the context, the
// way every handler in this file did before Phase 6d.
func (h *StorageHandler) resolveStorageLegacy(c fiber.Ctx) (db.StoragePool, *proxmox.Client, error) {
	clusterID, err := uuid.Parse(c.Params("cluster_id"))
	if err != nil {
		return db.StoragePool{}, nil, fiber.NewError(fiber.StatusBadRequest, "Invalid cluster ID")
	}
	storageID, err := uuid.Parse(c.Params("storage_id"))
	if err != nil {
		return db.StoragePool{}, nil, fiber.NewError(fiber.StatusBadRequest, "Invalid storage ID")
	}
	return h.resolveStorageByID(c, clusterID, storageID)
}

// resolveStorageByID is the half both spellings share.
//
// The cluster check is the load-bearing line: the permission gate
// authorizes the cluster in the PATH, while GetStoragePool keys on the
// storage id alone, so without it a pool from another cluster would be
// reachable by anyone holding the grant anywhere. It answers 404 rather
// than 403 for the same reason the container and CVE routes do — whether a
// pool exists elsewhere is not the caller's to learn.
func (h *StorageHandler) resolveStorageByID(c fiber.Ctx, clusterID, storageID uuid.UUID) (db.StoragePool, *proxmox.Client, error) {
	var zero db.StoragePool

	pool, err := h.queries.GetStoragePool(c.Context(), storageID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return zero, nil, fiber.NewError(fiber.StatusNotFound, "Storage pool not found")
		}
		return zero, nil, fiber.NewError(fiber.StatusInternalServerError, "Failed to get storage pool")
	}

	if pool.ClusterID != clusterID {
		return zero, nil, fiber.NewError(fiber.StatusNotFound, "Storage pool not found in this cluster")
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return zero, nil, err
	}

	return pool, pxClient, nil
}

// createProxmoxClient creates a Proxmox client for the given cluster.
// Uses 30-minute timeout for large ISO uploads.
func (h *StorageHandler) createProxmoxClient(c fiber.Ctx, clusterID uuid.UUID) (*proxmox.Client, error) {
	return CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID, 30*time.Minute)
}
