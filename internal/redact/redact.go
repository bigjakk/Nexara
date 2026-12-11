// Package redact holds what Nexara keeps in place of a secret in a text it
// records or passes on, and how it finds the parts of a URL that can carry one.
package redact

import (
	"regexp"
	"strings"
)

// What a record keeps in place of a secret: Set for a value, Cleared for one
// sent empty, which clears it.
const (
	Set     = "(set)"
	Cleared = "(cleared)"
)

// The parts of a URL in a text that can carry a secret, each from the scheme's
// "://". Its userinfo runs to the last "@" before a "/", "?" or "#" ends the
// authority; white space does not end it, so a password holding a space goes
// whole, and prose with a "://" and a later "@" may lose the words between. Its
// query runs from the "?" after the path, and its fragment from the "#", to the
// ASCII white space (tab, line feed, form feed, carriage return, space), quote,
// angle bracket or backtick that ends the URL: a pre-signed URL's signature
// (X-Amz-Signature, X-Goog-Signature), a SAS token's sig, a private_token; an
// access_token or a share link's key. A "?" or "#" with nothing after it is
// left. migrations/000127_redact_audit_secrets applies the same three patterns,
// in the same order, to the rows written before them.
var (
	userinfoRe = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^/?#]*@`)
	queryRe    = regexp.MustCompile("([A-Za-z][A-Za-z0-9+.-]*://[^\\t\\n\\f\\r ?#\"'<>`]*)\\?[^\\t\\n\\f\\r #\"'<>`]+")
	fragmentRe = regexp.MustCompile("([A-Za-z][A-Za-z0-9+.-]*://[^\\t\\n\\f\\r #\"'<>`]*)#[^\\t\\n\\f\\r \"'<>`]+")
)

// URLs is s with the userinfo, the query and the fragment of every URL in it
// each kept as Set: "https://(set)@host/path?(set)#(set)". The scheme, host and
// path stay, so a record still says where the URL went.
func URLs(s string) string {
	if !strings.Contains(s, "://") {
		return s
	}
	s = userinfoRe.ReplaceAllString(s, "${1}"+Set+"@")
	s = queryRe.ReplaceAllString(s, "${1}?"+Set)
	return fragmentRe.ReplaceAllString(s, "${1}#"+Set)
}

// TargetURL is a URL whose path is a secret too — a chat webhook's (Slack,
// Discord, Teams), a bot's token (Telegram) — kept as its scheme and host alone:
// its userinfo becomes "(set)@" and whatever follows the host "/(set)". A text
// with no "://" in it cannot be told apart from its secret and is kept as Set.
func TargetURL(s string) string {
	scheme, rest, ok := strings.Cut(s, "://")
	if !ok {
		return Set
	}
	authority, tail := rest, ""
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		authority, tail = rest[:i], rest[i:]
	}
	if i := strings.LastIndex(authority, "@"); i >= 0 {
		authority = Set + "@" + authority[i+1:]
	}
	if tail != "" && tail != "/" {
		tail = "/" + Set
	}
	return scheme + "://" + authority + tail
}

// The credentials a task log can print outside a URL: an API token's header
// value ("PVEAPIToken=user@realm!id=secret", or after a space), a bearer token,
// a name holding "password", "secret", "token" or "key" with its value after "="
// or ":" (a quoted value whole, any other to the white space, so a password
// holding "," or ";" goes whole), the value of a "--password"-style flag, a
// ceph-volume "auth(key=...)", an AWS access key id, and the rest of a line that
// says a notification failed (its target's URL path can hold a token). Only a
// value after the name stays out, so a UPID, a volume id, a path or a percentage
// stays.
var (
	apiTokenRe  = regexp.MustCompile(`(?i)\b((?:PVE|PBS)APIToken(?:[=:][ \t]*|[ \t]+))[^\s"',;]+`)
	bearerRe    = regexp.MustCompile(`(?i)\b(Bearer\s+)[A-Za-z0-9._~+/=-]{8,}`)
	assignRe    = regexp.MustCompile(`(?i)([\w.-]*(?:password|passwd|passphrase|secret|token|api[_-]?key|access[_-]?key|secret[_-]?key|private[_-]?key)[\w.-]*["']?[ \t]*[=:][ \t]*)(?:"[^"\n]*"|'[^'\n]*'|\(set\)|\S+)`)
	flagRe      = regexp.MustCompile(`(?i)(--[\w-]*(?:password|passwd|passphrase|secret|token|api-key)[\w-]*[ \t]+)[^\s-]\S*`)
	cephAuthRe  = regexp.MustCompile(`(\bauth\(key=)(?:\(set\)|[^)\s]+)`)
	accessKeyRe = regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)
	notifyRe    = regexp.MustCompile(`(?i)(could not notify via target\b).*`)
)

// Text is s as URLs leaves it, with the other credentials a task log can print
// kept as Set too: see apiTokenRe and its siblings.
func Text(s string) string {
	s = URLs(s)
	s = notifyRe.ReplaceAllString(s, "${1} "+Set)
	s = apiTokenRe.ReplaceAllString(s, "${1}"+Set)
	s = bearerRe.ReplaceAllString(s, "${1}"+Set)
	s = assignRe.ReplaceAllString(s, "${1}"+Set)
	s = flagRe.ReplaceAllString(s, "${1}"+Set)
	s = cephAuthRe.ReplaceAllString(s, "${1}"+Set)
	return accessKeyRe.ReplaceAllString(s, Set)
}
