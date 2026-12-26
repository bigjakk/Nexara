package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// pbsPinnedCertificateMirror mirrors PUT …/pinned-certificate's body as registry_pbs_certificates.go declares it.
func pbsPinnedCertificateMirror(t *testing.T) apischema.Properties {
	t.Helper()
	return compiledMirror(t, apischema.Properties{"fingerprint": {Type: apischema.String}, "pinned_fingerprint": {Type: apischema.String},
		"token_secret": {Type: apischema.String, Optional: true}})
}

// pbsTLSHarness is the PBS harness whose server row points at a TLS endpoint
// serving a self-signed certificate (the one a PBS serves), and that
// certificate's fingerprint, upper-case and colon separated.
func pbsTLSHarness(t *testing.T, pin string) (*pbsUPIDHarness, string) {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(srv.Close)
	sum := sha256.Sum256(srv.Certificate().Raw)
	hexStr := strings.ToUpper(hex.EncodeToString(sum[:]))
	parts := make([]string, 0, len(hexStr)/2)
	for i := 0; i < len(hexStr); i += 2 {
		parts = append(parts, hexStr[i:i+2])
	}
	live := strings.Join(parts, ":")

	h := newPBSHarness(t)
	h.dbtx.row.ApiUrl = srv.URL
	h.dbtx.row.TlsFingerprint = pin
	h.handler.UseConsoleTokens(nil, h.rdb) // where an upload's attestation is kept
	h.mount(http.MethodGet, "/pinned-certificate", nil, h.handler.GetPBSPinnedCertificate)
	h.mount(http.MethodPut, "/pinned-certificate", pbsPinnedCertificateMirror(t), h.handler.TrustPBSCertificate)
	return h, live
}

// A pin is compared with the live certificate as hex, so Nexara's own spelling,
// PBS's lower-case colon form and a bare one all match; a pin of another
// certificate does not, and an unpinned server has nothing to match.
func TestGetPBSPinnedCertificate(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name     string
		pin      func(live string) string
		pinned   bool
		matches  bool
		attested bool // PBS named the live one after an upload through the pin
	}{
		{"the live one, upper-case", func(live string) string { return live }, true, true, false},
		{"the live one, lower-case bare", func(live string) string {
			return strings.ToLower(strings.ReplaceAll(live, ":", ""))
		}, true, true, false},
		{"another certificate", func(string) string { return strings.Repeat("AA:", 31) + "AA" }, true, false, false},
		{"another certificate, the live one attested", func(string) string { return strings.Repeat("AA:", 31) + "AA" }, true, false, true},
		{"none", func(string) string { return "" }, false, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, live := pbsTLSHarness(t, "")
			h.dbtx.row.TlsFingerprint = tt.pin(live)
			if tt.attested {
				h.handler.rememberPBSAttestation(context.Background(), h.pbsID, h.dbtx.row.TlsFingerprint, live)
			}

			status, body := h.call(t, http.MethodGet, "/pinned-certificate", "")
			var got pbsPinnedCertificate
			if err := json.Unmarshal([]byte(body), &got); status != http.StatusOK || err != nil {
				t.Fatalf("status %d: %s (%v)", status, body, err)
			}
			if got.Pinned != tt.pinned || got.MatchesPin != tt.matches || got.Live.Fingerprint != live || got.SecretNeeded == tt.attested ||
				got.StorageFingerprint != tt.pin(live) {
				t.Errorf("answer = %+v, want pinned %v, matches %v, live %s, the stored secret needed unless attested (%v)",
					got, tt.pinned, tt.matches, live, tt.attested)
			}
			if got.Live.NotAfter <= got.Live.NotBefore || got.Live.Subject == "" || got.Live.CAVerified {
				t.Errorf("live = %+v, want a validity window, a subject and no CA behind a self-signed leaf", got.Live)
			}
		})
	}
}

// Trust moves the pin only to the certificate the caller compared and the server
// still serves, from the pin the row held, and never silently: any other
// fingerprint or a pin that moved meanwhile is 409 and writes nothing. An unpinned
// server serving what no CA vouches for (a self-signed leaf here) is pinned. The
// stored token secret must come with it (400 without, or for another), unless PBS
// attested the certificate after an upload through the pin the row still holds.
func TestTrustPBSCertificate(t *testing.T) {
	t.Parallel()
	const oldPin = "BB:BB:BB:BB:BB:BB:BB:BB:BB:BB:BB:BB:BB:BB:BB:BB:BB:BB:BB:BB:BB:BB:BB:BB:BB:BB:BB:BB:BB:BB:BB:BB"
	const secret = "token-secret-value" // newPBSHarness's
	other := strings.Repeat("CC:", 31) + "CC"
	for _, tt := range []struct {
		name     string
		pin      string // the row's pin; "live" is the live one
		send     func(string) string
		seen     string // the pin the caller saw; "" is the row's
		conflict bool   // the pin changed between the read and the write
		status   int
		stores   bool
		secret   string // the token_secret sent
		attested string // the pin an upload's attestation of the live one came through; "" none
	}{
		{"the live certificate", oldPin, func(live string) string { return live }, "", false, 200, true, secret, ""},
		{"the live one, lower-case", oldPin, func(live string) string { return strings.ToLower(live) }, "", false, 200, true, secret, ""},
		{"another fingerprint", oldPin, func(string) string { return other }, "", false, 409, false, secret, ""},
		{"no pin, and no CA behind the live one", "", func(live string) string { return live }, "", false, 200, true, secret, ""},
		{"already the pin", "live", func(live string) string { return live }, "", false, 200, false, "", ""},
		{"another pin than the one seen", oldPin, func(live string) string { return live }, other, false, 409, false, secret, ""},
		{"the pin moved meanwhile", oldPin, func(live string) string { return live }, "", true, 409, false, secret, ""},
		{"no token secret", oldPin, func(live string) string { return live }, "", false, 400, false, "", ""},
		{"another token secret", oldPin, func(live string) string { return live }, "", false, 400, false, "not-the-secret", ""},
		{"what PBS attested after an upload", oldPin, func(live string) string { return live }, "", false, 200, true, "", oldPin},
		{"attested through another pin", oldPin, func(live string) string { return live }, "", false, 400, false, "", other},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, live := pbsTLSHarness(t, tt.pin)
			if tt.pin == "live" {
				h.dbtx.row.TlsFingerprint = live
			}
			if tt.attested != "" {
				h.handler.rememberPBSAttestation(context.Background(), h.pbsID, tt.attested, live)
			}
			if tt.conflict {
				h.dbtx.allow("UpdatePBSServerTLSFingerprint")
			} else {
				updated := h.dbtx.row
				updated.TlsFingerprint = live
				h.dbtx.allow("UpdatePBSServerTLSFingerprint", updated)
			}

			seen := tt.seen
			if seen == "" {
				seen = h.dbtx.row.TlsFingerprint
			}
			status, body := h.call(t, http.MethodPut, "/pinned-certificate",
				`{"fingerprint":"`+tt.send(live)+`","pinned_fingerprint":"`+seen+`","token_secret":"`+tt.secret+`"}`)
			if status != tt.status {
				t.Fatalf("status %d (%s), want %d", status, body, tt.status)
			}
			if tt.attested != "" && tt.stores && h.rdb.Exists(context.Background(), pbsAttestationKey(h.pbsID)).Val() != 0 {
				t.Error("the attestation a trust spent is still kept")
			}
			calls := h.dbtx.queried("UpdatePBSServerTLSFingerprint")
			// A write is attempted when the certificate checks out and the row had a different pin.
			attempted := tt.stores || tt.conflict
			if len(calls) != map[bool]int{true: 1, false: 0}[attempted] {
				t.Fatalf("the pin was written %d times, want attempted = %v", len(calls), attempted)
			}
			audits := h.dbtx.auditInserts(t)
			if !tt.stores {
				if len(audits) != 0 {
					t.Errorf("a refused or unchanged pin left %d audit rows", len(audits))
				}
				return
			}
			// The write names the pin the row held and the address it was read at.
			if args := calls[0]; args[0] != live || args[2] != h.dbtx.row.ApiUrl || args[3] != tt.pin {
				t.Errorf("the update's arguments = %v, want the live pin from %q at %s", args, tt.pin, h.dbtx.row.ApiUrl)
			}
			if len(audits) != 1 || audits[0].Action != "pbs_certificate_trusted" ||
				audits[0].ResourceType != "pbs_server" || audits[0].ClusterID != (pgtype.UUID{}) {
				t.Fatalf("audit rows = %+v, want one pbs_certificate_trusted under the server", audits)
			}
			var details map[string]string
			if err := json.Unmarshal(audits[0].Details, &details); err != nil ||
				details["previous_fingerprint"] != tt.pin || details["new_fingerprint"] != live {
				t.Errorf("audit details = %s, want the previous and new fingerprints", audits[0].Details)
			}
		})
	}
}
