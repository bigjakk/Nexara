package handlers

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// sdnDryRunNeeds is the sentence a 501 gets: the call is Proxmox VE 9.1.9's, and a
// 501 can come from the API node that took the request as well as the target.
const sdnDryRunNeeds = "The SDN dry-run needs Proxmox VE 9.1.9 on both the node that receives the call and the node picked."

// sdnDryRunTimeout bounds the node's diff computation.
const sdnDryRunTimeout = 20 * time.Second

// sdnSecretMask replaces a credential in a dry-run diff.
const sdnSecretMask = "******"

// sdnSecretWord is every word after which an FRR or interfaces file carries a
// credential: BGP/OSPF/IS-IS/LDP passwords and keys (neighbor X password,
// ip ospf authentication-key, message-digest-key N md5 KEY, isis password,
// area-/domain-password, key-string, tcp-ao) and WireGuard's private and
// preshared keys. "key" is the bare word of `key SECRET`; a key chain's name is not one.
var sdnSecretWord = regexp.MustCompile(`(?i)\b(\w*password\w*|passwd|passphrase|secret|md5|key-string|authentication-key|authentication|auth-key|message-digest-key|private[ _-]?key|preshared[ _-]?key|psk|tcp-ao|key)\b`)

// maskSDNSecrets hides every credential in a dry-run diff before it leaves
// Nexara. The diff shows what Proxmox would write, so the secrets are in its
// context and changed lines alike. A line holding a secret word keeps
// everything up to the word and loses the rest of the line (over-masking an
// authentication-type line is harmless; leaking a key is not).
func maskSDNSecrets(diff string) string {
	if diff == "" {
		return ""
	}
	lines := strings.Split(diff, "\n")
	for i, line := range lines {
		for _, m := range sdnSecretWord.FindAllStringSubmatchIndex(line, -1) {
			end := m[3]
			if strings.EqualFold(line[m[2]:end], "key") && (strings.HasPrefix(line[end:], "-") ||
				strings.HasPrefix(strings.ToLower(strings.TrimLeft(line[end:], " \t")), "chain")) {
				continue // key-chain NAME and key chain NAME name a chain
			}
			lines[i] = strings.TrimRight(line[:end], " \t\r") + " " + sdnSecretMask
			break
		}
	}
	return strings.Join(lines, "\n")
}

// SDNDryRun handles GET /api/v1/clusters/:cluster_id/sdn/dry-run?node=.
// The answer is Proxmox's diff of the FRR and SDN interfaces files an apply
// would write on the node, with credentials masked. Nothing of Proxmox's own
// error text is passed on: a failed run could quote the configuration.
func (h *NetworkHandler) SDNDryRun(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	nodeName := p.String("node")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.Context(), sdnDryRunTimeout)
	defer cancel()
	out, err := pxClient.GetSDNDryRun(ctx, nodeName)
	if err != nil {
		return sdnDryRunError(err, clusterID.String(), nodeName)
	}
	return c.JSON(proxmox.SDNDryRun{
		FRRDiff:        maskSDNSecrets(out.FRRDiff),
		InterfacesDiff: maskSDNSecrets(out.InterfacesDiff),
	})
}

// sdnDryRunError answers a failed dry-run in fixed words (see SDNDryRun); the
// log line carries the error masked.
func sdnDryRunError(err error, clusterID, node string) error {
	slog.Warn("SDN dry-run failed", "cluster_id", clusterID, "node", node, "error", maskSDNSecrets(err.Error()))
	var apiErr *proxmox.APIError
	switch {
	case errors.Is(err, proxmox.ErrForbidden):
		return fiber.NewError(fiber.StatusForbidden, "Proxmox refused the dry-run: the API token needs Sys.Audit on the node")
	case errors.Is(err, proxmox.ErrConnectionFailed):
		return fiber.NewError(fiber.StatusBadGateway, "Failed to connect to Proxmox")
	case errors.As(err, &apiErr) && apiErr.StatusCode == fiber.StatusNotImplemented:
		return fiber.NewError(fiber.StatusUnprocessableEntity, sdnDryRunNeeds)
	}
	return fiber.NewError(fiber.StatusBadGateway, "Proxmox could not compute the dry-run on "+node)
}
