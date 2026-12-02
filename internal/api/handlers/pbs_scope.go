package handlers

import (
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

// requirePBSScopePerm checks a second permission of an AllOf PBS route on the
// scope the route's first gate (requirePBSHostPerm or requirePBSPerm) returned:
// a PBS server that belongs to a cluster is checked on that cluster, a standalone
// one globally.
func requirePBSScopePerm(c fiber.Ctx, scope pgtype.UUID, action, resource string) error { //nolint:unused // callers arrive with CA2, CC1 and every AllOf route
	if scope.Valid {
		return requireClusterPerm(c, action, resource, uuid.UUID(scope.Bytes))
	}
	return requirePerm(c, action, resource)
}
