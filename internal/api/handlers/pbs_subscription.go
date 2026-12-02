package handlers

import (
	"context"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// pbsSubscriptionResponse is what GET …/subscription answers: the node
// subscription read without its key, server id and signature (the same fields
// the PVE node route answers), and whether the key is an offline-signed one.
type pbsSubscriptionResponse struct {
	nodeSubscriptionResponse
	Signed bool `json:"signed"`
}

// GetPBSSubscription handles GET /api/v1/pbs-servers/:pbs_id/subscription. The
// answer is built field by field from what PBS sent, so a field PBS adds
// reaches nobody until it is added here.
func (h *BackupHandler) GetPBSSubscription(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	sub, err := client.GetSubscription(ctx)
	if err != nil {
		return mapPBSHostError(err, "")
	}
	return c.JSON(pbsSubscriptionResponse{
		nodeSubscriptionResponse: nodeSubscriptionForRead(*sub),
		Signed:                   sub.Signature != "",
	})
}

// SetPBSSubscriptionKey handles PUT /api/v1/pbs-servers/:pbs_id/subscription.
// The key is write-only: it reaches PBS in this one body, is not logged, is not
// in the audit row, and PBS's error text, which may quote it, is scrubbed by the
// client before it is read here.
func (h *BackupHandler) SetPBSSubscriptionKey(c fiber.Ctx, p *apischema.Params) error {
	return h.changePBSSubscription(c, p, "pbs_subscription_set", func(ctx context.Context, client *proxmox.PBSClient) error {
		return client.SetSubscriptionKey(ctx, p.String("key"))
	})
}

// CheckPBSSubscription handles POST /api/v1/pbs-servers/:pbs_id/subscription/check.
func (h *BackupHandler) CheckPBSSubscription(c fiber.Ctx, p *apischema.Params) error {
	return h.changePBSSubscription(c, p, "pbs_subscription_checked", func(ctx context.Context, client *proxmox.PBSClient) error {
		return client.CheckSubscription(ctx, true)
	})
}

// DeletePBSSubscription handles DELETE /api/v1/pbs-servers/:pbs_id/subscription.
func (h *BackupHandler) DeletePBSSubscription(c fiber.Ctx, p *apischema.Params) error {
	return h.changePBSSubscription(c, p, "pbs_subscription_removed", func(ctx context.Context, client *proxmox.PBSClient) error {
		return client.DeleteSubscription(ctx)
	})
}

// changePBSSubscription runs one subscription write and audits it with no
// details: the key, the server id and PBS's reply are never recorded.
func (h *BackupHandler) changePBSSubscription(c fiber.Ctx, p *apischema.Params, action string,
	call func(context.Context, *proxmox.PBSClient) error) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	// The shop is contacted from PBS: a check or a key takes longer than a read.
	ctx, cancel := context.WithTimeout(c.Context(), pbsSubscriptionTimeout)
	defer cancel()
	if err := call(ctx, client); err != nil {
		return mapPBSHostError(err, "subscription")
	}
	h.auditPBS(c, scope, pbsID, "", action, nil)
	return c.JSON(fiber.Map{"status": "ok"})
}

// pbsSubscriptionTimeout bounds a subscription write: PBS contacts the shop.
const pbsSubscriptionTimeout = 60 * time.Second
