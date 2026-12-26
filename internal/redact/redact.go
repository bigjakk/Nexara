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

// The credentials a task log can print outside a URL: an API token's or auth
// cookie's header value ("PVEAPIToken=user@realm!id=secret", or after a space), a
// Basic authorization, a whole token id and its secret ("user@realm!id=secret",
// PBS's "user@realm!id:secret", a quote or blanks between, blanks around a colon only
// before a quote or a UUID: "…!id: permission denied" is a message), a Proxmox ticket, a
// bearer token, an XML element named for a secret, a name holding "password",
// "secret", "token" or an API, access or private key with its value after "=", ":"
// or "=>" (a quoted value whole, any other to the white space, so a password holding
// "," or ";" goes whole), the value of a "--password"-style flag, a Ceph key and the
// value of a line that is a key, an AWS access key id, and the rest of a line that
// says a notification failed (its
// target's URL path can hold a token). Only a value after the name stays out, so a
// UPID, a volume id, a path or a percentage stays.
const secretWords = `password|passwd|passphrase|secret|token|api[_-]?key|access[_-]?key|private[_-]?key`

var (
	apiTokenRe    = regexp.MustCompile(`(?i)\b((?:PVE|PBS)(?:APIToken|AuthCookie)(?:[=:][ \t]*|[ \t]+))[^\s"',;]+`)
	basicAuthRe   = regexp.MustCompile(`(?i)\b((?:Proxy-)?Authorization:[ \t]*Basic[ \t]+)[A-Za-z0-9+/=]+`)
	tokenRe       = regexp.MustCompile(`([^\s:/@"'=]+@\w[\w.-]*!\w[\w.-]*["']?(?:[ \t]*=[ \t]*["']?|:["']?|[ \t]*:[ \t]*["']))[A-Za-z0-9][^\s"',;]*`)
	tokenSpacedRe = regexp.MustCompile(`([^\s:/@"'=]+@\w[\w.-]*!\w[\w.-]*["']?[ \t]*:[ \t]*["']?)[0-9A-Fa-f]{8}-[0-9A-Fa-f-]{8,}`)
	// spacelessUserinfoRe is a URL's userinfo with no white space in it, masked before the
	// other passes can read part of a password as a name and a value (URLs runs last).
	spacelessUserinfoRe = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^/?#\s]*@`)
	ticketRe            = regexp.MustCompile(`\b(?:PVE|PBS)[A-Z]*:(?:[^\s:]*:)*[0-9A-Fa-f]{8}::[A-Za-z0-9+/=]+`)
	// upidRe is a whole UPID, Proxmox VE's or PBS's (with a task id), at a word's start:
	// its last field is a user, or a user and token id, and a colon.
	upidRe   = regexp.MustCompile(`^UPID:[^\s:]+:[0-9A-Fa-f]{8}:[0-9A-Fa-f]{8,9}:(?:[0-9A-Fa-f]{8}:)?[0-9A-Fa-f]{8}:[^\s:]+:[^\s:]*:[^\s:@]+@[^\s:]+:`)
	bearerRe = regexp.MustCompile(`(?i)\b(Bearer\s+)[A-Za-z0-9._~+/=-]{8,}`)
	// xmlSecretRe's attributes are name=value pairs, quoted or not: a bare word after the
	// name is prose ("<token bucket>"), not XML.
	xmlSecretRe = regexp.MustCompile(`(?i)(<(?:[\w.-]+:)?[\w.-]*(?:` + secretWords + `)[\w.-]*(?:\s+[\w.:-]+=(?:"[^"]*"|'[^']*'|[^\s>"']+))*\s*>)[^<]*`)
	// A name and its value are two patterns: replaceValues finds the names in one pass
	// and reads a value only where it keeps it. A name may end in an escaped quote
	// (JSON inside a string), and a value be one.
	assignNameRe  = regexp.MustCompile(`(?i)[\w.-]*(?:` + secretWords + `)[\w.-]*\\?["']?[ \t]*(?:=>|[=:])[ \t]*`)
	assignValueRe = regexp.MustCompile(`^(?:\\"[^"\n]*"?|"(?:[^"\\\n]|\\.)*"?|'(?:[^'\\\n]|\\.)*'?|\(set\)|\S+)`)
	flagNameRe    = regexp.MustCompile(`(?i)--[\w-]*(?:` + secretWords + `)[\w-]*[ \t]+`)
	flagValueRe   = regexp.MustCompile(`^(?:"(?:[^"\\\n]|\\.)*"?|'(?:[^'\\\n]|\\.)*'?|[^\s-]\S*)`)
	secretNameRe  = regexp.MustCompile(`(?i)` + secretWords)
	// secretPathRe is a name whose value is the path of a secret, not the secret.
	secretPathRe = regexp.MustCompile(`(?:password|passwd|passphrase|secret|token|key)[_-]?file$`)
	// sourceFileRe is a source file's name and the colon a stack trace puts after it, and
	// positionRe what follows: the line, or the line and column, of a crash.
	sourceFileRe = regexp.MustCompile(`\.(?:go|js):$`)
	positionRe   = regexp.MustCompile(`^\d+(?::\d+)?(?:[\s)]|$)`)
	// callRe is what Go puts before the reason a call failed. The address can end in what
	// reads as a name: `Post "https://h.example.com/api/oauth2/token": EOF`.
	callRe     = regexp.MustCompile(`\b(?:Get|Head|Post|Put|Patch|Delete|parse) "https?://[^"\s]*":[ \t]+`)
	cephAuthRe = regexp.MustCompile(`(\bauth\(key=)(?:\(set\)|[^)\s]+)`)
	cephKeyRe  = regexp.MustCompile(`\bAQ[A-Za-z0-9+/]{36}==`)
	// keyLineRe is a line that is a key and its value, as a Ceph keyring ("key = …") and
	// "ceph auth ls" ("key: …") print one, whatever the key's shape.
	keyLineRe   = regexp.MustCompile(`(?im)^([ \t]*key[ \t]*[:=][ \t]*)(?:"[^"\n]*"?|'[^'\n]*'?|\S+)`)
	accessKeyRe = regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)
	notifyRe    = regexp.MustCompile("(?i)(could not notify via target\\b(?:[ \t]+(?:'[^'\n]*'|`[^`\n]*`|\"[^\"\n]*\"))?).*")
)

// words is where the word holding a position starts, and where a UPID that starts it
// ends, for positions asked in order, so that asking costs one pass over the text.
type words struct {
	s           string
	scanned, at int // s[:scanned] has been read; at is where its last word starts
	upidOf      int // 1 + the word start the UPID end below was read for; 0: none read
	upidEnd     int // the end of that word's UPID, or -1 when it starts with none
}

func (w *words) startOf(i int) int {
	for ; w.scanned < i; w.scanned++ {
		if strings.IndexByte(" \t\r\n\"'=([{", w.s[w.scanned]) >= 0 {
			w.at = w.scanned + 1
		}
	}
	return w.at
}

// upidColon reports whether position i is the colon that ends a UPID (upidRe), after
// its user and token id, with no secret glued to it: what precedes it there is not a
// token and its secret.
func (w *words) upidColon(i int) bool {
	if i+1 < len(w.s) && strings.IndexByte(tokenSecretChars, w.s[i+1]) >= 0 {
		return false
	}
	at := w.startOf(i)
	if w.upidOf != at+1 {
		w.upidOf, w.upidEnd = at+1, -1
		if m := upidRe.FindStringIndex(w.s[at:]); m != nil {
			w.upidEnd = at + m[1]
		}
	}
	return i == w.upidEnd-1
}

// tokenSecretChars are what a token secret is written with.
const tokenSecretChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789._~+/=-"

// replaceTokens keeps as Set the secret of each whole token re (tokenRe,
// tokenSpacedRe) finds, except the user and token id that end a UPID, after whose
// colon it reads on: once a word at most, so the work stays linear.
func replaceTokens(re *regexp.Regexp, s string) string {
	var b strings.Builder
	w := words{s: s}
	pos := 0
	for pos < len(s) {
		m := re.FindStringSubmatchIndex(s[pos:])
		if m == nil {
			break
		}
		prefixStart, prefixEnd := pos+m[2], pos+m[3]
		b.WriteString(s[pos:prefixEnd])
		if sep := prefixStart + strings.IndexAny(s[prefixStart:prefixEnd], "=:"); s[sep] == ':' && w.upidColon(sep) {
			pos = prefixEnd
			continue
		}
		b.WriteString(Set)
		pos += m[1]
	}
	b.WriteString(s[pos:])
	return b.String()
}

// replaceValues keeps as Set the value valueRe reads right after each name nameRe
// finds, except after a name that holds none: a secret's path (secretfile=,
// --password-file: secretPathRe), a source file's in a stack trace, the token id
// that ends a UPID and the end of a failed call's address (callRe). The names are found
// in one pass and a value is read only where it is kept, so the work stays linear in the
// text however many names it holds.
func replaceValues(nameRe, valueRe *regexp.Regexp, s string) string {
	var b strings.Builder
	w := words{s: s}
	calls := callRe.FindAllStringIndex(s, -1)
	pos := 0
	for _, m := range nameRe.FindAllStringIndex(s, -1) {
		start, end := m[0], m[1]
		if start < pos {
			continue // inside a value already kept as Set
		}
		for len(calls) > 0 && calls[0][1] < end {
			calls = calls[1:]
		}
		if len(calls) > 0 && calls[0][1] == end {
			continue
		}
		name := strings.ToLower(strings.TrimRight(s[start:end], " \t=:>\"'\\"))
		sep := start + strings.IndexAny(s[start:end], "=:")
		if secretPathRe.MatchString(name) || sourceFileRe.MatchString(s[start:end]) && positionRe.MatchString(s[end:]) ||
			sep >= start && s[sep] == ':' && w.upidColon(sep) {
			continue
		}
		v := valueRe.FindStringIndex(s[end:])
		if v == nil {
			continue
		}
		b.WriteString(s[pos:end])
		b.WriteString(Set)
		pos = end + v[1]
	}
	b.WriteString(s[pos:])
	return b.String()
}

// NamesSecret reports whether a field's name says its value is a secret, by the words Text
// goes by. A name that ends in "_id" says which secret, and one of a file where it is.
func NamesSecret(name string) bool {
	name = strings.ToLower(name)
	return secretNameRe.MatchString(name) && !strings.HasSuffix(name, "_id") && !secretPathRe.MatchString(name)
}

// Text is s with the credentials a task log can print kept as Set: see apiTokenRe and
// its siblings, then URLs, last, as its userinfo can run over white space to a later
// "@" and swallow what the others need.
func Text(s string) string {
	s = notifyRe.ReplaceAllString(s, "${1} "+Set)
	s = apiTokenRe.ReplaceAllString(s, "${1}"+Set)
	s = basicAuthRe.ReplaceAllString(s, "${1}"+Set)
	s = ticketRe.ReplaceAllString(s, Set) // ahead of the userinfo, which could run into a ticket's "@"
	s = spacelessUserinfoRe.ReplaceAllString(s, "${1}"+Set+"@")
	s = replaceTokens(tokenRe, s)
	s = replaceTokens(tokenSpacedRe, s)
	s = bearerRe.ReplaceAllString(s, "${1}"+Set)
	s = xmlSecretRe.ReplaceAllString(s, "${1}"+Set)
	s = replaceValues(assignNameRe, assignValueRe, s)
	s = replaceValues(flagNameRe, flagValueRe, s)
	s = cephAuthRe.ReplaceAllString(s, "${1}"+Set)
	s = cephKeyRe.ReplaceAllString(s, Set)
	s = keyLineRe.ReplaceAllString(s, "${1}"+Set)
	s = accessKeyRe.ReplaceAllString(s, Set)
	return URLs(s)
}
