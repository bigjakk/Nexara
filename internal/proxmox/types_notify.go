package proxmox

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
