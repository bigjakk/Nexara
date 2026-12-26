package handlers

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/portal"
)

// This file exposes the RBAC gates as Fiber middleware, so that a route's
// permission can be DECLARED where the route is registered instead of
// hand-placed inside the handler body.
//
// The gates themselves are unexported (requirePerm, requireClusterPerm and
// their non-erroring twins in permission.go) and stay that way: these
// constructors are thin wrappers, not a second implementation. There is
// exactly one place that consults the RBAC engine, and a route mounted
// through the registry reaches it by the same call graph the 544
// hand-placed checks do — which is what keeps rbac_route_guard_test.go's
// static walk meaningful for both styles at once.
//
// Attach the result to the ROUTE, never to a Group. Fiber v3 applies
// group middleware at match time, so it never appears in a route's
// Handlers slice and route-table introspection cannot see it — the same
// reasoning spelled out at length on clusterCreateLimiter in
// internal/api/middleware.go.

// PermissionRef names one permission requirement: an (action, resource)
// pair and the scope it is resolved in. It exists for RequireAnyPermission,
// where several requirements are alternatives to each other.
//
// ClusterScoped resolves the permission against the cluster named in the
// request path (cluster_id, or id — see clusterIDFromParam); otherwise the
// permission must be held globally.
type PermissionRef struct {
	Action        string
	Resource      string
	ClusterScoped bool
}

func (r PermissionRef) String() string {
	return r.Action + ":" + r.Resource
}

// RequirePermission gates a route on a global-scoped permission.
//
// Use it for system-wide resources (users, settings, RBAC, system
// reports). For anything that belongs to one cluster use
// RequireClusterPermission, so that a cluster-scoped role grant is
// honoured rather than silently insufficient.
func RequirePermission(action, resource string) fiber.Handler {
	return func(c fiber.Ctx) error {
		if err := requirePerm(c, action, resource); err != nil {
			return err
		}
		return c.Next()
	}
}

// RequireClusterPermission gates a route on a permission scoped to the
// cluster named in the request path. A global grant covers every cluster;
// a grant on a different cluster is a 403.
//
// The route must carry a :cluster_id (or :id) path parameter — without one
// clusterIDFromParam answers 400 on every request, which is a gate that
// rejects everybody rather than a gate that checks anything. Register
// refuses such a declaration at startup rather than letting it ship.
func RequireClusterPermission(action, resource string) fiber.Handler {
	return func(c fiber.Ctx) error {
		clusterID, err := clusterIDFromParam(c)
		if err != nil {
			return err
		}
		if err := requireClusterPerm(c, action, resource, clusterID); err != nil {
			return err
		}
		return c.Next()
	}
}

// RequireAnyPermission passes when the caller holds ANY of refs, and is
// how "view:vm or view:container" is declared for the handful of endpoints
// that serve both guest kinds through one path.
//
// It gates on the union deliberately: the alternatives are different names
// for the same underlying object, so a caller holding either one is
// entitled to the route, and the handler narrows to the specific object
// afterwards. Do not reach for it to paper over a route that should have
// been two routes.
//
// A failure to REACH the engine (a missing engine, a Redis outage) is
// returned immediately rather than treated as "this alternative said no":
// falling through to the next ref would turn an outage into a 403 and
// hide it, and the last ref's 403 would be the only thing anyone saw.
func RequireAnyPermission(refs ...PermissionRef) fiber.Handler {
	wantsCluster := slices.ContainsFunc(refs, func(r PermissionRef) bool { return r.ClusterScoped })
	return func(c fiber.Ctx) error {
		// Resolved once, up front, and only when some ref asks for it: a
		// malformed cluster id is the caller's mistake either way, and
		// re-parsing it per ref would report it as whichever alternative
		// happened to be tried first.
		var clusterID uuid.UUID
		if wantsCluster {
			id, err := clusterIDFromParam(c)
			if err != nil {
				return err
			}
			clusterID = id
		}
		for _, ref := range refs {
			var (
				allowed bool
				err     error
			)
			if ref.ClusterScoped {
				allowed, err = hasClusterPerm(c, ref.Action, ref.Resource, clusterID)
			} else {
				allowed, err = hasGlobalPerm(c, ref.Action, ref.Resource)
			}
			if err != nil {
				return err
			}
			if allowed {
				return c.Next()
			}
		}
		return fiber.NewError(fiber.StatusForbidden,
			"Requires one of: "+strings.Join(refNames(refs), ", "))
	}
}

// RequireAllPermissions passes only when the caller holds EVERY one of refs,
// and is how a route over two kinds of data declares both — a History, which
// is audit rows (view:audit) about one object (view:node, view:cluster, …).
//
// It is RequireAnyPermission's conjunction, resolved the same way: the
// cluster once, up front; an engine that cannot answer is the error it
// returns rather than a 403; and the refusal names every requirement, not
// only the first one missing, so a role builder sees the whole of what the
// route needs. It panics on no refs: every one of none holds, so it would
// admit everyone.
func RequireAllPermissions(refs ...PermissionRef) fiber.Handler {
	if len(refs) == 0 {
		panic("handlers: RequireAllPermissions needs at least one permission; with none it admits everyone")
	}
	wantsCluster := slices.ContainsFunc(refs, func(r PermissionRef) bool { return r.ClusterScoped })
	return func(c fiber.Ctx) error {
		var clusterID uuid.UUID
		if wantsCluster {
			id, err := clusterIDFromParam(c)
			if err != nil {
				return err
			}
			clusterID = id
		}
		for _, ref := range refs {
			var (
				allowed bool
				err     error
			)
			if ref.ClusterScoped {
				allowed, err = hasClusterPerm(c, ref.Action, ref.Resource, clusterID)
			} else {
				allowed, err = hasGlobalPerm(c, ref.Action, ref.Resource)
			}
			if err != nil {
				return err
			}
			if !allowed {
				return fiber.NewError(fiber.StatusForbidden,
					"Requires all of: "+strings.Join(refNames(refs), ", "))
			}
		}
		return c.Next()
	}
}

func refNames(refs []PermissionRef) []string {
	names := make([]string, 0, len(refs))
	for _, ref := range refs {
		names = append(names, ref.String())
	}
	return names
}

// LocalsPortalLoader and LocalsPortalAccess are the Fiber Locals keys the portal
// gate reads (the loader, set where rbac_engine is) and writes (the caller's
// resolved access, for the handler).
const (
	LocalsPortalLoader = "portal_loader"
	LocalsPortalAccess = "portal_access"
)

// errPortalGateLeftNoAccess is a portal handler that ran without the gate that resolves
// LocalsPortalAccess: the route is mounted wrong.
var errPortalGateLeftNoAccess = errors.New("the portal gate left no access in the request")

// PortalLoader is what the portal gate and the portal handlers ask: whether the
// portal is on, what a person may do with a machine, and the audit row a
// detaching request writes.
type PortalLoader interface {
	Enabled(ctx context.Context) (bool, error)
	Load(ctx context.Context, userID, machineID uuid.UUID) (portal.Access, error)
	AuditDetached(c fiber.Ctx, requestedBy uuid.UUID, d *portal.DetachedError)
}

// portalSessionOnly refuses a request that is not an interactive session: the
// first build has no portal API keys (PORTAL-PLAN section 2). Not an
// InteractiveOnly route, which is the credential routes' set.
func portalSessionOnly(c fiber.Ctx) error {
	if !AuthenticatedWithSession(c) {
		return fiber.NewError(fiber.StatusForbidden, "The portal requires an interactive login session")
	}
	return nil
}

// parsePortalMachineID reads a machine id with the same canonical rule the schema's
// uuid format applies (apischema), so a braced, urn: or bare-hex spelling is no id.
func parsePortalMachineID(raw string) (uuid.UUID, bool) {
	format, ok := apischema.LookupFormat("uuid")
	if !ok {
		return uuid.Nil, false
	}
	canon, err := format(raw)
	if err != nil {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(canon)
	return id, err == nil
}

// portalNotFound is the one answer for every way a machine can be out of reach
// to a caller: a portal that is off, an id that is not one, a machine the caller
// has no part in, one that was detached. The four must look the same.
func portalNotFound() error { return fiber.NewError(fiber.StatusNotFound, "Machine not found") }

// auditPortalDetach writes the audit row when err is the detach this request made.
func auditPortalDetach(c fiber.Ctx, loader PortalLoader, userID uuid.UUID, err error) {
	var d *portal.DetachedError
	if errors.As(err, &d) {
		loader.AuditDetached(c, userID, d)
	}
}

// portalConflict is a 409 that names its own envelope slug.
func portalConflict(slug, message string) error {
	return slugError{err: fiber.NewError(fiber.StatusConflict, message), slug: slug}
}

// RequirePortalPermission gates a route on a portal permission of the machine
// :machine_id names. The RBAC engine is not consulted: a portal member holds no
// staff role. Fails closed at every step; see PORTAL-PLAN.md section 3.
//
// Everything that is not "this caller may use this machine" is the same 404
// until the caller is known to be a member, so the answer never says whether a
// machine exists. A member who lacks the permission is told so (403), and a
// suspended or unavailable machine is a 409 for anything that is not a read.
func RequirePortalPermission(p portal.Permission) fiber.Handler {
	return func(c fiber.Ctx) error {
		userID, ok := c.Locals("user_id").(uuid.UUID)
		if !ok {
			return fiber.NewError(fiber.StatusUnauthorized, "Authentication required")
		}
		if err := portalSessionOnly(c); err != nil {
			return err
		}
		loader, ok := c.Locals(LocalsPortalLoader).(PortalLoader)
		if !ok || loader == nil {
			return InternalError(errors.New("portal gate: no loader in the request"), "Portal not configured")
		}
		on, err := loader.Enabled(c.Context())
		if err != nil {
			slog.Error("portal gate: reading the portal switch failed", "error", err)
			return fiber.NewError(fiber.StatusServiceUnavailable, "Portal check failed")
		}
		if !on {
			return portalNotFound()
		}
		// Before Load, which has side effects: only a canonical id reaches it.
		machineID, ok := parsePortalMachineID(c.Params("machine_id"))
		if !ok {
			return portalNotFound()
		}
		access, err := loader.Load(c.Context(), userID, machineID)
		if err != nil {
			if errors.Is(err, portal.ErrNoAccess) {
				auditPortalDetach(c, loader, userID, err)
				return portalNotFound()
			}
			slog.Error("portal gate: loading access failed", "machine_id", machineID, "error", err)
			return fiber.NewError(fiber.StatusServiceUnavailable, "Portal check failed")
		}
		if err := access.Allow(p); err != nil {
			switch {
			case errors.Is(err, portal.ErrSuspended):
				return portalConflict("machine_suspended", "This machine is suspended")
			case errors.Is(err, portal.ErrUnavailable):
				return portalConflict("machine_unavailable", "This machine is not available right now")
			case errors.Is(err, portal.ErrForbidden):
				return fiber.NewError(fiber.StatusForbidden, "You do not have permission to do this")
			}
			slog.Error("portal gate: unexpected answer from Allow", "error", err)
			return fiber.NewError(fiber.StatusServiceUnavailable, "Portal check failed")
		}
		c.Locals(LocalsPortalAccess, access)
		return c.Next()
	}
}
