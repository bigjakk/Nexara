package handlers

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// selfSignedPair is a certificate and its private key in PEM, as an operator
// uploads them.
func selfSignedPair(t *testing.T) (certPEM, keyPEM string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "pbs01.example.com"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		DNSNames:     []string{"pbs01.example.com"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("certificate: %v", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("key der: %v", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
}

// pbsCertificateInfoJSON is PBS's CertificateInfo list, in its shape.
const pbsCertificateInfoJSON = `[{"filename":"proxy.pem","fingerprint":"AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:` +
	`AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99","issuer":"CN=pbs01.example.com","subject":"CN=pbs01.example.com",` +
	`"notbefore":1700000000,"notafter":1800000000,"san":["pbs01.example.com"],"public-key-type":"id-ecPublicKey",` +
	`"public-key-bits":256,"pem":"-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"}]`

func mountPBSCertificateRoutes(t *testing.T, h *pbsUPIDHarness) {
	t.Helper()
	body := compiledMirror(t, apischema.Properties{
		"certificates":         {Type: apischema.String},
		"key":                  {Type: apischema.String, Optional: true},
		"force":                {Type: apischema.Boolean, Optional: true},
		"confirm_key_mismatch": {Type: apischema.Boolean, Optional: true},
	})
	force := compiledMirror(t, apischema.Properties{"force": {Type: apischema.Boolean, Optional: true}})
	h.mount(http.MethodGet, "/node/certificates", nil, h.handler.GetPBSCertificates)
	h.mount(http.MethodPost, "/node/certificates/custom", body, h.handler.UploadPBSCertificate)
	h.mount(http.MethodDelete, "/node/certificates/custom", nil, h.handler.DeletePBSCertificate)
	h.mount(http.MethodPost, "/node/certificates/acme", force, h.handler.OrderPBSCertificate)
	h.mount(http.MethodPut, "/node/certificates/acme", force, h.handler.RenewPBSCertificate)
}

// An upload forwards the chain and the key, answers the fingerprint PBS named
// for the certificate it serves now (the Trust step's attested one), and
// audits the subject and fingerprint but never the key. A key that is not the
// certificate's is refused until confirmed, and then goes to PBS as it is.
func TestUploadPBSCertificate(t *testing.T) {
	t.Parallel()
	certPEM, keyPEM := selfSignedPair(t)
	_, otherKeyPEM := selfSignedPair(t)
	for _, tt := range []struct {
		name    string
		key     string
		confirm bool
		status  int
		sent    bool
	}{
		{"the matching key", keyPEM, false, 200, true},
		{"no key: PBS keeps its own", "", false, 200, true},
		{"another certificate's key", otherKeyPEM, false, 409, false},
		{"another certificate's key, confirmed", otherKeyPEM, true, 200, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			h.handler.UseConsoleTokens(nil, h.rdb)                       // where the attestation is kept
			h.dbtx.row.TlsFingerprint = strings.Repeat("BB:", 31) + "BB" // the pin the attestation must name
			mountPBSCertificateRoutes(t, h)
			h.answer(http.MethodPost, "/certificates/custom", pbsData(pbsCertificateInfoJSON))
			body, _ := json.Marshal(map[string]any{
				"certificates": certPEM, "key": tt.key, "confirm_key_mismatch": tt.confirm, "force": true,
			})
			if tt.key == "" {
				body, _ = json.Marshal(map[string]any{"certificates": certPEM})
			}

			status, answer := h.call(t, http.MethodPost, "/node/certificates/custom", string(body))
			if status != tt.status {
				t.Fatalf("status %d (%s), want %d", status, answer, tt.status)
			}
			calls := h.capture.received()
			// calls[0] is the version probe's.
			if !tt.sent {
				if n := len(calls); n > 1 {
					t.Fatalf("PBS was called %d times after a refused upload: %v", n, calls)
				}
				return
			}
			var up pbsCertificateUploadResult
			if err := json.Unmarshal([]byte(answer), &up); err != nil || !strings.HasPrefix(up.AttestedFingerprint, "AA:BB") {
				t.Fatalf("answer = %s (%v), want PBS's fingerprint as attested_fingerprint", answer, err)
			}
			if !h.handler.pbsAttested(context.Background(), h.pbsID, h.dbtx.row.TlsFingerprint, up.AttestedFingerprint) {
				t.Error("the fingerprint PBS attested was not kept for the Trust step")
			}
			form := calls[len(calls)-1].Form
			if form.Get("certificates") != certPEM || form.Get("key") != tt.key {
				t.Errorf("PBS was sent certificates %q, key %q; want the caller's", form.Get("certificates"), form.Get("key"))
			}
			if form.Has("key") != (tt.key != "") {
				t.Errorf("key sent = %v, want only when the caller gave one", form.Has("key"))
			}
			audits := h.dbtx.auditInserts(t)
			if len(audits) != 1 || audits[0].Action != "pbs_certificate_uploaded" {
				t.Fatalf("audit rows = %+v, want one pbs_certificate_uploaded", audits)
			}
			if details := string(audits[0].Details); strings.Contains(details, "PRIVATE KEY") ||
				!strings.Contains(details, "AA:BB") || !strings.Contains(details, "pbs01.example.com") {
				t.Errorf("audit details = %s, want the fingerprint and subject and no key", details)
			}
		})
	}
}

// A certificate write needs manage:certificate beside manage:pbs; a role with
// only the first is refused before PBS is asked.
func TestPBSCertificateWritesNeedManageCertificate(t *testing.T) {
	t.Parallel()
	certPEM, _ := selfSignedPair(t)
	upload, _ := json.Marshal(map[string]any{"certificates": certPEM})
	for _, tt := range []struct {
		name, method, path, body string
	}{
		{"upload", http.MethodPost, "/node/certificates/custom", string(upload)},
		{"delete", http.MethodDelete, "/node/certificates/custom", ""},
		{"order", http.MethodPost, "/node/certificates/acme", ""},
		{"renew", http.MethodPut, "/node/certificates/acme", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			mountPBSCertificateRoutes(t, h)
			h.engine = newGrantEngine("manage:pbs")

			if status, body := h.call(t, http.MethodGet, "/node/certificates", ""); status != http.StatusForbidden {
				t.Errorf("read without view:pbs = %d %s, want 403", status, body)
			}
			status, body := h.call(t, tt.method, tt.path, tt.body)
			if status != http.StatusForbidden {
				t.Fatalf("status %d (%s), want 403", status, body)
			}
			if n := len(h.capture.received()); n > 0 {
				t.Errorf("PBS was called %d times for a refused write", n)
			}
		})
	}
}

// Order and renew start a PBS task: its UPID is answered and recorded as a task
// (trackPBSTask), force goes to PBS only when set, and a refusal names the
// privilege Nexara's token needs.
func TestOrderAndRenewPBSCertificate(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, method, body string
	}{
		{"order", http.MethodPost, ""},
		{"renew forced", http.MethodPut, `{"force":true}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			mountPBSCertificateRoutes(t, h)
			h.answer(tt.method, "/certificates/acme/certificate", pbsData(`"`+pbsUPIDSample+`"`))

			status, body := h.call(t, tt.method, "/node/certificates/acme", tt.body)
			if status != http.StatusOK || !strings.Contains(body, pbsUPIDSample) {
				t.Fatalf("status %d: %s, want the task's UPID", status, body)
			}
			calls := h.capture.received()
			if last := calls[len(calls)-1]; last.Form.Has("force") != strings.Contains(tt.body, "force") {
				t.Errorf("force sent = %v for body %q", last.Form.Has("force"), tt.body)
			}
			if n := len(h.dbtx.queried("InsertPBSTaskHistory")); n != 1 {
				t.Errorf("the task was recorded %d times, want once", n)
			}
		})
	}

	h := newPBSHarness(t)
	mountPBSCertificateRoutes(t, h)
	h.answer(http.MethodPost, "/certificates/acme/certificate", pbsRefusal(http.StatusForbidden, "permission check failed."))
	status, body := h.call(t, http.MethodPost, "/node/certificates/acme", "")
	if status != http.StatusForbidden || !strings.Contains(body, "PBS refused: permission check failed.") ||
		!strings.Contains(body, "Sys.Modify on /system/certificates") {
		t.Errorf("a refusal = %d %s, want PBS's sentence and the privilege Nexara's token needs", status, body)
	}
}

// The read answers PBS's list as items, the delete is passed on.
func TestGetAndDeletePBSCertificate(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	mountPBSCertificateRoutes(t, h)
	h.answer(http.MethodGet, "/certificates/info", pbsData(pbsCertificateInfoJSON))
	h.answer(http.MethodDelete, "/certificates/custom", pbsData("null"))

	status, body := h.call(t, http.MethodGet, "/node/certificates", "")
	if status != http.StatusOK || !strings.Contains(body, `"public-key-bits":256`) || !strings.Contains(body, "pbs01.example.com") {
		t.Fatalf("read = %d %s", status, body)
	}
	if status, body := h.call(t, http.MethodDelete, "/node/certificates/custom", ""); status != http.StatusOK {
		t.Fatalf("delete = %d %s", status, body)
	}
	audits := h.dbtx.auditInserts(t)
	if len(audits) != 1 || audits[0].Action != "pbs_certificate_deleted" {
		t.Errorf("audit rows = %+v, want one pbs_certificate_deleted", audits)
	}
}
