package audit

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/redis/go-redis/v9"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/pkg/redisutil"
)

// ConsoleOpenRefused is the action of the one row a refused console open
// writes, whether the mint refused the permission (internal/api/handlers,
// ConsoleToken) or the WebSocket gate refused a token for another console
// (internal/ws). Its resource is the user (ConsoleRefusalResource, the user id), as the mint's.
const ConsoleOpenRefused = "console_open_refused"

// ConsoleRefusalResource is that row's resource type.
const ConsoleRefusalResource = "auth"

// Why a console open was refused.
const (
	ConsoleRefusedPermission = "permission" // no console:<resource> on the cluster
	// ConsoleRefusedPermissionAtOpen: a signed console token reached its socket without
	// its permission, so it was minted before the permission went (within its minute)
	// or forged with a leaked key. Its own reason keeps it out of the mint's details
	// and dedupe, which anyone can fill by asking for a console they may not open.
	ConsoleRefusedPermissionAtOpen = "permission_at_open"
	ConsoleRefusedScope            = "scope"  // the token was minted for another console
	ConsoleRefusedAccess           = "access" // a portal console's access was gone when it opened
	ConsoleRefusedLimit            = "limit"  // a portal console would pass the open-console caps
	ConsoleRefusedReplay           = "replay" // a single-use portal token was presented again, or could not be claimed
)

// consoleRefusalEvery is how often one user's refusals for one cluster and
// reason write a row: any signed-in user can ask for a refusal at will.
const consoleRefusalEvery = time.Minute

// consoleRefusalWait bounds the cluster lookup and the Redis claim.
const consoleRefusalWait = time.Second

// ClusterGetter is the lookup ConsoleOpenRefusal names the row's cluster with.
type ClusterGetter interface {
	GetCluster(ctx context.Context, id uuid.UUID) (db.Cluster, error)
}

// ConsoleOpenRefusal is the cluster and details of the row a refused console
// open writes (action ConsoleOpenRefused, resource ConsoleRefusalResource and
// the user's id), and whether to write it: the first refusal of a user, cluster and reason in
// consoleRefusalEvery (claimed in Redis, as the silent mint's dedupe is; without
// Redis, or when it does not answer, every one). The cluster is set only when
// one by that id is found, so no row is filed under an id that names nothing.
// The details are the reason and the console type, a value checked against its
// vocabulary before it gets here; nothing a caller typed goes in (no node name,
// no query value): view:audit is held by every built-in Viewer.
func ConsoleOpenRefusal(ctx context.Context, clusters ClusterGetter, rdb *redis.Client, userID uuid.UUID,
	clusterID, reason, consoleType string) (pgtype.UUID, json.RawMessage, bool) {
	ctx, cancel := context.WithTimeout(ctx, consoleRefusalWait)
	defer cancel()
	var cluster pgtype.UUID
	scope := "none"
	if id, err := uuid.Parse(clusterID); err == nil {
		if _, err := clusters.GetCluster(ctx, id); err == nil {
			cluster, scope = pgtype.UUID{Bytes: id, Valid: true}, id.String()
		}
	}
	details, _ := json.Marshal(map[string]string{"reason": reason, "type": consoleType})
	if rdb == nil {
		return cluster, details, true
	}
	key := "console:refused-audit:" + userID.String() + ":" + scope + ":" + reason
	first, err := redisutil.BoundedByContext(ctx, func(ctx context.Context) (bool, error) {
		return rdb.SetNX(ctx, key, "1", consoleRefusalEvery).Result()
	})
	return cluster, details, err != nil || first
}

// PortalConsoleRefusal is ConsoleOpenRefusal for a portal console token: the same
// row, with the portal machine and via "portal" in its details (a UUID the token
// carried, signed, and the console type: nothing a caller typed). It has no
// cluster, which only the portal's own access check resolves; the dedupe is per
// user, machine and reason.
func PortalConsoleRefusal(ctx context.Context, rdb *redis.Client, userID uuid.UUID, machineID, reason, consoleType string) (json.RawMessage, bool) {
	ctx, cancel := context.WithTimeout(ctx, consoleRefusalWait)
	defer cancel()
	details, _ := json.Marshal(map[string]string{
		"reason": reason, "type": consoleType, "via": "portal", "portal_machine_id": machineID,
	})
	if rdb == nil {
		return details, true
	}
	key := "console:refused-audit:" + userID.String() + ":portal:" + machineID + ":" + reason
	first, err := redisutil.BoundedByContext(ctx, func(ctx context.Context) (bool, error) {
		return rdb.SetNX(ctx, key, "1", consoleRefusalEvery).Result()
	})
	return details, err != nil || first
}
