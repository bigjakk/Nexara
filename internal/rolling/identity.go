package rolling

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// IdentityTargets keeps the targets a guest on source may move to under the
// rule that needs no uid (proxmox.IdentityRefusesTarget), as Proxmox's bulk
// migrate applies it to every guest, from the version each node runs now.
// refused says, for each target left out, why.
func IdentityTargets(ctx context.Context, client *proxmox.Client, source string, targets []string) (kept []string, refused map[string]string) {
	versions := client.NodeVersions(ctx, append([]string{source}, targets...))
	return identityFilter(versions, source, targets)
}

func identityFilter(versions map[string]string, source string, targets []string) (kept []string, refused map[string]string) {
	refused = map[string]string{}
	for _, t := range targets {
		if !proxmox.IdentityRefusesTarget(versions[source], versions[t]) {
			kept = append(kept, t)
			continue
		}
		refused[t] = identityRefusal(t, versions[t], source)
	}
	return kept, refused
}

// identityRefusal is why target is no target for a guest on source.
func identityRefusal(target, targetVersion, source string) string {
	return fmt.Sprintf("%s runs Proxmox VE %s, and a guest on %s needs %s or later to keep its identity",
		target, proxmox.NodeVersion(targetVersion), source, proxmox.CapNodeGuestIdentity)
}

// IdentityRefusals joins refused's reasons in node order.
func IdentityRefusals(refused map[string]string) string {
	reasons := make([]string, 0, len(refused))
	for _, node := range slices.Sorted(maps.Keys(refused)) {
		reasons = append(reasons, refused[node])
	}
	return strings.Join(reasons, "; ")
}

// drainTargets is a drain's targets less those the identity rule refuses for
// the guests on source, which it logs; failure is the node's failure when none
// is left. In a rolling update's usual order the node being drained is the
// older one, which nothing refuses.
func (o *Orchestrator) drainTargets(ctx context.Context, client *proxmox.Client, source string, targets []string) (kept []string, failure string) {
	kept, refused := IdentityTargets(ctx, client, source, targets)
	if len(refused) > 0 {
		o.logger.Info("rolling: leaving out targets that would drop the guests' identity",
			"node", source, "reasons", IdentityRefusals(refused))
	}
	if len(kept) == 0 {
		failure = "no available target nodes for migration"
		if len(refused) > 0 {
			failure += ": " + IdentityRefusals(refused)
		}
	}
	return kept, failure
}
