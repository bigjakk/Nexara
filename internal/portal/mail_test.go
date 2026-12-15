package portal

import (
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"
	"time"
)

func TestNormalizePublicURL(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"": "", "https://portal.example.com": "https://portal.example.com", "https://portal.example.com/": "https://portal.example.com",
		"http://192.0.2.10:8443/nexara/": "http://192.0.2.10:8443/nexara",
		"ftp://example.com":              "!", "example.com": "!", "https://": "!", "https://u:p@example.com": "!",
		"https://example.com/?a=1": "!", "https://example.com/#x": "!", "https://example.com/a b": "!", "https://example.com\\evil": "!",
		"javascript:alert(1)": "!",
	} {
		got, err := NormalizePublicURL(in)
		if want == "!" && err == nil || want != "!" && (err != nil || got != want) {
			t.Errorf("NormalizePublicURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

// A default Proxmox name is blank for a portal user (it would show the VMID) and a placeholder in mail.
func TestGuestDisplayName(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{"VM 100": "", "CT100": "", "VM100": "", "CT 7": "", "linux01": "linux01", "VM 1a": "VM 1a", "My VM 100": "My VM 100", "": ""} {
		if got := GuestDisplayName(name); got != want {
			t.Errorf("GuestDisplayName(%q) = %q, want %q", name, got, want)
		}
		if got := DisplayName(name); (want == "") != (got == "your machine") {
			t.Errorf("DisplayName(%q) = %q", name, got)
		}
	}
}

func TestBuildMessageHasDateIDAndBothParts(t *testing.T) {
	t.Parallel()
	raw, err := buildMessage("Nexara <nexara@mail.example.com>", "alice@example.com\r\nBcc: x@example.com", Message{Subject: "Hello\r\nBcc: y@example.com", Text: "plain é", HTML: "<p>html</p>"}, time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	msg, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if d, err := msg.Header.Date(); err != nil || d.Year() != 2026 {
		t.Errorf("Date header %q: %v", msg.Header.Get("Date"), err)
	}
	if id := msg.Header.Get("Message-ID"); !strings.HasPrefix(id, "<") || !strings.HasSuffix(id, "@mail.example.com>") {
		t.Errorf("Message-ID = %q", id)
	}
	if msg.Header.Get("Bcc") != "" {
		t.Error("a CRLF in the address or subject injected a header")
	}
	mt, params, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if mt != "multipart/alternative" {
		t.Fatalf("content type %q", mt)
	}
	mr := multipart.NewReader(msg.Body, params["boundary"])
	var bodies []string
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(quotedprintable.NewReader(part))
		bodies = append(bodies, string(b))
	}
	if len(bodies) != 2 || bodies[0] != "plain é" || bodies[1] != "<p>html</p>" {
		t.Errorf("parts = %q", bodies)
	}
}
