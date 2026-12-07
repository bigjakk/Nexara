package proxmox

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const testPrivateKey = "-----BEGIN PRIVATE KEY-----\nMIIBVQIBADANBgkqhkiG9w0BAQEFAASC\n-----END PRIVATE KEY-----\n"

// The upload sends only the keys it was given, as Proxmox's schema names them
// (an unset flag is not sent), and a refusal repeating one body line of the key is scrubbed.
func TestUploadNodeCertificateWire(t *testing.T) {
	t.Parallel()
	var got url.Values
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		got, path = r.PostForm, r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.PostForm.Get("certificates"), "BAD") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"errors":{"key":"unable to parse MIIBVQIBADANBgkqhkiG9w0BAQEFAASC"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"fingerprint":"AA:BB","filename":"pveproxy-ssl.pem","subject":"CN=pve-01.example.com"}}`))
	}))
	t.Cleanup(srv.Close)
	c := newTestClient(t, srv.URL)

	info, err := c.UploadNodeCertificate(context.Background(), "pve-01", UploadNodeCertificateParams{
		Certificates: "CHAIN", Key: testPrivateKey, Force: true, Restart: true,
	})
	if err != nil || info.Fingerprint != "AA:BB" {
		t.Fatalf("upload = %+v, %v", info, err)
	}
	if path != "/api2/json/nodes/pve-01/certificates/custom" {
		t.Errorf("path = %q", path)
	}
	for k, want := range map[string]string{"certificates": "CHAIN", "key": testPrivateKey, "force": "1", "restart": "1"} {
		if got.Get(k) != want {
			t.Errorf("form %s = %q, want %q", k, got.Get(k), want)
		}
	}

	if _, err = c.UploadNodeCertificate(context.Background(), "pve-01", UploadNodeCertificateParams{Certificates: "CHAIN"}); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"key", "force", "restart"} {
		if _, ok := got[k]; ok {
			t.Errorf("an unset %s was sent", k)
		}
	}

	_, err = c.UploadNodeCertificate(context.Background(), "pve-01", UploadNodeCertificateParams{Certificates: "BAD", Key: testPrivateKey})
	if err == nil || strings.Contains(err.Error(), "MIIBVQIBADANBgkqhkiG9w0BAQEFAASC") {
		t.Fatalf("refusal = %v, want an error without the key", err)
	}
}

func TestDeleteNodeCertificateWire(t *testing.T) {
	t.Parallel()
	for _, restart := range []bool{true, false} {
		var method, query string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			method, query = r.Method, r.URL.RawQuery
			_, _ = w.Write([]byte(`{"data":null}`))
		}))
		c := newTestClient(t, srv.URL)
		if err := c.DeleteNodeCertificate(context.Background(), "pve-01", restart); err != nil {
			t.Fatal(err)
		}
		srv.Close()
		want := ""
		if restart {
			want = "restart=1"
		}
		if method != http.MethodDelete || query != want {
			t.Errorf("restart=%v: %s ?%s, want DELETE ?%s", restart, method, query, want)
		}
	}
}
