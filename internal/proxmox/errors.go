package proxmox

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

var (
	// ErrNotFound indicates the requested resource does not exist (HTTP 404).
	ErrNotFound = errors.New("resource not found")

	// ErrForbidden indicates insufficient permissions (HTTP 401/403).
	ErrForbidden = errors.New("forbidden")

	// ErrConnectionFailed indicates the Proxmox host is unreachable.
	ErrConnectionFailed = errors.New("connection failed")

	// ErrNoAnswerInTime rides alongside ErrConnectionFailed when the request
	// was written to a connection (httptrace's WroteRequest) and the answer did
	// not come before a deadline: a write may have gone through. A timeout
	// before that (a dial, a TLS handshake the server never answers) is
	// ErrConnectionFailed alone. Set from net.Error.Timeout(), never from text.
	ErrNoAnswerInTime = errors.New("no answer in time")

	// ErrCertificateRefused rides alongside ErrConnectionFailed when the endpoint's
	// certificate failed verification: its CA, its dates or its names. Set from the
	// error's type, never from text: the peer can write a refusal's words into a redirect.
	ErrCertificateRefused = errors.New("certificate refused")

	// ErrInvalidResponse indicates the API returned an unparseable response.
	ErrInvalidResponse = errors.New("invalid response")

	// ErrGuestAgentUnavailable indicates the QEMU guest agent is not responding
	// in the guest. Read paths model this as a nil result instead, because "no
	// agent" is a normal state to report; write paths return this error, since
	// there the caller asked for something that demonstrably did not happen.
	ErrGuestAgentUnavailable = errors.New("qemu guest agent unavailable")

	// ErrInvalidInput indicates the caller supplied an argument the client
	// refused to send — a malformed identifier that would corrupt the request
	// path, say. It never reaches the network, so handlers should surface it as
	// a client error rather than as a Proxmox failure.
	ErrInvalidInput = errors.New("invalid input")

	// ErrRequestTooLarge indicates the request body is over what any Proxmox
	// accepts, and so was not sent. pveproxy refuses a body over its post limit
	// with a 501 after reading only the request head, and does not read the rest:
	// against a real one the sender may see the connection reset instead of the
	// 501, so a request that is certain to be refused is refused here, where the
	// answer is the same whatever the network does. It never reaches the network;
	// handlers surface it as 413.
	ErrRequestTooLarge = errors.New("request too large")

	// ErrRequestNotSent marks a request that never left this process — the
	// request was never written — so the server cannot have acted on it. It
	// rides alongside the error that stopped it (ErrConnectionFailed, usually).
	// Only a call that has to tell "never sent" from "sent, answer lost" sets
	// it: startVzdump, for a backup job run. Everywhere else a failed
	// connection is ErrConnectionFailed alone.
	ErrRequestNotSent = errors.New("request not sent")
)

// APIError represents a non-sentinel HTTP error from the Proxmox API.
type APIError struct {
	StatusCode int
	Message    string
	// Fields is Proxmox's per-parameter rejection map, set only when the
	// response carried one. Message already holds the same content flattened
	// in a stable order, so prefer Message for anything user-facing — a Go map
	// has no order, and ranging this directly reintroduces the per-request
	// shuffle that sorting Message exists to prevent.
	Fields map[string]string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("proxmox API error %d: %s", e.StatusCode, e.Message)
}

// IsParameterRejection reports whether Proxmox refused the caller's own
// parameters, rather than failing to carry the request out.
//
// Both halves are load-bearing. The per-field map is how a rejection is
// recognised at all, and the 400 is what keeps the meaning: checkStatus parses
// every body from 400 up, so a reverse proxy answering 503 with an
// {"errors":{...}} document would otherwise be reported as the operator's
// mistake — and, being a client error, would stop being retried.
func (e *APIError) IsParameterRejection() bool {
	return e.StatusCode == http.StatusBadRequest && len(e.Fields) > 0
}

// IsGroupsMigratedError reports whether err is the Proxmox VE 9.x response
// indicating HA groups have been migrated to (and superseded by) HA rules — at
// which point the /cluster/ha/groups write endpoints are soft-disabled and
// return an error containing "migrated to rules".
func IsGroupsMigratedError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "migrated to rules")
}

// IsHARulesUnsupportedError reports whether err is a PVE too old to have
// /cluster/ha/rules at all. HA affinity rules arrived in pve-ha-manager 5.0.2
// (PVE 9.0); before that the path is unrouted, and PVE's dispatcher answers an
// unrouted path with 501 and "Method 'GET /cluster/ha/rules' not implemented".
// The same 501 is recorded elsewhere in this package, from a real incident —
// see CreateCephPool's note on the singular pool path.
//
// It is the counterpart to IsGroupsMigratedError at the other end of the same
// migration: one version range has groups and no rules, the next has rules and
// soft-disabled groups. Both mean "there are none of these here", which is a
// different answer from "the listing failed" — and callers that cannot tell the
// two apart treat an unreachable cluster as a cluster with no HA rules.
//
// Matched on 501 alone, deliberately. The rolling orchestrator uses this to
// decide whether to drain a node with no HA constraints loaded, so every widening
// is a way for a failure to read as "this cluster has no HA rules":
//
//   - not the message, or a 503 from a proxy whose body happens to say the words
//     would pass;
//   - not ErrNotFound either, tempting as it looks. checkStatus maps any 404 to
//     that sentinel and discards the body, and Nexara is explicitly deployed
//     behind nginx/Traefik/Caddy — so a proxy rewrite, a misrouted path or an
//     auth gateway answering 404 would be indistinguishable from PVE 8. No real
//     PVE answers 404 here, so the branch would only ever admit impostors.
func IsHARulesUnsupportedError(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotImplemented
}

// IsNotInClusterError reports whether err is PVE's answer for
// GET /cluster/config/join on a node that is not part of a cluster.
//
// It is a distinct outcome from "the call failed", and the distinction is
// load-bearing: a standalone node is a perfectly healthy configuration
// that the SPA has a purpose-built empty state for ("No corosync nodes
// found. This may be a standalone node."). Treating the response as an
// error puts a red banner over a working install.
//
// Matched on 424 alone, for the reason IsHARulesUnsupportedError gives at
// length about 501: the message would match a proxy whose body happened to
// contain the words, and 424 is a status nothing between Nexara and PVE
// has a reason to invent. The raise is in pve-cluster,
// src/PVE/API2/ClusterConfig.pm:
//
//	PVE::Exception::raise('node is not in a cluster, no join info available!',
//	    code => HTTP::Status::HTTP_FAILED_DEPENDENCY) if !($conf && $conf->{main});
//
// Its own FIXME proposes returning an empty object in a later release, so
// a caller must tolerate both this status and an empty answer.
func IsNotInClusterError(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusFailedDependency
}

// IsGuestNotRunningError reports whether err is the Proxmox response for a
// console-proxy call (vncproxy/termproxy) against a guest that is not running,
// e.g. "VM 105 not running" or "CT 105 not running".
func IsGuestNotRunningError(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && strings.Contains(apiErr.Message, "not running")
}

// IsLockedError reports whether err is a Proxmox "VM/CT is locked (…)"
// response — returned when an operation (e.g. migrate) is attempted on a guest
// that is already locked by another in-flight task such as an HA-managed
// migration that is still settling. These are transient: the lock clears once
// the holding task finishes, so the operation is safe to retry after waiting.
func IsLockedError(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && strings.Contains(apiErr.Message, "is locked")
}

// IsConfigStale reports whether err is Proxmox refusing a guest configuration write because the file is no
// longer the one its digest was read from: pve-common's words for a container, qemu-server's for a VM,
// misspelt before 8.2.5.
func IsConfigStale(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "detected modified configuration") ||
		strings.Contains(msg, "checksum mismatch (file change") || strings.Contains(msg, "checksum missmatch (file change")
}

var guestConfigMissingRE = regexp.MustCompile(`Configuration file '[^']+' does not exist`)

// IsGuestConfigMissingError reports whether err is Proxmox saying that the node asked holds no
// configuration of the guest: AbstractConfig::load_config dies with "Configuration file
// 'nodes/pve-01/lxc/104.conf' does not exist", a plain 500. A guest that is gone answers it, and so
// does one that moved to another node, so a caller looks for the guest elsewhere before it takes it
// for gone. Matched on the whole sentence: any other failure is not an answer about the guest.
func IsGuestConfigMissingError(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusInternalServerError &&
		guestConfigMissingRE.MatchString(apiErr.Message)
}

// ErrBootstrapAuthFailed indicates PVE rejected the username/password pair
// supplied during cluster onboarding.
//
// Distinct from ErrForbidden, which a caller reads as "the stored API token
// lacks a privilege". Here there is no stored token yet and the operator typed
// the credential moments ago, so the actionable message is a different one.
var ErrBootstrapAuthFailed = errors.New("bootstrap authentication failed")

// TFARequiredError reports that the account used for onboarding has two-factor
// authentication enabled and PVE answered with a challenge instead of a ticket.
//
// Recoverable: the operator retries with a one-time code, which rides the same
// /access/ticket request as the password.
type TFARequiredError struct {
	Username string
}

func (e *TFARequiredError) Error() string {
	return fmt.Sprintf("proxmox: %s requires a two-factor code", e.Username)
}

// TokenExistsError reports that the API token onboarding wanted to mint is
// already present on the cluster.
//
// It is a typed error rather than a retry-with-another-name because
// auto-suffixing is precisely the wrong response: each attempt would leave
// behind another live privsep=0 Administrator credential whose secret nobody
// holds. The operator picks a different name, or removes the old token.
type TokenExistsError struct {
	UserID    string
	TokenName string
}

func (e *TokenExistsError) Error() string {
	return fmt.Sprintf("proxmox: API token %s!%s already exists", e.UserID, e.TokenName)
}

// NodeNotOnlineError reports a node that GET /nodes did not list as online, so
// nothing was sent to it. RunBackupJob returns it on its own when the job is
// pinned to that node, and records it per node otherwise (see
// backupJobRunTargets).
type NodeNotOnlineError struct {
	Node string
	// Status is the node's status as GET /nodes reported it — "offline" or
	// "unknown" — or empty when Proxmox did not list the node at all.
	Status string
}

func (e *NodeNotOnlineError) Error() string {
	if e.Status == "" {
		return fmt.Sprintf("Proxmox lists no node named %s", e.Node)
	}
	return fmt.Sprintf("node %s is not online (Proxmox reports it as %s)", e.Node, e.Status)
}

// IsAlreadyExistsError reports whether err is Proxmox's "this object is
// already there" response.
//
// Matched on the message because PVE signals it with a plain 500 and a die()
// string rather than a distinguishing status code — "user 'x@pve' already
// exists", "token with same name already exists". The match is deliberately
// loose (substring, case-insensitive) to cover both the singular and plural
// phrasings PVE uses across endpoints and versions.
func IsAlreadyExistsError(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), "already exist")
}
