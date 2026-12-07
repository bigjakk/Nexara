package handlers

import (
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/redact"
)

// cephSecretFragments are the words that, anywhere inside a configuration key,
// mark its value as a credential: mgr modules keep their passwords
// (mgr/influx/password, GRAFANA_API_PASSWORD), RGW its Keystone and LDAP
// secrets and tokens, and the dashboard its API keys.
var cephSecretFragments = []string{
	"password", "passwd", "passphrase", "secret", "token", "credential", "apikey",
}

// cephSecretWords are whole words (a key is split at every character that is
// not a letter or a digit) that mark a credential.
var cephSecretWords = map[string]bool{
	"key": true, "keys": true, "pass": true, "pw": true, "pwd": true, "psk": true,
	"creds": true, "bearer": true, "jwt": true, "cookie": true, "otp": true,
}

// cephSecretName reports whether a Ceph configuration key (an option name, a
// mgr module's "mgr/<module>/<option>", a ceph.conf key) holds a credential.
// Besides the fragments and words above, a word that ends in "key" or "keys"
// (access_key, ssl_key) or starts with "key" (keydata, keyfile) counts;
// "keyring" and "keystone" do not: a file path and a service name. A false
// positive hides a path or a flag, a false negative leaks a credential, so the
// match is wide.
func cephSecretName(name string) bool {
	lower := strings.ToLower(name)
	for _, f := range cephSecretFragments {
		if strings.Contains(lower, f) {
			return true
		}
	}
	for _, w := range strings.FieldsFunc(lower, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	}) {
		if w == "keyring" || w == "keystone" {
			continue
		}
		if cephSecretWords[w] || strings.HasSuffix(w, "key") || strings.HasSuffix(w, "keys") || strings.HasPrefix(w, "key") {
			return true
		}
	}
	return false
}

// cephSecretShape finds a credential by what it looks like, whatever it is
// called or whether it is commented out: a cephx key, a JWT, a PEM block
// (plain or base64-encoded).
var cephSecretShape = regexp.MustCompile(
	`AQ[A-Za-z0-9+/]{36}==|eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]*|-----BEGIN|LS0tLS1CRUdJT`)

// cephConfigMasked is what a masked ceph.conf value reads as in the file view.
const cephConfigMasked = redact.Set

// cephBareCredentials is "user:pass@host" without a scheme, as a proxy value
// is written; an email has no ":" before its "@".
var cephBareCredentials = regexp.MustCompile(`(^|[\s,;=])[^\s:/@,;=]+:[^\s@,;]+@([^\s@]+)`)

// cephJSONHasSecret reports whether a value is a JSON object or array holding,
// at any depth, a key that names a credential (Tentacle's
// mgr/dashboard/MULTICLUSTER_CONFIG holds a remote cluster's token and
// prometheus_access_info password).
func cephJSONHasSecret(value string) bool {
	v := strings.TrimSpace(value)
	if v == "" || (v[0] != '{' && v[0] != '[') {
		return false
	}
	var doc any
	if json.Unmarshal([]byte(v), &doc) != nil {
		return false
	}
	var walk func(any) bool
	walk = func(n any) bool {
		switch x := n.(type) {
		case map[string]any:
			for k, c := range x {
				if cephSecretName(k) || walk(c) {
					return true
				}
			}
		case []any:
			for _, c := range x {
				if walk(c) {
					return true
				}
			}
		}
		return false
	}
	return walk(doc)
}

// maskCephConfigValue returns the value to show and whether anything was
// hidden or altered: the whole value under a credential's name, of a
// credential's shape or holding a credential key in JSON; else any URL's
// userinfo, query and fragment, and a scheme-less proxy's password.
func maskCephConfigValue(name, value string) (string, bool) {
	if cephSecretName(name) || cephSecretShape.MatchString(value) || cephJSONHasSecret(value) {
		return "", true
	}
	shown := redactCephURLs(value)
	return shown, shown != value
}

func redactCephURLs(v string) string {
	if strings.Contains(v, "://") {
		return redact.URLs(v)
	}
	return cephBareCredentials.ReplaceAllString(v, "${1}"+cephConfigMasked+"@${2}")
}

// cephConfigLine is a ceph.conf "key = value" line; group 2 is the value.
var cephConfigLine = regexp.MustCompile(`^\s*([^\s#;\[=][^=]*?)\s*=\s*(.*?)\s*$`)

// cephCommentPrefix is the "#" or ";" a commented-out line starts with.
var cephCommentPrefix = regexp.MustCompile(`^\s*[#;]+\s*`)

// cephLineBreak is every line ending Ceph's config parser takes.
var cephLineBreak = regexp.MustCompile(`\r\n|\r|\n`)

// maskCephConfigText hides every credential in the text of ceph.conf. Only the
// value span of a key line is replaced, so the indent and key stay. A
// commented-out line is tested as if it were live; the lines a trailing
// backslash continues belong to their key; a PEM block goes whole; a
// credential's shape is replaced wherever it stands, headers and comments
// included; and a URL loses its userinfo and query.
func maskCephConfigText(text string) string {
	lines := cephLineBreak.Split(text, -1)
	contSecret, continued, inPEM := false, false, false
	for i, line := range lines {
		switch {
		case inPEM:
			lines[i] = cephConfigMasked
			inPEM = !strings.Contains(line, "-----END")
			continue
		case continued:
			continued = strings.HasSuffix(strings.TrimRight(line, " \t"), `\`)
			if contSecret {
				lines[i] = cephConfigMasked
				continue
			}
			lines[i] = redactCephURLs(line)
		case strings.Contains(line, "-----BEGIN"):
			lines[i] = maskCephValueSpan(line)
			inPEM = !strings.Contains(line, "-----END")
			continue
		default:
			body := line
			if c := cephCommentPrefix.FindString(line); c != "" {
				body = line[len(c):]
			}
			base := len(line) - len(body)
			if m := cephConfigLine.FindStringSubmatchIndex(body); m != nil {
				key, value := body[m[2]:m[3]], body[m[4]:m[5]]
				contSecret = cephSecretName(key)
				continued = strings.HasSuffix(value, `\`)
				if contSecret {
					lines[i] = line[:base+m[4]] + cephConfigMasked
					continue
				}
				lines[i] = line[:base+m[4]] + redactCephURLs(value) + line[base+m[5]:]
			} else {
				lines[i] = redactCephURLs(line)
			}
		}
		lines[i] = cephSecretShape.ReplaceAllString(lines[i], cephConfigMasked)
	}
	return strings.Join(lines, "\n")
}

// maskCephValueSpan replaces the value of a key line, or the whole line.
func maskCephValueSpan(line string) string {
	if m := cephConfigLine.FindStringSubmatchIndex(line); m != nil {
		return line[:m[4]] + cephConfigMasked
	}
	return cephConfigMasked
}

// cephConfigReadError keeps a failed read from echoing Proxmox's text, which
// for a configuration read may quote a value: 4xx answers pass as they are,
// a 5xx becomes a fixed 502 sentence.
func cephConfigReadError(err error) error {
	var fe *fiber.Error
	if err != nil && errors.As(err, &fe) && fe.Code >= 500 {
		slog.Warn("ceph configuration read failed", "status", fe.Code)
		return fiber.NewError(fiber.StatusBadGateway, "Proxmox could not read the Ceph configuration")
	}
	return err
}

type cephConfigTextResponse struct {
	Text string `json:"text"`
}

// cephConfigEntryResponse is one row of the configuration database. Masked
// says the value was hidden (empty) or altered.
type cephConfigEntryResponse struct {
	Section            string `json:"section"`
	Name               string `json:"name"`
	Value              string `json:"value"`
	Level              string `json:"level,omitempty"`
	CanUpdateAtRuntime bool   `json:"can_update_at_runtime"`
	Mask               string `json:"mask,omitempty"`
	Masked             bool   `json:"masked"`
}

// auditCephConfigRead records a successful read of the configuration: masking
// cannot be complete, so the read is a manage:ceph one and is on the record,
// as the node report is.
func auditCephConfigRead(c fiber.Ctx, h *CephHandler, clusterID uuid.UUID, view string) {
	details, _ := json.Marshal(map[string]string{"view": view})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "ceph", "config", "read_config", details)
}

// GetConfigRaw handles GET /api/v1/clusters/:cluster_id/ceph/config/raw. The
// text of ceph.conf is cluster-wide, so any member with Ceph answers; its
// credentials are masked before it leaves.
func (h *CephHandler) GetConfigRaw(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	text, err := cephRead(h, c, clusterID, (*proxmox.Client).GetCephConfigRaw)
	if err != nil {
		return cephConfigReadError(err)
	}
	auditCephConfigRead(c, h, clusterID, "raw")
	return c.JSON(cephConfigTextResponse{Text: maskCephConfigText(text)})
}

// GetConfigDB handles GET /api/v1/clusters/:cluster_id/ceph/config/db. A value
// under a credential's name never leaves Nexara: it is blanked and flagged.
func (h *CephHandler) GetConfigDB(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	entries, err := cephRead(h, c, clusterID, (*proxmox.Client).GetCephConfigDB)
	if err != nil {
		return cephConfigReadError(err)
	}
	auditCephConfigRead(c, h, clusterID, "db")
	out := make([]cephConfigEntryResponse, len(entries))
	for i, e := range entries {
		// A mask ("host:name", "class:ssd") is a placement, never a secret.
		value, masked := maskCephConfigValue(e.Name, e.Value)
		out[i] = cephConfigEntryResponse{Section: e.Section, Name: e.Name, Value: value, Level: e.Level,
			CanUpdateAtRuntime: bool(e.CanUpdateAtRuntime), Mask: e.Mask, Masked: masked}
	}
	return RespondItems(c, out)
}

// GetCrush handles GET /api/v1/clusters/:cluster_id/ceph/crush.
func (h *CephHandler) GetCrush(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	text, err := cephRead(h, c, clusterID, (*proxmox.Client).GetCephCrush)
	if err != nil {
		return err
	}
	return c.JSON(cephConfigTextResponse{Text: text})
}
