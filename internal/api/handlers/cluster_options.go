package handlers

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/pvefield"
	"github.com/bigjakk/nexara/internal/redact"
)

// ClusterOptionsHandler handles cluster options and datacenter config endpoints.
type ClusterOptionsHandler struct {
	queries       *db.Queries
	encryptionKey string
	eventPub      *events.Publisher
}

// NewClusterOptionsHandler creates a new ClusterOptionsHandler.
func NewClusterOptionsHandler(queries *db.Queries, encryptionKey string, eventPub *events.Publisher) *ClusterOptionsHandler {
	return &ClusterOptionsHandler{queries: queries, encryptionKey: encryptionKey, eventPub: eventPub}
}

func (h *ClusterOptionsHandler) createProxmoxClient(c fiber.Ctx, clusterID uuid.UUID) (*proxmox.Client, error) {
	return CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
}

// clusterOptionsAudit is the details of an options write: the NAMES of the
// options it set and of the ones it cleared, never their values. http_proxy can
// carry credentials and view:audit is granted to every Viewer; the names are
// what a History row needs to say what changed. action is the key these rows
// have always carried. Taken from the typed params rather than a list of keys,
// so an option added to the struct is covered without anyone remembering to.
// keep, when not nil, keeps the names to those it holds: what the write moved
// (movedFields), as the options page sends its whole form.
func clusterOptionsAudit(action string, req proxmox.UpdateClusterOptionsParams, keep func(string) bool) map[string]any {
	if keep == nil {
		keep = func(string) bool { return true }
	}
	settings := []string{}
	v := reflect.ValueOf(req)
	for i := 0; i < v.NumField(); i++ {
		if f := v.Field(i); f.Kind() == reflect.Pointer && !f.IsNil() {
			if name, _, _ := strings.Cut(v.Type().Field(i).Tag.Get("json"), ","); keep(name) {
				settings = append(settings, name)
			}
		}
	}
	cleared := []string{}
	for _, name := range strings.Split(req.Delete, ",") {
		if name = strings.TrimSpace(name); name != "" && keep(name) {
			cleared = append(cleared, name)
		}
	}
	return map[string]any{"action": action, "settings": settings, "cleared": cleared}
}

// GetOptions handles GET /clusters/:cluster_id/options.
func (h *ClusterOptionsHandler) GetOptions(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	// view:cluster is every Viewer, and http_proxy may carry user:password@.
	// Proxmox shows it only to Sys.Audit on /; here manage:cluster, the
	// permission to edit it, stands in. A failed check fails the read.
	canManage, err := hasClusterPerm(c, "manage", "cluster", clusterID)
	if err != nil {
		return err
	}
	opts, err := pxClient.GetClusterOptions(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(clusterOptionsView(*opts, canManage))
}

// clusterOptionsResponse is what GET .../options sends. It is its own type,
// filled field by field by clusterOptionsView, rather than proxmox.ClusterOptions
// with fields blanked: the other way round, a field added to ClusterOptions
// reaches every Viewer until somebody remembers to blank it, and this way it
// reaches nobody until somebody decides (TestClusterOptionsViewClassifiesEveryField).
// The tags match proxmox.ClusterOptions, which the dialog reads.
type clusterOptionsResponse struct {
	Console        string                 `json:"console,omitempty"`
	Keyboard       string                 `json:"keyboard,omitempty"`
	Language       string                 `json:"language,omitempty"`
	EmailFrom      string                 `json:"email_from,omitempty"`
	HTTPProxy      string                 `json:"http_proxy,omitempty"`
	MacPrefix      string                 `json:"mac_prefix,omitempty"`
	Migration      interface{}            `json:"migration,omitempty"`
	Replication    proxmox.PropertyObject `json:"replication,omitempty"`
	BWLimit        interface{}            `json:"bwlimit,omitempty"`
	NextID         interface{}            `json:"next-id,omitempty"`
	HA             interface{}            `json:"ha,omitempty"`
	Fencing        string                 `json:"fencing,omitempty"`
	CRS            interface{}            `json:"crs,omitempty"`
	MaxWorkers     proxmox.FlexInt        `json:"max_workers,omitempty"`
	Description    string                 `json:"description,omitempty"`
	U2F            proxmox.PropertyObject `json:"u2f,omitempty"`
	WebAuthn       proxmox.PropertyObject `json:"webauthn,omitempty"`
	TokenPolicy    proxmox.PropertyObject `json:"token-policy,omitempty"`
	ConsentText    string                 `json:"consent-text,omitempty"`
	Location       string                 `json:"location,omitempty"`
	RegisteredTags proxmox.SemicolonList  `json:"registered-tags,omitempty"`
	UserTagAccess  interface{}            `json:"user-tag-access,omitempty"`
	TagStyle       interface{}            `json:"tag-style,omitempty"`
	AllowedTags    []string               `json:"allowed-tags,omitempty"`
}

// clusterOptionsView shapes the options read. Proxmox's digest is nothing
// Nexara uses and is never copied. view:cluster is every Viewer, so a Viewer
// gets the http_proxy with its credentials masked (Proxmox shows it only to
// Sys.Audit on /; manage:cluster stands in) and no notes (GetDescription).
func clusterOptionsView(opts proxmox.ClusterOptions, canManage bool) clusterOptionsResponse {
	view := clusterOptionsResponse{
		Console: opts.Console, Keyboard: opts.Keyboard, Language: opts.Language, EmailFrom: opts.EmailFrom,
		HTTPProxy: opts.HTTPProxy, MacPrefix: opts.MacPrefix, Migration: opts.Migration,
		Replication: opts.Replication, BWLimit: opts.BWLimit, NextID: opts.NextID, HA: opts.HA,
		Fencing: opts.Fencing, CRS: opts.CRS, MaxWorkers: opts.MaxWorkers, U2F: opts.U2F,
		WebAuthn: opts.WebAuthn, TokenPolicy: opts.TokenPolicy, ConsentText: opts.ConsentText,
		Location: opts.Location, RegisteredTags: opts.RegisteredTags, UserTagAccess: opts.UserTagAccess,
		TagStyle: opts.TagStyle, AllowedTags: opts.AllowedTags,
	}
	if canManage {
		view.Description = opts.Description
	} else {
		view.HTTPProxy = maskProxyCredentials(opts.HTTPProxy)
	}
	return view
}

// maskProxyCredentials replaces everything of an http_proxy value before its
// last "@" with the redact marker. It does not parse the URL: apt ends the
// authority only at "/", so a raw "#" or "?" in a password is still userinfo
// to it, and net/url would print the tail of it as a fragment or query.
func maskProxyCredentials(raw string) string {
	at := strings.LastIndexByte(raw, '@')
	if at < 0 {
		return raw
	}
	scheme, _, ok := strings.Cut(raw, "://")
	if !ok || strings.ContainsAny(scheme, "/?#@") {
		return redact.Set
	}
	return scheme + "://" + redact.Set + "@" + raw[at+1:]
}

// UpdateOptions handles PUT /clusters/:cluster_id/options.
//
// Every property is read as a POINTER, so that omitting a key means "do
// not send this property to Proxmox" and sending it empty means "send it
// empty" — the distinction the bound struct expressed with *string, and
// which the OptX reads below now carry in their supplied flag (a flag no
// declared default sets — apischema.Property.Default). The names are the
// wire names Proxmox itself uses, hyphens and all.
func (h *ClusterOptionsHandler) UpdateOptions(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	req := proxmox.UpdateClusterOptionsParams{
		Console:        optStringPtr(p.OptString("console")),
		Keyboard:       optStringPtr(p.OptString("keyboard")),
		Language:       optStringPtr(p.OptString("language")),
		EmailFrom:      optStringPtr(p.OptString("email_from")),
		HTTPProxy:      optStringPtr(p.OptString("http_proxy")),
		MacPrefix:      optStringPtr(p.OptString("mac_prefix")),
		Migration:      optStringPtr(p.OptString("migration")),
		Replication:    optStringPtr(p.OptString("replication")),
		BWLimit:        optStringPtr(p.OptString("bwlimit")),
		NextID:         optStringPtr(p.OptString("next-id")),
		HA:             optStringPtr(p.OptString("ha")),
		Fencing:        optStringPtr(p.OptString("fencing")),
		CRS:            optStringPtr(p.OptString("crs")),
		MaxWorkers:     optIntPtr(p.OptInt("max_workers")),
		Description:    optStringPtr(p.OptString("description")),
		U2F:            optStringPtr(p.OptString("u2f")),
		WebAuthn:       optStringPtr(p.OptString("webauthn")),
		TokenPolicy:    optStringPtr(p.OptString("token-policy")),
		ConsentText:    optStringPtr(p.OptString("consent-text")),
		Location:       optStringPtr(p.OptString("location")),
		RegisteredTags: optStringPtr(p.OptString("registered-tags")),
		UserTagAccess:  optStringPtr(p.OptString("user-tag-access")),
		TagStyle:       optStringPtr(p.OptString("tag-style")),
		Delete:         p.String("delete"),
	}
	// A Viewer-masked value saved back would overwrite the real credential.
	if hp := req.HTTPProxy; hp != nil && (*hp == redact.Set || strings.Contains(*hp, "://"+redact.Set+"@")) {
		return fiber.NewError(fiber.StatusBadRequest, "http_proxy holds the masked placeholder; enter the full proxy URL")
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	read := readBefore(c.Context(), pxClient)
	before := read(proxmox.ObserveClusterOptions(), nil)
	if err := pxClient.SetClusterOptions(c.Context(), req); err != nil {
		return mapClusterOptionsWriteError(err)
	}
	moved, ok := movedFields(before, read(proxmox.ObserveClusterOptions(), nil), pvefield.ClusterOptions)
	var details map[string]any
	if ok {
		details = clusterOptionsAudit("update_options", req, func(name string) bool { return slices.Contains(moved, name) })
	} else {
		details = clusterOptionsAudit("update_options", req, nil)
		details["fields_unverified"] = true
	}
	audit, _ := json.Marshal(details)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "cluster_options", clusterID.String(), "updated", audit)
	return c.JSON(fiber.Map{"status": "ok"})
}

// GetDescription handles GET /clusters/:cluster_id/description, the
// datacenter's notes. Its route is gated on manage:cluster, not view:cluster:
// notes are free text that often holds credentials, and every Viewer holds
// view:cluster. GetOptions leaves them out for the same callers.
func (h *ClusterOptionsHandler) GetDescription(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	opts, err := pxClient.GetClusterOptions(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(fiber.Map{"description": opts.Description})
}

// UpdateDescription handles PUT /clusters/:cluster_id/description.
//
// The description is forwarded unconditionally rather than as a tri-state:
// this route exists to SET it, and an omitted key has always cleared it
// because the bound struct's zero value was an empty string whose address
// was taken regardless. The schema's Default of "" states that rather than
// changing it.
func (h *ClusterOptionsHandler) UpdateDescription(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	description := p.String("description")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	req := proxmox.UpdateClusterOptionsParams{Description: &description}
	if err := pxClient.SetClusterOptions(c.Context(), req); err != nil {
		return mapClusterOptionsWriteError(err)
	}
	details, _ := json.Marshal(clusterOptionsAudit("update_description", req, nil))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "cluster_options", clusterID.String(), "description_updated", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// mapClusterOptionsWriteError adds the answer a long note can get that the shared
// mapping would call a gateway failure: pveproxy refusing the body as too large
// (413). Before 8.4 it takes 64 KiB once encoded, less than the notes' declared bound.
func mapClusterOptionsWriteError(err error) error {
	if isProxmoxBodyTooLarge(err) {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, proxmoxRequestTooLargeMessage)
	}
	return mapProxmoxError(err)
}

// GetTags handles GET /clusters/:cluster_id/tags.
func (h *ClusterOptionsHandler) GetTags(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	opts, err := pxClient.GetClusterOptions(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(fiber.Map{
		"registered_tags": opts.RegisteredTags,
		"user_tag_access": opts.UserTagAccess,
		"tag_style":       opts.TagStyle,
	})
}

// UpdateTags handles PUT /clusters/:cluster_id/tags.
//
// The three parameters keep their UNDERSCORED wire names, which are not
// the hyphenated ones Proxmox uses and the options endpoint forwards. The
// client translates; renaming them here would break every existing caller.
func (h *ClusterOptionsHandler) UpdateTags(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	// Only the tag options are this route's to clear; the rest go through /options.
	for _, name := range strings.Split(p.String("delete"), ",") {
		switch strings.TrimSpace(name) {
		case "", "registered-tags", "user-tag-access", "tag-style":
		default:
			return fiber.NewError(fiber.StatusBadRequest, "delete: only registered-tags, user-tag-access and tag-style can be cleared here")
		}
	}
	req := proxmox.UpdateClusterOptionsParams{
		RegisteredTags: optStringPtr(p.OptString("registered_tags")),
		UserTagAccess:  optStringPtr(p.OptString("user_tag_access")),
		TagStyle:       optStringPtr(p.OptString("tag_style")),
		Delete:         p.String("delete"),
	}
	if err := pxClient.SetClusterOptions(c.Context(), req); err != nil {
		return mapProxmoxError(err)
	}
	details, _ := json.Marshal(clusterOptionsAudit("update_tags", req, nil))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "cluster_options", clusterID.String(), "tags_updated", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// GetClusterConfig handles GET /clusters/:cluster_id/config.
func (h *ClusterOptionsHandler) GetClusterConfig(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	cfg, err := pxClient.GetClusterConfig(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(cfg)
}

// GetJoinInfo handles GET /clusters/:cluster_id/config/join.
func (h *ClusterOptionsHandler) GetJoinInfo(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	info, err := pxClient.GetClusterJoinInfo(c.Context())
	if err != nil {
		// A node that is not in a cluster is not a failure. PVE answers
		// 424 for it, which mapProxmoxError would render as a 502 and the
		// SPA as an error banner — hiding its own empty state for exactly
		// this case ("No join info available. This may be a standalone
		// node.", ClusterOptionsTab.tsx), which is gated on !isError.
		//
		// The two sibling routes under /config handle it the same way, in
		// the client; this one is handled here because GetClusterJoinInfo
		// is where they detect it, so it must keep returning the error.
		if proxmox.IsNotInClusterError(err) {
			return c.JSON(&proxmox.ClusterJoinInfo{})
		}
		return mapProxmoxError(err)
	}
	return c.JSON(info)
}

// ListCorosyncNodes handles GET /clusters/:cluster_id/config/nodes.
func (h *ClusterOptionsHandler) ListCorosyncNodes(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	nodes, err := pxClient.GetCorosyncNodes(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, nodes)
}
