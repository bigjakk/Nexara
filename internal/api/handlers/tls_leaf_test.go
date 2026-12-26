package handlers

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/bigjakk/nexara/internal/castore"
	"github.com/bigjakk/nexara/internal/castore/castoretest"
)

// The leaf is vouched for only as the host's certificate, with the intermediate
// the server sent: a wrong name or a missing intermediate is not verified.
func TestChainVerifiesForHost(t *testing.T) {
	t.Parallel()
	mk := func(cn string, parent *x509.Certificate, parentKey *ecdsa.PrivateKey, ca bool, dns ...string) (*x509.Certificate, *ecdsa.PrivateKey) {
		key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		tmpl := &x509.Certificate{
			SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: cn},
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
			IsCA: ca, BasicConstraintsValid: true, DNSNames: dns,
			KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		}
		signer, signKey := tmpl, key
		if parent != nil {
			signer, signKey = parent, parentKey
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, signer, &key.PublicKey, signKey)
		if err != nil {
			t.Fatal(err)
		}
		cert, _ := x509.ParseCertificate(der)
		return cert, key
	}
	root, rootKey := mk("root01", nil, nil, true)
	inter, interKey := mk("inter01", root, rootKey, true)
	leaf, _ := mk("pbs01", inter, interKey, false, "pbs01.example.com")
	roots := x509.NewCertPool()
	roots.AddCert(root)

	for _, tt := range []struct {
		name  string
		certs []*x509.Certificate
		host  string
		want  bool
	}{
		{"the host, with its intermediate", []*x509.Certificate{leaf, inter}, "pbs01.example.com", true},
		{"another host", []*x509.Certificate{leaf, inter}, "pbs02.example.com", false},
		{"no intermediate sent", []*x509.Certificate{leaf}, "pbs01.example.com", false},
	} {
		if got := chainVerifiesForHost(tt.certs, roots, tt.host); got != tt.want {
			t.Errorf("%s = %v, want %v", tt.name, got, tt.want)
		}
	}
}

// self_signed in the fetch-fingerprint answer is what an unpinned client would do: the imported CAs
// count, and so does the host's name. Not parallel: the trusted CAs are the process's.
func TestDialLeafFingerprint_JudgesAsAnUnpinnedClientWould(t *testing.T) {
	t.Cleanup(func() { castore.Set(nil) })
	root := castoretest.New(t, "root01", nil, time.Hour)
	serve := func(host string) string {
		srv := httptest.NewUnstartedServer(http.NotFoundHandler())
		srv.TLS = castoretest.New(t, "pve-01", root, time.Hour, host).Server()
		srv.StartTLS()
		t.Cleanup(srv.Close)
		return srv.URL
	}
	named, misnamed := serve("127.0.0.1"), serve("pve-01.example.com")
	for _, tt := range []struct {
		name, url       string
		imported, wants bool
	}{
		{"no CA imported", named, false, true},
		{"the CA imported", named, true, false},
		{"the CA imported, another host's certificate", misnamed, true, true},
	} {
		castore.Set(nil)
		if tt.imported {
			castore.Set([]*x509.Certificate{root.Cert})
		}
		if _, untrusted, err := dialLeafFingerprint(tt.url); err != nil || untrusted != tt.wants {
			t.Errorf("%s: untrusted %t, %v; want %t", tt.name, untrusted, err, tt.wants)
		}
	}
}
