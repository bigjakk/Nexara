package handlers

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// A TLS front for the harness's stand-in PBS, since the check only dials https.
// It answers from the harness's routes and records each request's secret.
type pbsTLSFront struct {
	*httptest.Server
	mu      sync.Mutex
	headers []string
	targets []string
}

func (f *pbsTLSFront) authorizations() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.headers...)
}

// asked reports whether any request's target ended in suffix.
func (f *pbsTLSFront) asked(suffix string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.ContainsFunc(f.targets, func(target string) bool { return strings.HasSuffix(target, suffix) })
}

func newPBSTLSFront(t *testing.T, h *pbsUPIDHarness) (*pbsTLSFront, string) {
	t.Helper()
	front := &pbsTLSFront{}
	front.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		front.mu.Lock()
		front.headers = append(front.headers, r.Header.Get("Authorization"))
		front.targets = append(front.targets, r.RequestURI)
		front.mu.Unlock()
		target, _, _ := strings.Cut(r.RequestURI, "?")
		answer := h.capture.answerFor(r.Method, target)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(answer.status)
		_, _ = w.Write([]byte(answer.body))
	}))
	t.Cleanup(front.Close)
	sum := sha256.Sum256(front.Certificate().Raw)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return front, strings.Join(parts, ":")
}

// pbsCheckMirror mirrors POST /pbs-servers/check's body (registry_pbs.go).
func pbsCheckMirror(t *testing.T) apischema.Properties {
	t.Helper()
	opt := apischema.Property{Type: apischema.String, Optional: true}
	return compiledMirror(t, apischema.Properties{
		"api_url": {Type: apischema.String}, "token_id": {Type: apischema.String},
		"token_secret": opt, "tls_fingerprint": opt,
		"attached_cluster_id": opt, "pbs_server_id": opt,
		"allow_private_address": {Type: apischema.Boolean, Optional: true},
	})
}

// The registration check sends the stored secret only to the address and the
// pin it was saved for, in full: a changed URL or pin with no secret typed
// answers "type it again" and nothing leaves; a new secret is used as typed.
func TestPBSCheckSendsTheStoredSecretOnlyWhereItWasSaved(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name       string
		body       func(url, fp string) string
		wantSent   bool
		wantSecret string
		wantMsg    string
	}{
		{"unchanged address and pin", func(url, fp string) string {
			return `{"pbs_server_id":"%ID%","token_id":"nexara@pbs!token01","api_url":"` + url + `","tls_fingerprint":"` + fp + `"}`
		}, true, "token-secret-value", ""},
		{"a new address, no secret", func(url, fp string) string {
			return `{"pbs_server_id":"%ID%","token_id":"nexara@pbs!token01","api_url":"` + url + `/other","tls_fingerprint":"` + fp + `","allow_private_address":true}`
		}, false, "", secretAgainMessage},
		{"a new pin, no secret", func(url, _ string) string {
			return `{"pbs_server_id":"%ID%","token_id":"nexara@pbs!token01","api_url":"` + url + `","tls_fingerprint":"AA:BB","allow_private_address":true}`
		}, false, "", secretAgainMessage},
		{"a new address with a secret", func(url, fp string) string {
			return `{"pbs_server_id":"%ID%","token_id":"nexara@pbs!token01","api_url":"` + url + `/other","tls_fingerprint":"` + fp + `","token_secret":"typed-secret","allow_private_address":true}`
		}, true, "typed-secret", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			front, fp := newPBSTLSFront(t, h)
			h.dbtx.row.ApiUrl = front.URL
			h.dbtx.row.TlsFingerprint = fp
			h.answer(http.MethodGet, "/access/permissions", pbsData(`{}`))
			pbsH := NewPBSHandler(db.New(h.dbtx), pbsUPIDEncKey, nil)
			h.app.Post("/api/v1/pbs-servers/check", withRequestParams(t, pbsCheckMirror(t), nil, pbsH.Check))

			body := strings.ReplaceAll(tt.body(front.URL, fp), "%ID%", h.pbsID.String())
			req := httptest.NewRequest(http.MethodPost, "/api/v1/pbs-servers/check", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := h.app.Test(req)
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()
			var got pbsProbe
			if err := json.NewDecoder(resp.Body).Decode(&got); err != nil || resp.StatusCode != fiber.StatusOK {
				t.Fatalf("status %d, decode %v", resp.StatusCode, err)
			}

			sent := front.authorizations()
			if (len(sent) > 0) != tt.wantSent {
				t.Fatalf("PBS saw %d requests, want some = %v", len(sent), tt.wantSent)
			}
			for _, auth := range sent {
				if !strings.HasSuffix(auth, ":"+tt.wantSecret) {
					t.Errorf("a request carried %q, want the secret %q", auth, tt.wantSecret)
				}
			}
			if tt.wantSent && !got.Authenticated {
				t.Errorf("probe = %+v, want authenticated", got)
			}
			// Only an attempt to move the address is audited, as Update does.
			wantAudit := tt.name == "a new address, no secret"
			audits := h.dbtx.auditInserts(t)
			if wantAudit != (len(audits) == 1 && audits[0].Action == "pbs_credential_redirect_refused") ||
				(!wantAudit && len(audits) != 0) {
				t.Errorf("audit rows = %d, want one redirect refusal = %v", len(audits), wantAudit)
			}
			if !tt.wantSent && got.Message != tt.wantMsg {
				t.Errorf("message = %q, want %q", got.Message, tt.wantMsg)
			}
		})
	}
}

// A new server answers what PBS says: a refused token is authenticated:false,
// and a privilege PBS does not list is held:false.
func TestPBSCheckAnswersAnUnsavedServer(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	front, fp := newPBSTLSFront(t, h)
	pbsH := NewPBSHandler(db.New(h.dbtx), pbsUPIDEncKey, nil)
	h.app.Post("/api/v1/pbs-servers/check", withRequestParams(t, pbsCheckMirror(t), nil, pbsH.Check))
	body := `{"api_url":"` + front.URL + `","token_id":"nexara@pbs!token01","token_secret":"s","tls_fingerprint":"` +
		fp + `","allow_private_address":true}`

	post := func() pbsProbe {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/pbs-servers/check", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := h.app.Test(req)
		if err != nil {
			t.Fatalf("app.Test: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()
		var got pbsProbe
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return got
	}

	h.answer(http.MethodGet, "/access/permissions", pbsData(`{}`))
	got := post()
	if !got.Authenticated || len(got.Needs) == 0 || got.Needs[0].Held == nil || *got.Needs[0].Held {
		t.Errorf("probe = %+v, want authenticated with the first need missing", got)
	}
	h.answer(http.MethodGet, "/version", pbsRefusal(http.StatusUnauthorized, "authentication failed"))
	if got := post(); !got.Reachable || got.Authenticated {
		t.Errorf("a refused token = %+v, want reachable, not authenticated", got)
	}
}

// A candidate that reports an instance id another registered server holds is
// named in same_as, unless that is the server being edited; a candidate older
// than 4.1.10 is never asked.
func TestPBSCheckNamesAServerRegisteredTwice(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, version string
		editing       bool
		want          string
		wantAsked     bool
	}{
		{"a twin", "4.2.14", false, "pbs02", true},
		{"the server being edited is not its own twin", "4.2.14", true, "", true},
		{"an older PBS is not asked", "4.1.9", false, "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			front, fp := newPBSTLSFront(t, h)
			h.answer(http.MethodGet, "/access/permissions", pbsData(`{}`))
			full := strings.SplitN(tt.version, ".", 3)
			h.answer(http.MethodGet, "/version", pbsData(fmt.Sprintf(`{"version":"%s.%s","release":"%s"}`, full[0], full[1], full[2])))
			h.answer(http.MethodGet, "/nodes/localhost/identity", pbsData(`{"pbs-instance-id":"id-01"}`))
			h.dbtx.allow("ListPBSServers", db.PbsServer{ID: h.pbsID, Name: "pbs02", InstanceID: "id-01"})
			pbsH := NewPBSHandler(db.New(h.dbtx), pbsUPIDEncKey, nil)
			h.app.Post("/api/v1/pbs-servers/check", withRequestParams(t, pbsCheckMirror(t), nil, pbsH.Check))
			body := `{"api_url":"` + front.URL + `","token_id":"nexara@pbs!token01","token_secret":"s","tls_fingerprint":"` +
				fp + `","allow_private_address":true}`
			if tt.editing {
				h.dbtx.row.ApiUrl = front.URL
				h.dbtx.row.TlsFingerprint = fp
				body = `{"pbs_server_id":"` + h.pbsID.String() + `","api_url":"` + front.URL +
					`","token_id":"nexara@pbs!token01","token_secret":"s","tls_fingerprint":"` + fp + `"}`
			}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/pbs-servers/check", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := h.app.Test(req)
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()
			var got pbsProbe
			if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
				t.Fatalf("decode: %v", err)
			}
			asked := front.asked("/nodes/localhost/identity")
			if got.SameAs != tt.want || asked != tt.wantAsked {
				t.Errorf("same_as = %q, identity asked = %v; want %q and %v", got.SameAs, asked, tt.want, tt.wantAsked)
			}
		})
	}
}
