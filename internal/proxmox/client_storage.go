package proxmox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// ociReferencePattern is a pragmatic validator for Docker/OCI image references.
// We deliberately keep it looser than the upstream Proxmox regex — Proxmox will
// reject precise edge cases with a clear error; our job is to catch obvious garbage
// before a round-trip. Required: 1–512 chars, alphanumerics plus `._-/:@`.
var ociReferencePattern = regexp.MustCompile(`^[A-Za-z0-9._\-/:@]+$`)

// vztmplFilenamePattern restricts optional OCI output filenames to a safe basename.
// Server appends ".tar" itself, so we forbid extensions and path separators.
var vztmplFilenamePattern = regexp.MustCompile(`^[A-Za-z0-9._\-]+$`)

func (c *Client) GetStoragePools(ctx context.Context, node string) ([]StoragePool, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	var pools []StoragePool
	if err := c.do(ctx, "/nodes/"+url.PathEscape(node)+"/storage", &pools); err != nil {
		return nil, fmt.Errorf("get storage pools on %s: %w", node, err)
	}
	return pools, nil
}

// NodeStorageQuery is GET /nodes/{node}/storage's filters, each sent when set
// (pve-storage API2/Storage/Status.pm index): the storages that allow one of
// Content's types; with a Target other than the node, the shared storages
// both reach; enabled ones only; and with Format, each one's formats.
type NodeStorageQuery struct {
	Content string
	Target  string
	Enabled bool
	Format  bool
}

// ListNodeStorage lists the storages node sees, as the filters in q pick them.
func (c *Client) ListNodeStorage(ctx context.Context, node string, q NodeStorageQuery) ([]NodeStorage, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	query := url.Values{}
	if q.Content != "" {
		query.Set("content", q.Content)
	}
	if q.Target != "" {
		if err := validateNodeName(q.Target); err != nil {
			return nil, err
		}
		query.Set("target", q.Target)
	}
	if q.Enabled {
		query.Set("enabled", "1")
	}
	if q.Format {
		query.Set("format", "1")
	}
	path := "/nodes/" + url.PathEscape(node) + "/storage"
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	var storages []NodeStorage
	if err := c.do(ctx, path, &storages); err != nil {
		return nil, fmt.Errorf("list storage on %s: %w", node, err)
	}
	return storages, nil
}
func (c *Client) GetStorageContent(ctx context.Context, node, storage string) ([]StorageContent, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	path := "/nodes/" + url.PathEscape(node) + "/storage/" + url.PathEscape(storage) + "/content"
	var items []StorageContent
	if err := c.do(ctx, path, &items); err != nil {
		return nil, fmt.Errorf("get storage content on %s/%s: %w", node, storage, err)
	}
	return items, nil
}

// UploadChecksum is what an upload's task checks the file against once it has
// arrived (pve-storage API2/Storage/Status.pm upload: checksum and
// checksum-algorithm, each requiring the other); the zero value checks nothing.
type UploadChecksum struct {
	Algorithm string // md5, sha1, sha224, sha256, sha384 or sha512
	Value     string
}

// uploadChecksumAlgorithms is the upload's checksum-algorithm enum.
var uploadChecksumAlgorithms = []string{"md5", "sha1", "sha224", "sha256", "sha384", "sha512"}

func (u UploadChecksum) validate() error {
	switch {
	case u.Algorithm == "" && u.Value == "":
		return nil
	case u.Algorithm == "" || u.Value == "":
		return fmt.Errorf("%w: checksum and checksum-algorithm are sent together", ErrInvalidInput)
	case !slices.Contains(uploadChecksumAlgorithms, u.Algorithm):
		return fmt.Errorf("%w: checksum-algorithm must be one of %s", ErrInvalidInput,
			strings.Join(uploadChecksumAlgorithms, ", "))
	}
	return nil
}

func (c *Client) UploadToStorage(ctx context.Context, node, storage, contentType, filename string, checksum UploadChecksum, reader io.Reader, fileSize int64) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	// Checked before a byte is streamed: a name that survives here but not
	// validateVolumeID would land a volume the delete endpoint cannot address.
	if err := ValidateStorageFilename(filename); err != nil {
		return "", err
	}
	if err := checksum.validate(); err != nil {
		return "", err
	}
	path := "/nodes/" + url.PathEscape(node) + "/storage/" + url.PathEscape(storage) + "/upload"
	fields := map[string]string{
		"content": contentType,
	}
	if checksum.Algorithm != "" {
		fields["checksum-algorithm"] = checksum.Algorithm
		fields["checksum"] = checksum.Value
	}
	var upid string
	if err := c.doMultipart(ctx, path, fields, "filename", filename, reader, fileSize, &upid); err != nil {
		return "", fmt.Errorf("upload to %s/%s: %w", node, storage, err)
	}
	return upid, nil
}
func (c *Client) DeleteStorageContent(ctx context.Context, node, storage, volume string) (string, error) {
	path, err := volumePath(node, storage, volume)
	if err != nil {
		return "", err
	}
	var upid string
	if err := c.doDelete(ctx, path, &upid); err != nil {
		return "", fmt.Errorf("delete volume %s on %s/%s: %w", volume, node, storage, err)
	}
	return upid, nil
}

// PruneBackupsRequest is what a prune considers and keeps: the backups of one
// guest of one kind, or every guest's when VMID is 0, and Keep, the
// prune-backups property string ("keep-last=3,keep-daily=7"; "" for the
// storage's own retention, which Proxmox refuses when the storage has none).
type PruneBackupsRequest struct {
	Keep string
	Type string // qemu or lxc; "" for both
	VMID int
}

// query is the request as prunebackups takes it, or an error for a kind
// Proxmox does not know.
func (r PruneBackupsRequest) query() (url.Values, error) {
	q := url.Values{}
	if r.Keep != "" {
		q.Set("prune-backups", r.Keep)
	}
	switch r.Type {
	case "":
	case "qemu", "lxc":
		q.Set("type", r.Type)
	default:
		return nil, fmt.Errorf("%w: backup type %q is neither qemu nor lxc", ErrInvalidInput, r.Type)
	}
	if r.VMID < 0 {
		return nil, fmt.Errorf("%w: vmid %d", ErrInvalidInput, r.VMID)
	}
	if r.VMID > 0 {
		q.Set("vmid", strconv.Itoa(r.VMID))
	}
	return q, nil
}

func prunePath(node, storage string, r PruneBackupsRequest) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	if !volumeStorageIDPattern.MatchString(storage) {
		return "", fmt.Errorf("%w: storage id %q", ErrInvalidInput, storage)
	}
	q, err := r.query()
	if err != nil {
		return "", err
	}
	path := "/nodes/" + url.PathEscape(node) + "/storage/" + url.PathEscape(storage) + "/prunebackups"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	return path, nil
}

// PruneStorageBackupsPreview is a prune's dry run
// (GET /nodes/{node}/storage/{storage}/prunebackups): each backup it
// considers, and whether it would keep or remove it. Proxmox needs
// Datastore.Allocate on the storage, or with a VMID AllocateSpace there and
// VM.Backup on the guest.
func (c *Client) PruneStorageBackupsPreview(ctx context.Context, node, storage string, r PruneBackupsRequest) ([]PruneMark, error) {
	path, err := prunePath(node, storage, r)
	if err != nil {
		return nil, err
	}
	var marks []PruneMark
	if err := c.do(ctx, path, &marks); err != nil {
		return nil, fmt.Errorf("preview a prune of %s on %s: %w", storage, node, err)
	}
	return marks, nil
}

// PruneStorageBackups removes the backups a prune marks remove, as a task
// (DELETE /nodes/{node}/storage/{storage}/prunebackups); it returns its UPID.
func (c *Client) PruneStorageBackups(ctx context.Context, node, storage string, r PruneBackupsRequest) (string, error) {
	path, err := prunePath(node, storage, r)
	if err != nil {
		return "", err
	}
	var upid string
	if err := c.doDelete(ctx, path, &upid); err != nil {
		return "", fmt.Errorf("prune %s on %s: %w", storage, node, err)
	}
	return upid, nil
}

// GetStorageVolume reads one volume's attributes
// (GET /nodes/{node}/storage/{storage}/content/{volume}). A backup's notes come
// back in full here; the content listing gives their first line only.
func (c *Client) GetStorageVolume(ctx context.Context, node, storage, volume string) (StorageVolume, error) {
	path, err := volumePath(node, storage, volume)
	if err != nil {
		return StorageVolume{}, err
	}
	var v StorageVolume
	if err := c.do(ctx, path, &v); err != nil {
		return StorageVolume{}, fmt.Errorf("read volume %s on %s/%s: %w", volume, node, storage, err)
	}
	return v, nil
}

// UpdateStorageVolume sets a volume's notes, its protection, or both
// (PUT /nodes/{node}/storage/{storage}/content/{volume}). A nil one is left
// as it is: Proxmox writes each attribute only when the request carries it,
// so an empty note and protected=0 are sent, and clear.
func (c *Client) UpdateStorageVolume(ctx context.Context, node, storage, volume string, notes *string, protected *bool) error {
	path, err := volumePath(node, storage, volume)
	if err != nil {
		return err
	}
	form := url.Values{}
	if notes != nil {
		form.Set("notes", *notes)
	}
	if protected != nil {
		form.Set("protected", map[bool]string{true: "1", false: "0"}[*protected])
	}
	if len(form) == 0 {
		return fmt.Errorf("%w: nothing to update on volume %s", ErrInvalidInput, volume)
	}
	if err := c.doPut(ctx, path, form, nil); err != nil {
		return fmt.Errorf("update volume %s on %s/%s: %w", volume, node, storage, err)
	}
	return nil
}

// volumePath is a volume's path in the API: the node and storage escaped, the
// volume id as it is. Volume ids contain ":" (storage:path), which PathEscape
// would over-encode, and Proxmox matches the literal path; validateVolumeID is
// what makes interpolating it safe.
func volumePath(node, storage, volume string) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	if err := validateVolumeID(volume); err != nil {
		return "", err
	}
	return "/nodes/" + url.PathEscape(node) + "/storage/" + url.PathEscape(storage) + "/content/" + volume, nil
}

// volumeStorageIDPattern matches the "storeid" half of a volume id.
var volumeStorageIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// forbiddenVolumeIDChars are the characters that would let a volume id escape
// its position in the request path:
//
//	%   smuggles an encoded "../" or "?" through for pveproxy to decode
//	?   starts a query string, appending parameters to the outbound call
//	#   starts a fragment, silently truncating the path
//	\   is not valid in a PVE volume id and confuses path parsers
//
// Excluding "%" is the load-bearing one, and NOT because net/url would escape a
// stray "%" for us — it would not. net/url is all-or-nothing: URL.EscapedPath
// returns RawPath verbatim whenever validEncoded accepts it, and validEncoded
// explicitly allows "%". So "local:iso/%2e%2e%2f%2e%2e%2faccess" reaches
// Proxmox byte-for-byte — verified against a capture server — and pveproxy
// decodes it to "../../access" (uri_unescape, before it routes; see
// validatePathSegment). Do not drop "%" from this set on the assumption that
// the encoder cleans up after us.
//
// Where the escape then goes is narrower than "anywhere". pveproxy itself
// keeps it in its slot: pve-storage registers the content subclass with an
// empty fragmentDelimiter (src/PVE/API2/Storage/Status.pm, "because volume IDs
// may contain a slash"), so everything after /content/ — decoded slashes and
// dots included — is joined into the one {volume} value, and pveproxy removes
// no dot segment anyway. The id leaves its slot in front of pveproxy: a proxy
// that normalises the path resolves a literal "../", and one that decodes
// before normalising resolves the escaped form too. "?" and "#" act earlier
// still, in this client's own URL parsing.
//
// Everything else is safe to pass through. Bytes >= 0x80 are always
// percent-encoded (net/url's escape is byte-wise), and the ASCII characters
// that do survive literally — ! $ & ' ( ) * + , ; = : @ [ ] — carry no
// structural meaning inside a path segment. So after this set and the segment
// rules below, a volume id cannot leave the slot it occupies.
const forbiddenVolumeIDChars = "%?#\\"

// validateVolumeID checks a Proxmox volume id — "local:iso/debian-12.iso",
// "local-lvm:vm-100-disk-0", "local:backup/vzdump-qemu-100-....vma.zst" —
// before it is interpolated into a request path.
//
// The id is deliberately NOT percent-encoded on the way out, because Proxmox
// matches the literal path: escaping would turn the "/" of "iso/debian-12.iso"
// into %2F and break every file-based volume. That makes this function the only
// thing standing between an operator-supplied string and a URL that is fetched
// with the cluster's API token, so it rejects traversal outright rather than
// relying on what sits between here and pveproxy to leave it alone (see
// forbiddenVolumeIDChars on where a traversal can and cannot act).
//
// Accepted trade-off: a volume whose name contains one of forbiddenVolumeIDChars
// cannot be deleted through this client. Proxmox will not mint such a name
// itself, but Nexara's own upload and download-url handlers do not filter those
// characters out of a caller-supplied filename, so it is possible to create one.
// The fix for that belongs on the creating side — restricting a filename is safe,
// whereas relaxing anything here reopens the path-injection hole.
func validateVolumeID(volume string) error {
	if volume == "" {
		return fmt.Errorf("%w: volume id is required", ErrInvalidInput)
	}
	if len(volume) > 512 {
		return fmt.Errorf("%w: volume id too long (%d bytes)", ErrInvalidInput, len(volume))
	}
	if i := strings.IndexAny(volume, forbiddenVolumeIDChars); i >= 0 {
		return fmt.Errorf("%w: volume id %q contains %q", ErrInvalidInput, volume, volume[i])
	}
	if hasControlChar(volume) {
		return fmt.Errorf("%w: volume id %q contains a control character", ErrInvalidInput, volume)
	}

	storage, name, ok := strings.Cut(volume, ":")
	if !ok {
		return fmt.Errorf("%w: volume id %q is not in \"storage:name\" form", ErrInvalidInput, volume)
	}
	if !volumeStorageIDPattern.MatchString(storage) {
		return fmt.Errorf("%w: volume id %q has a bad storage name %q", ErrInvalidInput, volume, storage)
	}
	if name == "" {
		return fmt.Errorf("%w: volume id %q is missing a volume name", ErrInvalidInput, volume)
	}
	// Reject "."/".." segments (traversal) and empty ones (a leading or doubled
	// "/"). Dots *inside* a segment are left alone — "vzdump-qemu-100.vma.zst"
	// and "ubuntu-24.04.1.iso" are ordinary names.
	for _, segment := range strings.Split(name, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return fmt.Errorf("%w: volume id %q has a bad path segment %q", ErrInvalidInput, volume, segment)
		}
	}
	return nil
}

// PullOCIImage triggers POST /nodes/{node}/storage/{storage}/oci-registry-pull.
// Available in Proxmox VE 9.1+. The storage must be file-based with vztmpl content
// enabled, and skopeo must be installed on the node.
//
// Returns the UPID of the async worker task that runs the skopeo pull.
func (c *Client) PullOCIImage(ctx context.Context, node, storage string, params OCIPullParams) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	if storage == "" {
		return "", fmt.Errorf("storage name is required")
	}
	if params.Reference == "" {
		return "", fmt.Errorf("OCI image reference is required")
	}
	if len(params.Reference) > 512 {
		return "", fmt.Errorf("OCI reference exceeds 512 characters")
	}
	if !ociReferencePattern.MatchString(params.Reference) {
		return "", fmt.Errorf("OCI reference contains invalid characters")
	}
	if params.FileName != "" {
		if len(params.FileName) > 64 {
			return "", fmt.Errorf("%w: filename exceeds 64 characters", ErrInvalidInput)
		}
		if !vztmplFilenamePattern.MatchString(params.FileName) {
			return "", fmt.Errorf("%w: filename contains invalid characters", ErrInvalidInput)
		}
		// The pattern permits dots, so bare "." and ".." slip through it. Those
		// are the values here that could become an undeletable volume id, since
		// the stored name depends on whether Proxmox appends its ".tar" suffix.
		if params.FileName == "." || strings.Contains(params.FileName, "..") {
			return "", fmt.Errorf("%w: filename %q is not a valid name", ErrInvalidInput, params.FileName)
		}
	}

	form := url.Values{}
	form.Set("reference", params.Reference)
	if params.FileName != "" {
		// Upstream parameter is `filename` (no separator). See:
		// https://lore.proxmox.com/pve-devel/20251117171528.262443-4-f.schauer@proxmox.com/
		form.Set("filename", params.FileName)
	}

	path := "/nodes/" + url.PathEscape(node) + "/storage/" + url.PathEscape(storage) + "/oci-registry-pull"
	var upid string
	if err := c.doPost(ctx, path, form, &upid); err != nil {
		return "", fmt.Errorf("pull OCI image %s to %s/%s: %w", params.Reference, node, storage, err)
	}
	return upid, nil
}

// DownloadURLToStorage triggers POST /nodes/{node}/storage/{storage}/download-url
// to fetch an arbitrary URL into the storage as `iso`, `vztmpl`, or `import` content.
// Returns the UPID of the async download worker.
func (c *Client) DownloadURLToStorage(ctx context.Context, node, storage string, params URLDownloadParams) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	if storage == "" {
		return "", fmt.Errorf("storage name is required")
	}
	if params.URL == "" {
		return "", fmt.Errorf("URL is required")
	}
	if len(params.URL) > 2048 {
		return "", fmt.Errorf("URL exceeds 2048 characters")
	}
	switch params.Content {
	case "iso", "vztmpl", "import":
	default:
		return "", fmt.Errorf("content must be iso, vztmpl, or import (got %q)", params.Content)
	}
	if err := ValidateStorageFilename(params.Filename); err != nil {
		return "", err
	}

	form := url.Values{}
	form.Set("url", params.URL)
	form.Set("content", params.Content)
	form.Set("filename", params.Filename)
	if params.Checksum != "" {
		form.Set("checksum", params.Checksum)
		if params.ChecksumAlgorithm == "" {
			return "", fmt.Errorf("checksum-algorithm is required when checksum is set")
		}
		form.Set("checksum-algorithm", params.ChecksumAlgorithm)
	}
	if params.DecompressionAlgorithm != "" {
		form.Set("compression", params.DecompressionAlgorithm)
	}
	if params.VerifyCertificates != nil {
		if *params.VerifyCertificates {
			form.Set("verify-certificates", "1")
		} else {
			form.Set("verify-certificates", "0")
		}
	}

	path := "/nodes/" + url.PathEscape(node) + "/storage/" + url.PathEscape(storage) + "/download-url"
	var upid string
	if err := c.doPost(ctx, path, form, &upid); err != nil {
		return "", fmt.Errorf("download URL to %s/%s: %w", node, storage, err)
	}
	return upid, nil
}

// QueryURLMetadata performs GET /nodes/{node}/query-url-metadata?url=<url> — the endpoint
// the PVE GUI uses to detect a download's filename and size before fetching it. verifyCerts
// mirrors the download-url option (nil = Proxmox default, which verifies). The node makes an
// outbound HEAD request to the URL, so callers must be authorized for it.
func (c *Client) QueryURLMetadata(ctx context.Context, node, rawURL string, verifyCerts *bool) (*URLMetadata, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	if rawURL == "" {
		return nil, fmt.Errorf("URL is required")
	}
	if len(rawURL) > 2048 {
		return nil, fmt.Errorf("URL exceeds 2048 characters")
	}
	q := url.Values{}
	q.Set("url", rawURL)
	if verifyCerts != nil {
		if *verifyCerts {
			q.Set("verify-certificates", "1")
		} else {
			q.Set("verify-certificates", "0")
		}
	}
	path := "/nodes/" + url.PathEscape(node) + "/query-url-metadata?" + q.Encode()
	var meta URLMetadata
	if err := c.do(ctx, path, &meta); err != nil {
		return nil, fmt.Errorf("query url metadata on %s: %w", node, err)
	}
	return &meta, nil
}

// GetAppliances returns the Proxmox appliance catalog from GET /nodes/{node}/aplinfo.
// This lists official LXC templates (Debian/Ubuntu/Alpine/Turnkey/...).
func (c *Client) GetAppliances(ctx context.Context, node string) ([]ApplianceTemplate, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	var entries []ApplianceTemplate
	path := "/nodes/" + url.PathEscape(node) + "/aplinfo"
	if err := c.do(ctx, path, &entries); err != nil {
		return nil, fmt.Errorf("get appliance catalog on %s: %w", node, err)
	}
	return entries, nil
}

// DownloadAppliance triggers POST /nodes/{node}/aplinfo to download a specific
// appliance template (identified by the `template` field from GetAppliances) into
// the named storage. Returns the UPID of the async download worker.
func (c *Client) DownloadAppliance(ctx context.Context, node, storage, template string) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	if storage == "" {
		return "", fmt.Errorf("storage name is required")
	}
	if template == "" {
		return "", fmt.Errorf("template name is required")
	}
	if len(template) > 255 {
		return "", fmt.Errorf("template name exceeds 255 characters")
	}

	form := url.Values{}
	form.Set("storage", storage)
	form.Set("template", template)

	path := "/nodes/" + url.PathEscape(node) + "/aplinfo"
	var upid string
	if err := c.doPost(ctx, path, form, &upid); err != nil {
		return "", fmt.Errorf("download appliance %s to %s/%s: %w", template, node, storage, err)
	}
	return upid, nil
}

// hasControlChar reports whether s contains a C0 control, DEL, or a C1 control
// (U+0080–U+009F). It decodes runes deliberately: C1 controls encode as
// 0xC2 0x80–0x9F in UTF-8, so a byte-wise scan for ASCII controls misses them.
func hasControlChar(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return true
		}
	}
	return false
}

// ValidateStorageFilename checks a caller-supplied filename that Proxmox will
// turn into the tail of a volume id — "local:iso/<filename>".
//
// This is the creating-side mirror of validateVolumeID, and the two share
// forbiddenVolumeIDChars on purpose. A filename accepted here must always
// produce a volume id that validateVolumeID accepts, or we mint volumes the
// delete path can never address: exactly the gap that opened when the upload
// handler's ad-hoc check and the delete-side rules drifted apart. Widen one
// side only by widening the other — TestStorageFilenamesProduceDeletableVolids
// pins the two together.
//
// Spaces and non-ASCII are fine: they survive a volume id unharmed, since
// net/url percent-encodes them on the wire and Proxmox decodes them back.
func ValidateStorageFilename(filename string) error {
	if filename == "" {
		return fmt.Errorf("%w: filename is required", ErrInvalidInput)
	}
	if len(filename) > 255 {
		return fmt.Errorf("%w: filename too long (%d bytes)", ErrInvalidInput, len(filename))
	}
	// "." and ".." get their own message: filepath.Base("") yields ".", so a
	// multipart part with no filename lands here, and telling that caller their
	// name "must not contain .." sends them hunting for dots that aren't there.
	if filename == "." || filename == ".." {
		return fmt.Errorf("%w: %q is not a valid filename", ErrInvalidInput, filename)
	}
	if strings.Contains(filename, "..") {
		return fmt.Errorf("%w: filename %q must not contain %q", ErrInvalidInput, filename, "..")
	}
	if strings.ContainsAny(filename, `/\`) {
		return fmt.Errorf("%w: filename %q must not contain a path separator", ErrInvalidInput, filename)
	}
	if i := strings.IndexAny(filename, forbiddenVolumeIDChars); i >= 0 {
		return fmt.Errorf("%w: filename %q contains %q, which cannot appear in a Proxmox volume id",
			ErrInvalidInput, filename, filename[i])
	}
	if hasControlChar(filename) {
		return fmt.Errorf("%w: filename %q contains a control character", ErrInvalidInput, filename)
	}
	return nil
}

// ScanISCSI performs GET /nodes/{node}/scan/iscsi?portal=<portal>, the discovery
// call the PVE GUI makes to fill the target dropdown when adding iSCSI storage.
// The node runs an iscsiadm sendtargets discovery against the portal, so callers
// must be authorized to make it reach out to an arbitrary address.
func (c *Client) ScanISCSI(ctx context.Context, node, portal string) ([]ISCSITarget, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	if err := ValidateISCSIPortal(portal); err != nil {
		return nil, err
	}
	q := url.Values{}
	q.Set("portal", portal)
	path := "/nodes/" + url.PathEscape(node) + "/scan/iscsi?" + q.Encode()
	var targets []ISCSITarget
	if err := c.do(ctx, path, &targets); err != nil {
		return nil, fmt.Errorf("scan iscsi portal %s on %s: %w", portal, node, err)
	}
	return targets, nil
}

// ValidateISCSIPortal checks a caller-supplied iSCSI portal address before it is
// handed to a node for discovery. Proxmox accepts "host" or "host:port"; anything
// with whitespace or control characters is a malformed value, not a reachable
// portal, and is rejected here rather than passed on.
func ValidateISCSIPortal(portal string) error {
	if portal == "" {
		return fmt.Errorf("%w: portal is required", ErrInvalidInput)
	}
	if len(portal) > 255 {
		return fmt.Errorf("%w: portal exceeds 255 characters", ErrInvalidInput)
	}
	if hasControlChar(portal) {
		return fmt.Errorf("%w: portal %q contains a control character", ErrInvalidInput, portal)
	}
	if strings.ContainsAny(portal, " \t/?#") {
		return fmt.Errorf("%w: portal %q must be a host or host:port address", ErrInvalidInput, portal)
	}
	return nil
}

func (c *Client) GetStorageConfig(ctx context.Context, storage string) (*StorageConfig, error) {
	if storage == "" {
		return nil, fmt.Errorf("storage name is required")
	}
	var raw json.RawMessage
	if err := c.do(ctx, "/storage/"+url.PathEscape(storage), &raw); err != nil {
		return nil, fmt.Errorf("get storage config %s: %w", storage, err)
	}
	var cfg StorageConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("decode storage config %s: %w", storage, err)
	}
	cfg.Other = unmodelledKeys(raw)
	return &cfg, nil
}

// unmodelledKeys returns the keys of a storage section that StorageConfig has no field
// for (a plugin's own keys: nvmeof's subsysnqn, esxi's skip-cert-verification, ...), as text.
func unmodelledKeys(raw json.RawMessage) map[string]string {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var all map[string]any
	if dec.Decode(&all) != nil {
		return nil
	}
	known := map[string]bool{}
	t := reflect.TypeOf(StorageConfig{})
	for i := 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		known[name] = true
	}
	out := map[string]string{}
	for k, v := range all {
		if known[k] || v == nil {
			continue
		}
		switch x := v.(type) {
		case string:
			out[k] = x
		case json.Number:
			out[k] = x.String()
		case bool:
			out[k] = map[bool]string{true: "1", false: "0"}[x]
		default:
			b, _ := json.Marshal(x)
			out[k] = string(b)
		}
	}
	return out
}
func (c *Client) ListStorageConfigs(ctx context.Context) ([]StorageConfig, error) {
	var raws []json.RawMessage
	if err := c.do(ctx, "/storage", &raws); err != nil {
		return nil, fmt.Errorf("list storage configs: %w", err)
	}
	cfgs := make([]StorageConfig, len(raws))
	for i, raw := range raws {
		if err := json.Unmarshal(raw, &cfgs[i]); err != nil {
			return nil, fmt.Errorf("decode storage config: %w", err)
		}
		cfgs[i].Other = unmodelledKeys(raw)
	}
	return cfgs, nil
}

// PBSEncryptionKeyAutogen is the encryption-key value that asks Proxmox to
// generate a PBS client encryption key rather than store one the caller
// supplies. PBSPlugin's on_add_hook and on_update_hook compare it exactly
// (`$encryption_key eq 'autogen'`, pve-storage src/PVE/Storage/PBSPlugin.pm),
// run `proxmox-backup-client key create --kdf none` into
// /etc/pve/priv/storage/<storage>.enc, and return that file's contents as
// config.encryption-key in the create or update answer.
const PBSEncryptionKeyAutogen = "autogen"

// PBSEncryptionKey is a Proxmox Backup Server client encryption key, as the
// text of its key file: JSON whose `data` member is the key itself. An
// auto-generated key is created with --kdf none, so no passphrase stands
// between this text and every backup encrypted with it.
//
// Proxmox hands a generated key back exactly once, in the answer to the create
// or update that generated it; after that it exists only in
// /etc/pve/priv/storage/<storage>.enc on the cluster. It must never reach a
// log line, an audit row, an event or an error message, so every rendering of
// the type prints a placeholder or an address, never the text:
//
//   - fmt dispatches every verb it can to Format, which prints the
//     placeholder. It cannot for %p, or for a %w whose operand is not an
//     error: those take fmt's bad-verb path, which skips every method and
//     prints the operand's fields raw. That is why the text sits behind a
//     pointer — the raw print of this struct is an address.
//   - encoding/json calls MarshalJSON, which prints the placeholder, including
//     for a key held as an exported field of a larger struct.
//   - slog needs no LogValue: its text handler prints a value it has no other
//     way to render with %+v, which reaches Format, and its JSON handler — the
//     one cmd/nexara/main.go installs — marshals it, which reaches MarshalJSON.
//
// The pointer covers one more route: a key held in an UNEXPORTED field of
// another struct. fmt cannot call a method through such a field and prints it
// raw, which here is again an address.
//
// Reveal is the one way to the text; with the field unexported, not even a
// conversion reaches it. As with ClientConfig (client.go), the receivers are
// values on purpose.
type PBSEncryptionKey struct {
	text *string
}

// newPBSEncryptionKey holds text as a key. The zero PBSEncryptionKey is "no
// key", and so is an empty text.
func newPBSEncryptionKey(text string) PBSEncryptionKey {
	if text == "" {
		return PBSEncryptionKey{}
	}
	return PBSEncryptionKey{text: &text}
}

// redactedPBSEncryptionKey is what every rendering of a PBSEncryptionKey
// prints in its place.
const redactedPBSEncryptionKey = "[redacted PBS encryption key]"

// Format prints the placeholder for every fmt verb.
func (PBSEncryptionKey) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, redactedPBSEncryptionKey)
}

// MarshalJSON prints the placeholder for encoding/json.
func (PBSEncryptionKey) MarshalJSON() ([]byte, error) {
	return json.Marshal(redactedPBSEncryptionKey)
}

// Reveal returns the key's text, or "" for no key. Its one caller is the
// storage handler writing the response to the request that asked Proxmox to
// generate the key.
func (k PBSEncryptionKey) Reveal() string {
	if k.text == nil {
		return ""
	}
	return *k.text
}

// StorageWriteResult is what CreateStorage and UpdateStorage keep of
// Proxmox's answer.
//
// Proxmox answers both with {storage, type, config}, where config is whatever
// the plugin's add or update hook returned — "partial, possibly server
// generated, configuration properties" (create and update in pve-storage
// src/PVE/API2/Storage/Config.pm). PBSPlugin is the only plugin that fills it,
// and only with encryption-key: the key it has just generated for "autogen", or
// an echo of the key the caller sent.
type StorageWriteResult struct {
	// GeneratedEncryptionKey is the key Proxmox generated because the request
	// carried encryption-key=autogen. It is empty for every other request,
	// including one that carried a key of its own: that echo is dropped,
	// because the caller already has the key and a secret nobody asked for is
	// only a secret to leak. It is also empty when Proxmox's answer did not
	// carry the key, which a caller that sent autogen has to treat as
	// "generated, but not delivered".
	GeneratedEncryptionKey PBSEncryptionKey
}

// storageWriteResult reads a create or update answer for the key Proxmox
// generated. Whether one was generated is decided from what was SENT, not from
// the answer: Proxmox returns config.encryption-key for a pasted key too, and
// in the answer the echo and a generated key look the same.
//
// The answer is only decoded when autogen was sent, and failing to decode it is
// not an error. By the time the answer arrives the storage has been written,
// so failing the call would tell the caller the write did not happen; an
// answer that cannot be read is a key that was not delivered.
func storageWriteResult(sent url.Values, answer json.RawMessage) StorageWriteResult {
	if sent.Get("encryption-key") != PBSEncryptionKeyAutogen {
		return StorageWriteResult{}
	}
	var decoded struct {
		Config struct {
			EncryptionKey string `json:"encryption-key"`
		} `json:"config"`
	}
	if err := json.Unmarshal(answer, &decoded); err != nil {
		return StorageWriteResult{}
	}
	return StorageWriteResult{GeneratedEncryptionKey: newPBSEncryptionKey(decoded.Config.EncryptionKey)}
}

// CreateStorage adds a storage to the cluster. When params carries
// encryption-key=autogen, the result holds the key Proxmox generated.
func (c *Client) CreateStorage(ctx context.Context, params url.Values) (StorageWriteResult, error) {
	if params.Get("storage") == "" {
		return StorageWriteResult{}, fmt.Errorf("storage name is required")
	}
	if params.Get("type") == "" {
		return StorageWriteResult{}, fmt.Errorf("storage type is required")
	}
	var answer json.RawMessage
	if err := c.doPost(ctx, "/storage", params, &answer); err != nil {
		return StorageWriteResult{}, fmt.Errorf("create storage %s: %w", params.Get("storage"), err)
	}
	return storageWriteResult(params, answer), nil
}

// SplitStorageDeleteList reads a storage delete list the way Proxmox reads its
// own. The update's `delete` is a pve-configid-list (updateSchema in pve-common
// src/PVE/SectionConfig.pm), which PVE::JSONSchema's check_format splits with
// split_list (pve-common src/PVE/ParseUtils.pm): commas, semicolons and
// whitespace all separate names and empty entries drop out — or, when the text
// holds a NUL, NUL alone separates. Whitespace means the same on both sides:
// pveproxy UTF-8-decodes every form value (decode_urlencoded in pve-http-server
// src/PVE/APIServer/AnyEvent.pm), so split_list's \s matches Unicode
// whitespace, the set unicode.IsSpace tests. The one difference is a list
// holding a NUL: Proxmox then splits on the NULs alone and refuses any entry
// that is not a single name — one with another separator in it, or an empty one
// before the last name — where this splits on every separator and drops every
// empty entry. So this never keeps together two names Proxmox would read
// apart, and the only lists it reads differently are ones Proxmox would refuse.
//
// Which names are valid is left to Proxmox. check_format holds each against
// pve-configid ($CONFIGID_RE, pve-common src/PVE/JSONSchema.pm), and update in
// pve-storage src/PVE/API2/Storage/Config.pm then refuses a name that is not
// one of the plugin's options ("no such option"), a required one and a fixed
// one.
func SplitStorageDeleteList(list string) []string {
	return strings.FieldsFunc(list, func(r rune) bool {
		return r == ',' || r == ';' || r == 0 || unicode.IsSpace(r)
	})
}

// UpdateStorage writes params to an existing storage and clears the settings
// named in deleteOptions. When params carries encryption-key=autogen, the result
// holds the key Proxmox generated.
//
// Any setting Proxmox would clear is forwarded, as the released handler
// forwarded its delete list untouched: Proxmox decides which names may be
// cleared (see SplitStorageDeleteList). Clearing encryption-key, which only
// PBSPlugin declares, reaches its on_update_hook as an undefined value
// (extract_sensitive_params, pve-common src/PVE/Tools.pm) and deletes
// /etc/pve/priv/storage/<storage>.enc along with the fingerprint in
// storage.cfg: backups from then on are not encrypted, and the ones already
// made can only be restored with a copy of the removed key. See
// storageUpdateForm for the two requests refused before anything is sent.
func (c *Client) UpdateStorage(ctx context.Context, storage string, params url.Values, deleteOptions []string) (StorageWriteResult, error) {
	if storage == "" {
		return StorageWriteResult{}, fmt.Errorf("storage name is required")
	}
	form, err := storageUpdateForm(params, deleteOptions)
	if err != nil {
		return StorageWriteResult{}, err
	}
	var answer json.RawMessage
	if err := c.doPut(ctx, "/storage/"+url.PathEscape(storage), form, &answer); err != nil {
		return StorageWriteResult{}, fmt.Errorf("update storage %s: %w", storage, err)
	}
	return storageWriteResult(form, answer), nil
}

// storageUpdateForm is the form UpdateStorage sends: params, plus the delete
// list rebuilt from deleteOptions.
//
// Every entry is read with SplitStorageDeleteList, so an entry that is itself
// a list counts as the names Proxmox will read out of it, and the names go out
// joined by commas. That is what makes the checks below sound: they are made on
// exactly the names Proxmox will act on, and a name cannot hide inside another
// entry and slip past them.
//
// Two requests are refused:
//
//   - params carrying a "delete" of its own. It would reach Proxmox as a second
//     delete list, beside the one checked here.
//   - a setting both written and cleared. Proxmox refuses that for an ordinary
//     option ("cannot set and delete property '$k' at the same time!", update
//     in pve-storage src/PVE/API2/Storage/Config.pm), but NOT for a sensitive
//     one such as encryption-key: extract_sensitive_params (pve-common
//     src/PVE/Tools.pm) turns the delete into an undefined value and then lets
//     the new value override it, so Proxmox would install the new key and
//     ignore the delete. A request asking for both has no single meaning, so it
//     is refused here for every setting alike.
func storageUpdateForm(params url.Values, deleteOptions []string) (url.Values, error) {
	if params.Has("delete") {
		return nil, fmt.Errorf("%w: name the settings to clear in the delete list, not as a \"delete\" setting", ErrInvalidInput)
	}
	var names []string
	for _, entry := range deleteOptions {
		names = append(names, SplitStorageDeleteList(entry)...)
	}
	for _, name := range names {
		if params.Has(name) {
			return nil, fmt.Errorf("%w: %s cannot be set and cleared in the same request", ErrInvalidInput, name)
		}
	}
	form := url.Values{}
	for k, v := range params {
		form[k] = slices.Clone(v)
	}
	if len(names) > 0 {
		form.Set("delete", strings.Join(names, ","))
	}
	return form, nil
}
func (c *Client) DeleteStorage(ctx context.Context, storage string) error {
	if storage == "" {
		return fmt.Errorf("storage name is required")
	}
	if err := c.doDelete(ctx, "/storage/"+url.PathEscape(storage), nil); err != nil {
		return fmt.Errorf("delete storage %s: %w", storage, err)
	}
	return nil
}
func (c *Client) GetCephStatus(ctx context.Context, node string) (*CephStatus, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	var status CephStatus
	if err := c.do(ctx, "/nodes/"+url.PathEscape(node)+"/ceph/status", &status); err != nil {
		return nil, fmt.Errorf("get ceph status on %s: %w", node, err)
	}
	return &status, nil
}

// GetClusterCephStatus reads GET /cluster/ceph/status, which names no node: the
// node that answers is the one the client is connected to, so the read does not
// depend on any other member being up. pve-manager (PVE/API2/Cluster/Ceph.pm,
// stable-7, stable-8 and master) runs the same ceph_cluster_status call as the
// node route, under the same check (Sys.Audit or Datastore.Audit on /); only the
// node route's proxyto differs.
func (c *Client) GetClusterCephStatus(ctx context.Context) (*CephStatus, error) {
	var status CephStatus
	if err := c.do(ctx, "/cluster/ceph/status", &status); err != nil {
		return nil, fmt.Errorf("get cluster ceph status: %w", err)
	}
	return &status, nil
}
func (c *Client) GetCephOSDs(ctx context.Context, node string) (*CephOSDResponse, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	var resp CephOSDResponse
	if err := c.do(ctx, "/nodes/"+url.PathEscape(node)+"/ceph/osd", &resp); err != nil {
		return nil, fmt.Errorf("get ceph osds on %s: %w", node, err)
	}
	return &resp, nil
}
func (c *Client) GetCephPools(ctx context.Context, node string) ([]CephPool, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	var pools []CephPool
	nodePath := "/nodes/" + url.PathEscape(node)
	if err := c.do(ctx, nodePath+"/ceph/pool", &pools); err != nil {
		// Fall back to plural form.
		var pools2 []CephPool
		if err2 := c.do(ctx, nodePath+"/ceph/pools", &pools2); err2 != nil {
			return nil, fmt.Errorf("get ceph pools on %s: %w", node, err)
		}
		return pools2, nil
	}
	return pools, nil
}

// GetCephMonitors reads GET /nodes/{node}/ceph/mon (pve-manager
// PVE/API2/Ceph/MON.pm listmon). The flags arrive as 1 or true, hence FlexBool.
func (c *Client) GetCephMonitors(ctx context.Context, node string) ([]CephMon, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	var mons []CephMon
	if err := c.do(ctx, "/nodes/"+url.PathEscape(node)+"/ceph/mon", &mons); err != nil {
		return nil, fmt.Errorf("get ceph monitors on %s: %w", node, err)
	}
	return mons, nil
}
func (c *Client) GetCephFS(ctx context.Context, node string) ([]CephFS, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	var fs []CephFS
	if err := c.do(ctx, "/nodes/"+url.PathEscape(node)+"/ceph/fs", &fs); err != nil {
		return nil, fmt.Errorf("get ceph fs on %s: %w", node, err)
	}
	return fs, nil
}

// GetCephCrushRules reads GET /nodes/{node}/ceph/rules. The one legitimate plural
// among the Ceph paths: `rules` is a method registered directly on PVE::API2::Ceph,
// not a subclass mount like pool, cfg, osd, mds, mgr, mon and fs (all singular), so
// do not "correct" it.
func (c *Client) GetCephCrushRules(ctx context.Context, node string) ([]CephCrushRule, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	var rules []CephCrushRule
	if err := c.do(ctx, "/nodes/"+url.PathEscape(node)+"/ceph/rules", &rules); err != nil {
		return nil, fmt.Errorf("get ceph crush rules on %s: %w", node, err)
	}
	return rules, nil
}

// CreateCephPool creates a Ceph pool via POST /nodes/{node}/ceph/pool and
// returns the UPID of the resulting Proxmox task.
//
// The path is singular. PVE mounts the pool endpoints as a subclass —
// PVE::API2::Ceph registers PVE::API2::Ceph::Pool at path 'pool' — and there is
// no plural alias, so a request to /ceph/pools is answered by the dispatcher
// with 501 "Method not implemented" and no pool is ever created. GetCephPools
// above already reads the singular path; this write side did not.
//
// PVE's createpool runs in a fork_worker('cephcreatepool'), so the UPID is the
// only handle on whether the pool actually appeared: the POST returns as soon
// as the worker is queued, long before Ceph has finished.
func (c *Client) CreateCephPool(ctx context.Context, node string, params CephPoolCreateParams) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	// Not a path segment — the name goes out in the form body, so it needs no
	// traversal guard. Wrapped anyway so an empty one is the 400 DeleteCephPool
	// returns for the same mistake, rather than a 500.
	if params.Name == "" {
		return "", fmt.Errorf("%w: pool name is required", ErrInvalidInput)
	}
	form := url.Values{}
	form.Set("name", params.Name)
	form.Set("size", strconv.Itoa(params.Size))
	form.Set("pg_num", strconv.Itoa(params.PGNum))
	if params.MinSize > 0 {
		form.Set("min_size", strconv.Itoa(params.MinSize))
	}
	if params.Application != "" {
		form.Set("application", params.Application)
	}
	if params.CrushRule != "" {
		// PVE calls this parameter `crush_rule`. It was sent as
		// `crush_rule_name` — the field name from the pool *listing* response —
		// which PVE's schema rejects outright, since register_method schemas
		// disallow additional properties. That never surfaced because the
		// request went to an unregistered path and failed before validation.
		form.Set("crush_rule", params.CrushRule)
	}
	if params.PGAutoScale != "" {
		form.Set("pg_autoscale_mode", params.PGAutoScale)
	}
	if params.AddStorages != nil {
		form.Set("add_storages", boolToPVE(*params.AddStorages))
	}
	if params.PGNumMin != nil {
		form.Set("pg_num_min", strconv.Itoa(*params.PGNumMin))
	}
	if params.TargetSize != "" {
		form.Set("target_size", params.TargetSize)
	}
	if params.TargetSizeRatio != nil {
		form.Set("target_size_ratio", strconv.FormatFloat(*params.TargetSizeRatio, 'f', -1, 64))
	}
	if params.ErasureCoding != "" {
		if err := ValidateCephErasureCoding(params.ErasureCoding); err != nil {
			return "", err
		}
		form.Set("erasure-coding", params.ErasureCoding)
	}
	var upid string
	path := "/nodes/" + url.PathEscape(node) + "/ceph/pool"
	if err := c.doPost(ctx, path, form, &upid); err != nil {
		return "", fmt.Errorf("create ceph pool %s on %s: %w", params.Name, node, err)
	}
	return upid, nil
}

// CephPoolDestroyParams are destroypool's options (Pool.pm). RemoveStorages,
// which Proxmox's own Destroy always sends, also removes the pveceph-managed
// storages that use the pool (an external one, with monhost, is kept); nil
// sends nothing and leaves Proxmox's 0.
type CephPoolDestroyParams struct {
	RemoveStorages *bool
}

func (p CephPoolDestroyParams) query() string {
	if p.RemoveStorages == nil {
		return ""
	}
	return "?remove_storages=" + boolToPVE(*p.RemoveStorages)
}

// DeleteCephPool destroys a Ceph pool and its contents via
// DELETE /nodes/{node}/ceph/pool/{name}, returning the UPID of the resulting
// task. Singular for the same reason as CreateCephPool; PVE's destroypool runs
// in a fork_worker('cephdestroypool').
//
// The in-use check runs inside that worker (Pool.pm destroypool): while a
// storage that uses the pool holds disks, the task fails, after this call has
// returned its UPID. force, which skips the check, is not sent. Without
// remove_storages a pveceph-managed storage of the pool is left behind,
// pointing at nothing.
func (c *Client) DeleteCephPool(ctx context.Context, node, poolName string, params CephPoolDestroyParams) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	if err := validatePathSegment("ceph pool name", poolName); err != nil {
		return "", err
	}
	var upid string
	path := "/nodes/" + url.PathEscape(node) + "/ceph/pool/" + url.PathEscape(poolName) + params.query()
	if err := c.doDelete(ctx, path, &upid); err != nil {
		return "", fmt.Errorf("delete ceph pool %s on %s: %w", poolName, node, err)
	}
	return upid, nil
}

// cephOSDInOutActions are the mon-level OSD membership commands. Unlike the
// daemon actions below these run synchronously and return no task UPID.
var cephOSDInOutActions = map[string]bool{"in": true, "out": true}

// cephDaemonActions are the systemd-level Ceph daemon commands exposed at
// POST /nodes/{node}/ceph/{action}.
var cephDaemonActions = map[string]bool{"start": true, "stop": true, "restart": true}

// SetCephOSDIn marks an OSD "in" — eligible to hold data — via
// POST /nodes/{node}/ceph/osd/{osdid}/in. Ceph begins backfilling PGs onto it.
func (c *Client) SetCephOSDIn(ctx context.Context, node string, osdID int) error {
	return c.setCephOSDInOut(ctx, node, osdID, "in")
}

// SetCephOSDOut marks an OSD "out" via POST /nodes/{node}/ceph/osd/{osdid}/out.
// The daemon keeps running but Ceph remaps its PGs onto the remaining OSDs.
func (c *Client) SetCephOSDOut(ctx context.Context, node string, osdID int) error {
	return c.setCephOSDInOut(ctx, node, osdID, "out")
}

// setCephOSDInOut issues an OSD in/out mon command. Any node in the cluster can
// serve it — the request does not have to reach the OSD's own host.
func (c *Client) setCephOSDInOut(ctx context.Context, node string, osdID int, action string) error {
	if err := validateNodeName(node); err != nil {
		return err
	}
	if osdID < 0 {
		return fmt.Errorf("invalid OSD ID %d", osdID)
	}
	if !cephOSDInOutActions[action] {
		return fmt.Errorf("invalid OSD membership action %q", action)
	}
	path := "/nodes/" + url.PathEscape(node) + "/ceph/osd/" + strconv.Itoa(osdID) + "/" + action
	if err := c.doPost(ctx, path, nil, nil); err != nil {
		return fmt.Errorf("mark osd.%d %s on %s: %w", osdID, action, node, err)
	}
	return nil
}

// CephServiceAction starts, stops or restarts a Ceph daemon via
// POST /nodes/{node}/ceph/{action} with service=<type>.<id> (e.g. "osd.3"), and
// returns the UPID of the resulting Proxmox task.
//
// Unlike the in/out mon commands this is a systemd operation, so node MUST be
// the host actually running the daemon.
func (c *Client) CephServiceAction(ctx context.Context, node, service, action string) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	if !cephDaemonActions[action] {
		return "", fmt.Errorf("invalid ceph daemon action %q", action)
	}
	if !cephServicePattern.MatchString(service) {
		return "", fmt.Errorf("invalid ceph service name %q", service)
	}
	form := url.Values{}
	form.Set("service", service)

	var upid string
	path := "/nodes/" + url.PathEscape(node) + "/ceph/" + action
	if err := c.doPost(ctx, path, form, &upid); err != nil {
		return "", fmt.Errorf("%s ceph service %s on %s: %w", action, service, node, err)
	}
	return upid, nil
}

// CephSafety is Ceph's answer to "is it safe to stop this daemon".
type CephSafety struct {
	// Safe is Ceph's own verdict (its "ok-to-stop" returned 0).
	// A FlexBool: pve-manager before 9.1.18 sends 1/0, not a JSON boolean.
	Safe FlexBool `json:"safe"`
	// Status is Ceph's text, the reason an action is not safe; empty when Ceph
	// sent none.
	Status string `json:"status,omitempty"`
}

// CephCmdSafety asks GET /nodes/{node}/ceph/cmd-safety whether stopping a
// daemon is safe, as Proxmox's own console does before a Stop. The API takes
// only stop and destroy, so a restart is asked as a stop. It needs Sys.Audit on
// "/" and a reachable active manager, and node must be the daemon's host.
func (c *Client) CephCmdSafety(ctx context.Context, node, service, id, action string) (CephSafety, error) {
	if err := validateNodeName(node); err != nil {
		return CephSafety{}, err
	}
	if service != "osd" && service != "mon" && service != "mds" {
		return CephSafety{}, fmt.Errorf("invalid ceph service type %q", service)
	}
	if action != "stop" && action != "destroy" {
		return CephSafety{}, fmt.Errorf("invalid ceph safety action %q", action)
	}
	if !cephServicePattern.MatchString(service + "." + id) {
		return CephSafety{}, fmt.Errorf("invalid ceph service id %q", id)
	}
	q := url.Values{}
	q.Set("service", service)
	q.Set("id", id)
	q.Set("action", action)
	var out CephSafety
	if err := c.do(ctx, "/nodes/"+url.PathEscape(node)+"/ceph/cmd-safety?"+q.Encode(), &out); err != nil {
		return CephSafety{}, fmt.Errorf("ceph cmd-safety %s.%s on %s: %w", service, id, node, err)
	}
	return out, nil
}

// cephServicePattern mirrors the Proxmox API's own `service` parameter format,
// e.g. "osd.3", "mon.pve1". An unqualified type ("osd") would target every
// daemon of that type on the node, so the id suffix is required here.
var cephServicePattern = regexp.MustCompile(`^(mon|mds|osd|mgr)\.[A-Za-z0-9\-]{1,200}$`)
