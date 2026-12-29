package castore

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bigjakk/nexara/internal/castore/castoretest"
)

// version1 is a made-up self-signed certificate from "openssl x509 -req -signkey", good for a
// century; Go cannot make one of version 1.
const version1 = `-----BEGIN CERTIFICATE-----
MIIBGzCBwwIUWzDK7TPDiL4I2CLgtAORF+Z70t0wCgYIKoZIzj0EAwIwEDEOMAwG
A1UEAwwFbmFzMDEwIBcNMjYxMjI2MjExMzUyWhgPMjEyNjEyMDIyMTEzNTJaMBAx
DjAMBgNVBAMMBW5hczAxMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEgQzAwGi3
WfurhLu+rP0ITjPBa99e5htjFbiY6n8nPfPahkoI9vwHTFbLMCV76viCgghX4wek
YjFrOWNF54Fx2DAKBggqhkjOPQQDAgNHADBEAiA6uVZRlhjkUJt50j89L44JyhkH
Dz9KFCPen9rrl47diQIgBS8pBBDDfwbRZ6RQNUfiWoxRoL4ieaJc5q8+GdEftr8=
-----END CERTIFICATE-----
`

func TestParse(t *testing.T) {
	t.Parallel()
	root := castoretest.New(t, "root01", nil, time.Hour)
	inter := castoretest.New(t, "inter01", root, time.Hour)
	leaf := castoretest.New(t, "dc01", inter, time.Hour, "dc01.example.com")
	self := castoretest.New(t, "nas01", nil, time.Hour, "nas01.example.com")
	expired := castoretest.New(t, "old01", nil, -time.Minute)
	for _, tt := range []struct {
		name, text, problem string
		want                []string
	}{
		{"a CA, among text and twice", "Subject: root01\r\n" + root.PEM() + root.PEM(), "", []string{"root01"}},
		{"a bundle", root.PEM() + inter.PEM(), "", []string{"root01", "inter01"}},
		{"a server's self-signed certificate", self.PEM(), "", []string{"nas01"}},
		{"a server's certificate beside its CA", inter.PEM() + leaf.PEM(), `"dc01" is not a CA certificate`, nil},
		{"a server's certificate with an empty subject", castoretest.New(t, "", inter, time.Hour, "dc02.example.com").PEM(),
			`"dc02.example.com" is not a CA certificate`, nil},
		{"an expired CA", expired.PEM(), `"old01" expired on`, nil},
		// Go would let it sign for any host, though it is no CA by its own word.
		{"a version 1 certificate", version1, `"nas01" is an X.509 version 1 certificate`, nil},
		{"too many", strings.Repeat(root.PEM(), maxPerImport+1), "more than 100", nil},
		{"a private key", root.PEM() + "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n", "holds a private key", nil},
		{"a broken certificate", root.PEM() + "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n", "Certificate 2 cannot be read", nil},
		{"no certificate", "hello", "No certificate found", nil},
	} {
		certs, problem := Parse(tt.text, time.Now())
		names := make([]string, 0, len(certs))
		for _, c := range certs {
			names = append(names, Name(c))
		}
		if fmt.Sprint(names) != fmt.Sprint(tt.want) || !strings.Contains(problem, tt.problem) || (problem == "") != (tt.problem == "") {
			t.Errorf("%s: %v, %q; want %v, %q", tt.name, names, problem, tt.want, tt.problem)
		}
	}
}

// The CAs a start finds are no change, and reading them as one buried the real ones. Not
// parallel: the trusted CAs and the default logger are the process's.
func TestSetSaysChangedOnlyOfAChange(t *testing.T) {
	was := slog.Default()
	t.Cleanup(func() { slog.SetDefault(was); Set(nil) })
	var out strings.Builder
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	Set(nil)
	loaded.Store(false)
	root, more := castoretest.New(t, "root01", nil, time.Hour).Cert, castoretest.New(t, "root02", nil, time.Hour).Cert
	for _, step := range []struct {
		certs []*x509.Certificate
		want  string
	}{
		{[]*x509.Certificate{root}, "certificates loaded\" imported=1"},
		{[]*x509.Certificate{root}, ""},
		{[]*x509.Certificate{root, more}, "certificates changed\" imported=2"},
	} {
		out.Reset()
		Set(step.certs)
		if got := out.String(); (got == "") != (step.want == "") || !strings.Contains(got, step.want) {
			t.Errorf("setting %d: the log has %q, want %q", len(step.certs), got, step.want)
		}
	}
}

// One long-lived client against servers with private certificates, as the imported CAs change:
// it must follow each change, a removal included, and a server's own self-signed certificate
// must vouch for that server alone. Not parallel: the trusted CAs are the process's.
func TestImportedCAsReachALongLivedClient(t *testing.T) {
	t.Cleanup(func() { Set(nil) })
	root := castoretest.New(t, "root01", nil, time.Hour)
	self := castoretest.New(t, "nas01", nil, time.Hour, "127.0.0.1")
	serve := func(c *castoretest.CA) string {
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		srv.TLS = c.Server()
		srv.StartTLS()
		t.Cleanup(srv.Close)
		return srv.URL
	}
	issued := serve(castoretest.New(t, "dc01", root, time.Hour, "127.0.0.1"))
	selfSigned := serve(self)
	forged := serve(castoretest.New(t, "dc01", self, time.Hour, "127.0.0.1"))
	misnamed := serve(castoretest.New(t, "dc02", root, time.Hour, "dc02.example.com"))
	stale := serve(castoretest.New(t, "dc03", root, -time.Minute, "127.0.0.1"))

	const untrusted, wrongName, expired = "Import that CA's certificate", "does not list the host", "has expired"
	client := &http.Client{Transport: NewTransport(&http.Transport{})}
	for _, step := range []struct {
		name  string
		certs []*castoretest.CA
		want  map[string]string // by URL, what Explain says of the refusal; "" is accepted
	}{
		{"none imported", nil, map[string]string{issued: untrusted, selfSigned: untrusted}},
		{"the CA imported", []*castoretest.CA{root},
			map[string]string{issued: "", selfSigned: untrusted, misnamed: wrongName, stale: expired}},
		{"the server's own imported", []*castoretest.CA{self}, map[string]string{issued: untrusted, selfSigned: "", forged: untrusted}},
		{"all removed", nil, map[string]string{issued: untrusted, selfSigned: untrusted}},
	} {
		pems := make([]string, 0, len(step.certs))
		for _, c := range step.certs {
			pems = append(pems, c.PEM())
		}
		if err := Load(context.Background(), func(context.Context) ([]string, error) { return pems, nil }); err != nil {
			t.Fatal(err)
		}
		for url, want := range step.want {
			resp, err := client.Get(url)
			if err == nil {
				resp.Body.Close()
			}
			if got := Explain(err); (err == nil) != (want == "") || !strings.Contains(got, want) {
				t.Errorf("%s: %v, explained as %q; want %q", step.name, err, got, want)
			}
		}
	}
}

// A read that fails must not drop the CAs trusted now, and one that changes nothing must keep the
// pool: the Proxmox client cache rebuilds its clients when the pointer moves.
func TestLoadKeepsThePool(t *testing.T) {
	t.Cleanup(func() { Set(nil) })
	pems := []string{castoretest.New(t, "root01", nil, time.Hour).PEM()}
	var failure error
	load := func() error {
		return Load(context.Background(), func(context.Context) ([]string, error) { return pems, failure })
	}
	if err := load(); err != nil || Roots() == nil {
		t.Fatalf("load: %v, roots %v", err, Roots())
	}
	before := Roots()
	if err := load(); err != nil || Roots() != before {
		t.Errorf("a read that changed nothing moved the pool (%v)", err)
	}
	pems, failure = nil, errors.New("down")
	if err := load(); err == nil || Roots() != before {
		t.Errorf("a failed read answered %v and must keep the pool", err)
	}
}

// A refusal that has no words of its own carries Go's reason, however the client wraps it: not
// every caller logs it.
func TestExplain_AnyOtherRefusalNamesItsReason(t *testing.T) {
	t.Parallel()
	refused := &tls.CertificateVerificationError{Err: x509.CertificateInvalidError{Reason: x509.IncompatibleUsage}}
	const want = "Nexara cannot verify the server's certificate (x509: certificate specifies an incompatible key usage)."
	for _, err := range []error{refused, fmt.Errorf("TLS handshake failed (%v)", refused)} { // the second is go-ldap's StartTLS
		if got := Explain(err); got != want {
			t.Errorf("Explain(%v) = %q, want %q", err, got, want)
		}
	}
}
