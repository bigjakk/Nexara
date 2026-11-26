package handlers

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// ListNamespaces handles GET /api/v1/pbs-servers/:pbs_id/datastores/:store/namespaces:
// the datastore's namespaces from parent down, max_depth levels, read live.
// Neither is sent to PBS unless the caller named it; an empty parent is the
// root, which PBS lists by default.
func (h *BackupHandler) ListNamespaces(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSPerm(c, pbsID, "view"); err != nil {
		return err
	}

	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	parent, _ := p.OptString("parent")
	namespaces, err := client.ListNamespaces(c.Context(), p.String("store"), parent, optIntPtr(p.OptInt("max_depth")))
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, namespaces)
}
