package proxmox

import (
	"encoding/json"
	"log/slog"
	"net/url"
	"strconv"
)

// Proxmox's notification system (proxmox-notify, served by pve-manager's
// PVE/API2/Cluster/Notifications.pm under /cluster/notifications): targets
// (the endpoints, which send) and matchers (which route a notification to
// targets). It is not Nexara's own alert channels.

// NotifyEndpointTypes are the endpoint kinds Proxmox has, as its URLs spell them.
var NotifyEndpointTypes = []string{"sendmail", "smtp", "gotify", "webhook"}

// NotifyTarget is one row of the targets list: any endpoint, whatever its kind.
type NotifyTarget struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Comment string   `json:"comment,omitempty"`
	Disable FlexBool `json:"disable,omitempty"`
	// Origin is user-created, builtin or modified-builtin.
	Origin string `json:"origin,omitempty"`
}

// NotifyMatcher is a matcher as the list and the single read answer it. The
// list carries no digest; the single read does.
type NotifyMatcher struct {
	Name          string   `json:"name"`
	Comment       string   `json:"comment,omitempty"`
	Disable       FlexBool `json:"disable,omitempty"`
	InvertMatch   FlexBool `json:"invert-match,omitempty"`
	Mode          string   `json:"mode,omitempty"`
	MatchField    []string `json:"match-field,omitempty"`
	MatchSeverity []string `json:"match-severity,omitempty"`
	MatchCalendar []string `json:"match-calendar,omitempty"`
	Target        []string `json:"target,omitempty"`
	// Expression is the match expression as Proxmox stores it: JSON, as text.
	Expression string `json:"expression,omitempty"`
	Origin     string `json:"origin,omitempty"`
	Digest     string `json:"digest,omitempty"`
}

// NotifyEndpoint is one endpoint as its single read answers it: the fields the
// kind has, and its digest. Proxmox never returns an SMTP password or a Gotify
// token, and a webhook's secrets come back as their names only, so there is
// nothing secret here except what a webhook's URL, headers and body carry
// inline: the read is for those who manage the cluster.
type NotifyEndpoint struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Comment string   `json:"comment,omitempty"`
	Disable FlexBool `json:"disable,omitempty"`
	Origin  string   `json:"origin,omitempty"`
	Digest  string   `json:"digest,omitempty"`

	// sendmail and smtp
	Mailto      []string `json:"mailto,omitempty"`
	MailtoUser  []string `json:"mailto-user,omitempty"`
	FromAddress string   `json:"from-address,omitempty"`
	Author      string   `json:"author,omitempty"`

	// smtp; gotify has Server too
	Server   string  `json:"server,omitempty"`
	Port     FlexInt `json:"port,omitempty"`
	Mode     string  `json:"mode,omitempty"`
	Username string  `json:"username,omitempty"`

	// webhook. Header entries are name=<name>,value=<base64>; the secrets are
	// listed as name=<name> alone.
	URL         string   `json:"url,omitempty"`
	Method      string   `json:"method,omitempty"`
	Header      []string `json:"header,omitempty"`
	Body        string   `json:"body,omitempty"`
	SecretNames []string `json:"secret,omitempty"`
}

// NotifyMatcherField is a field a matcher can match on.
type NotifyMatcherField struct {
	Name string `json:"name"`
}

// NotifyMatcherFieldValue is a value Proxmox knows for a matcher field.
type NotifyMatcherFieldValue struct {
	Field   string `json:"field"`
	Value   string `json:"value"`
	Comment string `json:"comment,omitempty"`
}

// NotifySecret is a value a notification write carries that must not reach a
// log line or an error: an SMTP password, a Gotify token, a webhook's secret,
// and the headers and body of a webhook, which can hold a credential inline.
type NotifySecret string

func (NotifySecret) String() string   { return "REDACTED" }
func (NotifySecret) GoString() string { return `"REDACTED"` }

// LogValue keeps the value out of a slog attribute.
func (NotifySecret) LogValue() slog.Value { return slog.StringValue("REDACTED") }

// MarshalJSON keeps it out of a JSON rendering too; nothing sends these as JSON.
func (NotifySecret) MarshalJSON() ([]byte, error) { return json.Marshal("REDACTED") }

// NotifyEndpointCommon are the fields every endpoint kind has.
type NotifyEndpointCommon struct {
	Comment string
	Disable *bool
	// Delete names the settings an update clears; Digest pins an update to the
	// configuration the caller read.
	Delete []string
	Digest string
}

// NotifyEndpointParams is one endpoint kind's create or update, as a form.
type NotifyEndpointParams interface {
	EndpointType() string
	// Form is what Proxmox is sent, only for what is set: a create carries
	// the name, an update the delete list and the digest.
	Form(name string, update bool) url.Values
}

// notifyForm is a url.Values with the setters every builder here repeats.
type notifyForm url.Values

func (f notifyForm) set(key, value string) {
	if value != "" {
		url.Values(f).Set(key, value)
	}
}

func (f notifyForm) setList(key string, values []string) {
	for _, v := range values {
		url.Values(f).Add(key, v)
	}
}

func (f notifyForm) setSecrets(key string, values []NotifySecret) {
	for _, v := range values {
		url.Values(f).Add(key, string(v))
	}
}

func (f notifyForm) setBool(key string, value *bool) {
	if value == nil {
		return
	}
	url.Values(f).Set(key, "0")
	if *value {
		url.Values(f).Set(key, "1")
	}
}

// common writes the fields of every kind, and on an update the clearing and
// the digest, which a create does not take.
func (f notifyForm) common(name string, update bool, c NotifyEndpointCommon) {
	if !update {
		f.set("name", name)
	}
	f.set("comment", c.Comment)
	f.setBool("disable", c.Disable)
	if update {
		f.setList("delete", c.Delete)
		f.set("digest", c.Digest)
	}
}

// SendmailParams is a sendmail endpoint's create or update.
type SendmailParams struct {
	NotifyEndpointCommon
	Mailto, MailtoUser []string
	FromAddress        string
	Author             string
}

func (SendmailParams) EndpointType() string { return "sendmail" }

func (p SendmailParams) Form(name string, update bool) url.Values {
	f := notifyForm{}
	f.common(name, update, p.NotifyEndpointCommon)
	f.setList("mailto", p.Mailto)
	f.setList("mailto-user", p.MailtoUser)
	f.set("from-address", p.FromAddress)
	f.set("author", p.Author)
	return url.Values(f)
}

// SMTPParams is an SMTP endpoint's create or update. Port nil is not sent, so
// Proxmox picks the mode's port.
type SMTPParams struct {
	NotifyEndpointCommon
	Server             string
	Port               *int
	Mode               string
	Username           string
	Password           NotifySecret
	Mailto, MailtoUser []string
	FromAddress        string
	Author             string
}

func (SMTPParams) EndpointType() string { return "smtp" }

func (p SMTPParams) Form(name string, update bool) url.Values {
	f := notifyForm{}
	f.common(name, update, p.NotifyEndpointCommon)
	f.set("server", p.Server)
	if p.Port != nil {
		url.Values(f).Set("port", strconv.Itoa(*p.Port))
	}
	f.set("mode", p.Mode)
	f.set("username", p.Username)
	f.set("password", string(p.Password))
	f.setList("mailto", p.Mailto)
	f.setList("mailto-user", p.MailtoUser)
	f.set("from-address", p.FromAddress)
	f.set("author", p.Author)
	return url.Values(f)
}

// GotifyParams is a Gotify endpoint's create or update.
type GotifyParams struct {
	NotifyEndpointCommon
	Server string
	Token  NotifySecret
}

func (GotifyParams) EndpointType() string { return "gotify" }

func (p GotifyParams) Form(name string, update bool) url.Values {
	f := notifyForm{}
	f.common(name, update, p.NotifyEndpointCommon)
	f.set("server", p.Server)
	f.set("token", string(p.Token))
	return url.Values(f)
}

// WebhookParams is a webhook endpoint's create or update. Header and Secret
// entries are Proxmox's name=<name>,value=<base64> property strings, and Body
// is base64; an update's secret entry without a value keeps the stored one.
type WebhookParams struct {
	NotifyEndpointCommon
	URL    string
	Method string
	Header []NotifySecret
	Body   NotifySecret
	Secret []NotifySecret
}

func (WebhookParams) EndpointType() string { return "webhook" }

func (p WebhookParams) Form(name string, update bool) url.Values {
	f := notifyForm{}
	f.common(name, update, p.NotifyEndpointCommon)
	f.set("url", p.URL)
	f.set("method", p.Method)
	f.setSecrets("header", p.Header)
	f.set("body", string(p.Body))
	f.setSecrets("secret", p.Secret)
	return url.Values(f)
}

// NotifyMatcherParams is a matcher's create or update. Expression is exclusive
// with the match-*, mode and invert-match options, which Proxmox enforces.
type NotifyMatcherParams struct {
	Comment       string
	Disable       *bool
	InvertMatch   *bool
	Mode          string
	MatchField    []string
	MatchSeverity []string
	MatchCalendar []string
	Target        []string
	Expression    string
	Delete        []string
	Digest        string
}

// Form is what Proxmox is sent, only for what is set; name is a create's.
func (p NotifyMatcherParams) Form(name string, update bool) url.Values {
	f := notifyForm{}
	if !update {
		f.set("name", name)
	}
	f.set("comment", p.Comment)
	f.setBool("disable", p.Disable)
	f.setBool("invert-match", p.InvertMatch)
	f.set("mode", p.Mode)
	f.setList("match-field", p.MatchField)
	f.setList("match-severity", p.MatchSeverity)
	f.setList("match-calendar", p.MatchCalendar)
	f.setList("target", p.Target)
	f.set("expression", p.Expression)
	if update {
		f.setList("delete", p.Delete)
		f.set("digest", p.Digest)
	}
	return url.Values(f)
}
