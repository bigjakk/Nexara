package portal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	htmltemplate "html/template"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/textproto"
	"regexp"
	"strings"
	"text/template"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/notifications"
)

// brandingTitleKey is the install's application name, which the portal's mail
// uses as the provider's name.
const brandingTitleKey = "branding.app_title"

const defaultProviderName = "Nexara"

// ErrInvitesNotSetUp: the portal address or the mail channel is not usable.
var ErrInvitesNotSetUp = errors.New("portal: the portal address and a mail channel must be set to send invites")

// Message is one email: a subject and the two bodies of a multipart/alternative.
type Message struct {
	Subject string
	Text    string
	HTML    string
}

// Mailer sends one message to one address through the portal's mail channel.
type Mailer interface {
	Send(ctx context.Context, to string, m Message) error
}

// InviteMail is everything an invite or test email carries. Every field is
// set by the server, never typed by the person inviting: Machine is the
// guest's Proxmox name, InvitedBy a signed-in member's own address.
type InviteMail struct {
	Provider  string
	Machine   string    // "" for the test mail
	InvitedBy string    // a member's address; "" means the provider
	SetupURL  string    // the set-password link; "" when the person already has a password
	SignInURL string    // where to sign in
	ExpiresAt time.Time // when SetupURL stops working
}

// DefaultNamePattern matches Proxmox's default guest names ("VM 100", "CT100"). Go and
// PostgreSQL read it alike: the inventory pass hands it to RefreshPortalMachineNames.
const DefaultNamePattern = `^(VM ?|CT ?)[0-9]+$`

var proxmoxDefaultName = regexp.MustCompile(DefaultNamePattern) //nolint:gocritic // [0-9], not \d: PostgreSQL's \d follows the database locale

// GuestDisplayName is a guest's name for a portal user: "" for Proxmox's default
// name ("VM 100", "CT100"), which would show the VMID.
func GuestDisplayName(guestName string) string {
	if proxmoxDefaultName.MatchString(guestName) {
		return ""
	}
	return guestName
}

// DisplayName is a stored machine name as a person reads it in an email: the
// generic placeholder "your machine" when there is none.
func DisplayName(name string) string {
	if name = GuestDisplayName(name); name == "" {
		return "your machine"
	}
	return name
}

// clean keeps a value short and printable: one line, no control characters.
func clean(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == ' ' || r == ' ' {
			return ' '
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > limit {
		s = string(r[:limit])
	}
	return s
}

// ProviderName is the install's application name, "Nexara" when none is set
// or it cannot be read: a mail is not held back for a branding lookup.
func ProviderName(ctx context.Context, q SettingsQuerier) string {
	raw, ok, err := global(ctx, q, db.GetSettingParams{Key: brandingTitleKey, Scope: "global", ScopeID: pgtype.UUID{}})
	if err != nil || !ok {
		return defaultProviderName
	}
	var v string
	if json.Unmarshal(raw, &v) != nil {
		return defaultProviderName
	}
	if v = clean(v, 80); v == "" {
		return defaultProviderName
	}
	return v
}

type mailView struct {
	Provider  string
	Machine   string
	Who       string
	SetupURL  string
	SetupText string
	SignIn    string
	SignInTxt string
	Expires   string
}

const textInvite = `{{.Who}} has given you access to {{.Machine}}.
{{if .SetupText}}
Set your password to get started:
{{.SetupText}}

The link works once and expires on {{.Expires}}.
{{else}}
Sign in at {{.SignInTxt}}
{{end}}
If you were not expecting this, you can ignore this email.

{{.Provider}}
`

const htmlInvite = `<!DOCTYPE html>
<html><head><meta charset="UTF-8"></head>
<body style="font-family:Arial,sans-serif;color:#18181b">
<p>{{.Who}} has given you access to <strong>{{.Machine}}</strong>.</p>
{{if .SetupText}}<p>Set your password to get started:</p>
<p><a href="{{.SetupURL}}">Set your password</a></p>
<p>The link works once and expires on {{.Expires}}.</p>
{{else}}<p>Sign in at <a href="{{.SignIn}}">{{.SignInTxt}}</a>.</p>
{{end}}<p style="color:#71717a;font-size:12px">If you were not expecting this, you can ignore this email.<br>{{.Provider}}</p>
</body></html>
`

const textReset = `A password reset was asked for your {{.Provider}} account.

Set a new password:
{{.SetupText}}

The link works once and expires on {{.Expires}}. Until it is used, your current password keeps working.

If you did not ask for this, you can ignore this email.

{{.Provider}}
`

const htmlReset = `<!DOCTYPE html>
<html><head><meta charset="UTF-8"></head>
<body style="font-family:Arial,sans-serif;color:#18181b">
<p>A password reset was asked for your {{.Provider}} account.</p>
<p><a href="{{.SetupURL}}">Set a new password</a></p>
<p>The link works once and expires on {{.Expires}}. Until it is used, your current password keeps working.</p>
<p style="color:#71717a;font-size:12px">If you did not ask for this, you can ignore this email.<br>{{.Provider}}</p>
</body></html>
`

const textTest = `This is a test email from {{.Provider}}.

If you can read it, the portal can send invites.
`

const htmlTest = `<!DOCTYPE html>
<html><head><meta charset="UTF-8"></head>
<body style="font-family:Arial,sans-serif;color:#18181b">
<p>This is a test email from {{.Provider}}.</p>
<p>If you can read it, the portal can send invites.</p>
</body></html>
`

var (
	tmplInviteText = template.Must(template.New("invite-text").Parse(textInvite))
	tmplInviteHTML = htmltemplate.Must(htmltemplate.New("invite-html").Parse(htmlInvite))
	tmplTestText   = template.Must(template.New("test-text").Parse(textTest))
	tmplTestHTML   = htmltemplate.Must(htmltemplate.New("test-html").Parse(htmlTest))
	tmplResetText  = template.Must(template.New("reset-text").Parse(textReset))
	tmplResetHTML  = htmltemplate.Must(htmltemplate.New("reset-html").Parse(htmlReset))
)

// RenderInvite renders the fixed invite text: the provider, the machine, who
// invited, and either the set-password link with its expiry or where to sign in.
func RenderInvite(d InviteMail) (Message, error) {
	provider := clean(d.Provider, 80)
	if provider == "" {
		provider = defaultProviderName
	}
	who := provider
	if d.InvitedBy != "" {
		who = clean(d.InvitedBy, 254)
	}
	v := mailView{
		Provider: provider,
		Machine:  clean(d.Machine, 120),
		Who:      who,
		SignIn:   d.SignInURL, SignInTxt: d.SignInURL,
		Expires: d.ExpiresAt.UTC().Format("2 January 2006") + " (UTC)",
	}
	if d.SetupURL != "" {
		v.SetupURL, v.SetupText = d.SetupURL, d.SetupURL
	}
	subject := fmt.Sprintf("You have access to %s", v.Machine)
	if d.SetupURL != "" {
		subject = fmt.Sprintf("Set up your access to %s", v.Machine)
	}
	return render(subject, tmplInviteText, tmplInviteHTML, v)
}

// RenderReset renders the fixed password-reset text: the provider, the link and when it stops
// working (a day at most, so the hour is given).
func RenderReset(provider, resetURL string, expires time.Time) (Message, error) {
	if provider = clean(provider, 80); provider == "" {
		provider = defaultProviderName
	}
	v := mailView{Provider: provider, SetupURL: resetURL, SetupText: resetURL,
		Expires: expires.UTC().Format("2 January 2006 15:04") + " (UTC)"}
	return render("Reset your password", tmplResetText, tmplResetHTML, v)
}

// RenderTest renders the test email.
func RenderTest(provider string) (Message, error) {
	provider = clean(provider, 80)
	if provider == "" {
		provider = defaultProviderName
	}
	return render("Test email", tmplTestText, tmplTestHTML, mailView{Provider: provider})
}

func render(subject string, tt *template.Template, ht *htmltemplate.Template, v mailView) (Message, error) {
	var text, html bytes.Buffer
	if err := tt.Execute(&text, v); err != nil {
		return Message{}, fmt.Errorf("render text mail: %w", err)
	}
	if err := ht.Execute(&html, v); err != nil {
		return Message{}, fmt.Errorf("render html mail: %w", err)
	}
	return Message{Subject: subject, Text: text.String(), HTML: html.String()}, nil
}

// buildMessage assembles the RFC 5322 message: Date and Message-ID headers and
// a multipart/alternative of the plain text and the HTML, quoted-printable.
func buildMessage(from, to string, m Message, now time.Time) ([]byte, error) {
	oneLine := func(s string) string { return strings.NewReplacer("\r", "", "\n", "").Replace(s) }
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	var out bytes.Buffer
	fmt.Fprintf(&out, "From: %s\r\nTo: %s\r\nSubject: %s\r\n", oneLine(from), oneLine(to), mime.QEncoding.Encode("utf-8", oneLine(m.Subject)))
	out.WriteString(notifications.DateAndMessageIDHeaders(from, now))
	fmt.Fprintf(&out, "MIME-Version: 1.0\r\nContent-Type: multipart/alternative; boundary=%q\r\n\r\n", mw.Boundary())
	for _, part := range []struct{ ctype, body string }{{"text/plain", m.Text}, {"text/html", m.HTML}} {
		w, err := mw.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {part.ctype + `; charset="UTF-8"`},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return nil, fmt.Errorf("create %s part: %w", part.ctype, err)
		}
		qp := quotedprintable.NewWriter(w)
		if _, err := qp.Write([]byte(part.body)); err != nil {
			return nil, fmt.Errorf("write %s part: %w", part.ctype, err)
		}
		if err := qp.Close(); err != nil {
			return nil, fmt.Errorf("close %s part: %w", part.ctype, err)
		}
	}
	if err := mw.Close(); err != nil {
		return nil, fmt.Errorf("close multipart: %w", err)
	}
	out.Write(buf.Bytes())
	return out.Bytes(), nil
}

// SMTPMailer sends through the email channel the portal setting names.
type SMTPMailer struct {
	Q             ConfigQuerier
	EncryptionKey string
}

type channelSMTP struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
	From     string `json:"from"`
	TLS      *bool  `json:"tls,omitempty"`
}

// Send reads the channel now (the setting has no foreign key) and refuses one
// that is gone, disabled or not an email channel.
func (m *SMTPMailer) Send(ctx context.Context, to string, msg Message) error {
	s, err := LoadSettings(ctx, m.Q)
	if err != nil {
		return err
	}
	if s.MailChannelID == uuid.Nil {
		return ErrInvitesNotSetUp
	}
	ch, err := m.Q.GetNotificationChannel(ctx, s.MailChannelID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrInvitesNotSetUp
	}
	if err != nil {
		return fmt.Errorf("read mail channel: %w", err)
	}
	if !ch.Enabled || ch.ChannelType != "email" {
		return ErrInvitesNotSetUp
	}
	plain, err := crypto.Decrypt(ch.ConfigEncrypted, m.EncryptionKey)
	if err != nil {
		return fmt.Errorf("decrypt channel config: %w", err)
	}
	var cfg channelSMTP
	if err := json.Unmarshal([]byte(plain), &cfg); err != nil {
		return fmt.Errorf("parse smtp config: %w", err)
	}
	if cfg.Host == "" || cfg.From == "" {
		return errors.New("smtp host and from address are not configured")
	}
	if cfg.Port == 0 {
		cfg.Port = 587
	}
	raw, err := buildMessage(cfg.From, to, msg, time.Now())
	if err != nil {
		return err
	}
	return notifications.SendSMTPMessage(notifications.ChannelContext(ctx, ch), notifications.SMTPSendOptions{
		Host: cfg.Host, Port: cfg.Port, Username: cfg.Username, Password: cfg.Password,
		From: cfg.From, To: []string{to}, Message: raw, UseSTARTTLS: cfg.TLS == nil || *cfg.TLS,
	})
}
