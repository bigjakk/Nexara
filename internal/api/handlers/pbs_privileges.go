package handlers

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// pbsTokenNeed is one privilege Nexara's PBS token needs on one ACL path, and
// what it is for. The table is the one in the admin guide's "What Nexara's
// Token Needs"; a screen whose read PBS refuses names its need, and the probe
// asks PBS which of them the token holds.
type pbsTokenNeed struct {
	ID        string
	Path      string
	Privilege string
	For       string
	// Below: PBS checks the privilege on a path under Path, so it counts only
	// where the ACL propagates (acl.rs roles() keeps propagating roles below).
	Below bool
}

// pbsTokenNeeds is block-shared: each group adds its lines under its own
// marker, so the registry of needs stays one table.
var pbsTokenNeeds = []pbsTokenNeed{
	// B: frame
	{"status", "/system/status", "Sys.Audit", "Server status, the server card's figures, the system report", false},
	{"power", "/system/status", "Sys.PowerManagement", "Reboot and Shutdown", false},
	{"tasks", "/system/tasks", "Sys.Audit", "every task, not only Nexara's own (the Tasks tab, the Dashboard's task cards)", false},
	{"services", "/system/services", "Sys.Audit", "the Services list", false},
	{"services-act", "/system/services", "Sys.Modify", "Start, Stop and Restart of a service", true},
	{"log", "/system/log", "Sys.Audit", "Syslog and service logs", false},
	{"apt-read", "/", "Sys.Audit", "Updates, package versions and Repositories", false},
	{"apt-write", "/", "Sys.Modify", "Refresh, changelogs and repository changes", false},
	{"subscription", "/system", "Sys.Modify", "uploading, checking and removing the subscription key", false},
	// A
	{"access-log", "/system/log", "Sys.Audit", "the Access Log", false},
	{"update-history", "/", "Sys.Audit", "Update History and its changelogs", false},
	{"update-history-termlog", "/system/log", "Sys.Audit", "the Terminal log of an Update History transaction", false},
	{"notifications", "/system/notifications", "Sys.Audit", "Notifications", false},
	{"notifications-write", "/system/notifications", "Sys.Modify", "adding, changing, removing and testing notification targets and matchers", false},
	// C
	{"certificates", "/system/certificates", "Sys.Modify", "Certificates and ACME accounts and plugins, even to read them", false},
	{"acme-domains", "/system", "Sys.Audit", "the ACME account and domains of the node settings", false},
	{"acme-domains-write", "/system", "Sys.Modify", "changing the ACME account and domains", false},
	{"users", "/access/users", "Sys.Audit", "the Users and API Token lists; without it PBS lists only the token's own user", false},
	{"users-act", "/access/users", "Permissions.Modify", "adding, changing and removing users and API tokens, and unlocking Two Factor Authentication", false},
	{"acl", "/access/acl", "Sys.Audit", "the Permissions list; without it PBS answers an empty list", false},
	{"acl-act", "/access/acl", "Permissions.Modify", "granting and removing permissions, and regenerating another token's secret", false},
	{"access", "/access", "Sys.Audit", "Show Permissions of another user or token", false},
	{"disks", "/system/disks", "Sys.Audit", "Storage / Disks: the disk, directory and ZFS lists and S.M.A.R.T.", false},
	{"disks-act", "/system/disks", "Sys.Modify", "Initialize, Wipe, Create and Remove on Storage / Disks", false},
	{"node-config", "/system", "Sys.Audit", "node options and Notes", false},
	{"node-config-write", "/system", "Sys.Modify", "changing node options and Notes", false},
	{"dns", "/system/network/dns", "Sys.Audit", "the DNS settings", false},
	{"dns-write", "/system/network/dns", "Sys.Modify", "changing the DNS settings", false},
	{"time-write", "/system/time", "Sys.Modify", "setting the time zone", false},
	{"network", "/system/network/interfaces", "Sys.Audit", "the network interfaces", false},
	{"network-write", "/system/network/interfaces", "Sys.Modify", "changing, applying and reverting the network interfaces", false},
	{"console", "/system", "Sys.Console", "the Shell", false},
	{"metrics", "/", "Sys.Audit", "the Metric Server list", false},
	{"metrics-write", "/", "Sys.Modify", "adding, changing and removing metric servers", false},
	{"traffic", "/", "Sys.Audit", "the Traffic Control list and its current rates", false},
	{"traffic-write", "/", "Sys.Modify", "adding, changing and removing traffic control rules", false},
	{"realms", "/access/domains", "Sys.Audit", "a realm's settings", false},
	{"realms-allocate", "/access/domains", "Realm.Allocate", "listing the realms of a type, and adding, changing and removing realms", false},
	{"datastore-allocate", "/datastore", "Datastore.Allocate", "Add Datastore and Remove Datastore", false},
	{"s3", "/system/s3-endpoint", "Sys.Audit", "the S3 Endpoints list (per endpoint from PBS 4.0.9)", true},
	{"s3-write", "/system/s3-endpoint", "Sys.Modify", "adding, changing and removing S3 endpoints (per endpoint from PBS 4.0.9)", true},
	{"s3-buckets", "/", "Sys.Audit", "listing an S3 endpoint's buckets", false},
	{"s3-check", "/", "Sys.Modify", "checking an S3 endpoint and resetting its counters", false},
	// D
	{"mount", "/system/disks", "Sys.Modify", "Mount and Unmount of a removable datastore, with Datastore.Modify on the datastore", false},
	{"remotes", "/remote", "Remote.Audit", "the Remotes list and a remote's settings", true},
	{"remotes-write", "/remote", "Remote.Modify", "adding, changing and removing remotes", true},
	{"encryption-keys", "/system/encryption-keys", "Sys.Audit", "the Encryption Keys list", true},
	{"encryption-keys-write", "/system/encryption-keys", "Sys.Modify", "adding, archiving and removing sync encryption keys", true},
}

// pbsNeedByID finds a need by its id.
func pbsNeedByID(id string) (pbsTokenNeed, bool) {
	for _, need := range pbsTokenNeeds {
		if need.ID == id {
			return need, true
		}
	}
	return pbsTokenNeed{}, false
}

// pbsRefusalSentence is PBS's own sentence out of a refused call's error: the
// text after "forbidden: ", already cleaned of control characters and secrets
// by the client. It is "" when PBS said nothing.
func pbsRefusalSentence(err error) string {
	_, sentence, found := strings.Cut(err.Error(), proxmox.ErrForbidden.Error()+": ")
	if !found {
		return ""
	}
	return strings.TrimSpace(sentence)
}

// mapPBSHostError answers a failed PBS host call. PBS's refusal (a 403, or a
// 401, which the client folds into ErrForbidden) becomes a 403 that says what
// PBS said and which privilege on which path the screen needs, from the need
// named by needID; anything else is mapProxmoxError's. An unknown needID gives
// PBS's sentence alone.
func mapPBSHostError(err error, needID string) error {
	if !errors.Is(err, proxmox.ErrForbidden) {
		return pbsClientRefusal(err, mapProxmoxError(err))
	}
	msg := "PBS refused"
	if sentence := pbsRefusalSentence(err); sentence != "" {
		msg += ": " + strings.TrimSuffix(sentence, ".")
	}
	msg += "."
	if need, ok := pbsNeedByID(needID); ok {
		msg += fmt.Sprintf(" Nexara's token needs %s on %s for %s.", need.Privilege, need.Path, need.For)
	}
	return upstreamForbidden(err, msg)
}

// pbsProbeNeed is one need and whether the token holds it. Held is null when
// PBS could not be asked: that is neither held nor missing.
type pbsProbeNeed struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	Privilege string `json:"privilege"`
	For       string `json:"for"`
	Held      *bool  `json:"held"`
}

// pbsProbe is what Nexara can tell about a PBS server with a token: whether it
// answers, whether it takes the token, its version, and which of the token's
// needs it holds. A server that does not answer is an answer, not an error.
type pbsProbe struct {
	Reachable     bool           `json:"reachable"`
	Authenticated bool           `json:"authenticated"`
	Version       string         `json:"version"`
	Message       string         `json:"message"`
	Needs         []pbsProbeNeed `json:"needs"`
	// Code names Message for a client to say in its own words: secret_missing, secret_again,
	// token_refused, not_pbs, version_error or unreachable; empty with no message.
	Code string `json:"code,omitempty"`
	// SameAs names a registered server that reports the same instance id, as
	// the registration check reads it from the candidate (PBS 4.1.10 and later)
	// and only for a server the caller may view; "" otherwise.
	SameAs string `json:"same_as,omitempty"`
}

// probePBS asks the server its version, which PBS answers to any authenticated
// caller and so settles reachable and authenticated, then asks once per
// distinct path of pbsTokenNeeds what the token holds there. The messages are
// fixed text: nothing PBS or the network said reaches them, which matters as the
// registration check serves an address the caller named. The version is the
// one thing the target supplies, and only once it has accepted the token.
func probePBS(ctx context.Context, client *proxmox.PBSClient) pbsProbe {
	ver, err := client.GetVersion(ctx)
	if err != nil {
		var apiErr *proxmox.APIError
		switch {
		case errors.Is(err, proxmox.ErrForbidden):
			return pbsProbe{Reachable: true, Needs: []pbsProbeNeed{}, Code: "token_refused", Message: "PBS refused the token: check its secret."}
		case errors.Is(err, proxmox.ErrNotFound):
			return pbsProbe{Reachable: true, Needs: []pbsProbeNeed{}, Code: "not_pbs", Message: "The address answered, but not as a Proxmox Backup Server."}
		case errors.As(err, &apiErr):
			return pbsProbe{Reachable: true, Needs: []pbsProbeNeed{}, Code: "version_error", Message: "PBS answered the version read with an error."}
		default:
			return pbsProbe{Needs: []pbsProbeNeed{}, Code: "unreachable", Message: "Could not connect to the PBS server."}
		}
	}

	out := pbsProbe{Reachable: true, Authenticated: true, Version: ver.Full()}
	// Only the paths PBS answered are in read; one it could not be asked about
	// leaves its needs "held: null".
	read := map[string]proxmox.PBSPermissions{}
	asked := map[string]bool{}
	for _, need := range pbsTokenNeeds {
		if asked[need.Path] {
			continue
		}
		asked[need.Path] = true
		if perms, err := client.ListPermissions(ctx, "", need.Path); err == nil {
			read[need.Path] = perms
		}
	}
	for _, need := range pbsTokenNeeds {
		row := pbsProbeNeed{ID: need.ID, Path: need.Path, Privilege: need.Privilege, For: need.For}
		if perms, ok := read[need.Path]; ok {
			propagates, held := perms[need.Path][need.Privilege]
			if need.Below {
				held = held && propagates
			}
			row.Held = &held
		}
		out.Needs = append(out.Needs, row)
	}
	return out
}

// pbsClientRefusal turns PBS's own 4xx answer into the caller's 400 with PBS's
// sentence ("no such user", a schema complaint): the request was refused, not
// the gateway broken. mapped is what the shared mapping made of err; only its
// 502 for an APIError is replaced, so 403, 404, 409 and a stale digest keep
// their answers, and a 5xx or a transport failure stays 502.
func pbsClientRefusal(err, mapped error) error {
	var fe *fiber.Error
	var apiErr *proxmox.APIError
	if !errors.As(mapped, &fe) || fe.Code != fiber.StatusBadGateway || !errors.As(err, &apiErr) {
		return mapped
	}
	if apiErr.StatusCode < 400 || apiErr.StatusCode >= 500 || apiErr.StatusCode == fiber.StatusConflict {
		return mapped
	}
	return fiber.NewError(fiber.StatusBadRequest, strings.TrimSpace(apiErr.Message))
}

// pbsConnectFailureRe is how PBS's Rust clients (hyper, reqwest, rustls,
// proxmox-s3-client) word a connection that did not complete: refused, timed out,
// no route, no such host, a certificate PBS refuses.
var pbsConnectFailureRe = regexp.MustCompile(`(?i)error trying to connect|tcp connect error|connection (?:refused|reset|timed out|closed)|timed out|no route to host|network is unreachable|dns error|failed to lookup|name or service not known|error sending request|client error \(connect|invalid peer certificate|certificate verify`)

// pbsReachedHostError answers an error from a PBS route that makes PBS call a
// host the caller named (a remote, an S3 endpoint). When PBS could not connect
// to it, the answer is one fixed sentence: PBS's own text tells a refused port,
// a silent one and a TLS service apart, which turns the route into a port
// scanner of the network PBS sits on. Any other error keeps
// mapped, the route's own answer.
func pbsReachedHostError(err error, what string, mapped error) error {
	var apiErr *proxmox.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode >= 400 && pbsConnectFailureRe.MatchString(apiErr.Message) {
		return withCause(err, fiber.NewError(fiber.StatusBadGateway, "PBS could not connect to "+what+"."))
	}
	return mapped
}
