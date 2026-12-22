package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/bigjakk/nexara/pkg/redisutil"
)

type clientIPKey struct{}

// WithClientIP marks ctx as work for a request from ip: every entry written on it,
// or on a context derived from it, records the address (addClientIP). The API's
// middleware sets it on each request, and the console handlers, whose sockets
// outlive theirs, on their own. Background work has none.
func WithClientIP(ctx context.Context, ip string) context.Context {
	return context.WithValue(ctx, clientIPKey{}, ip)
}

// addClientIP puts ctx's client address in the details of an entry, m being their
// decoded form: as "ip", the key the sign-in rows always used, or as "client_ip" in
// a row whose "ip" is something else (an IPAM mapping's). It is written into the
// text, so the rest of the details stays byte for byte what the caller wrote.
func addClientIP(ctx context.Context, details json.RawMessage, m map[string]any) json.RawMessage {
	ip, _ := ctx.Value(clientIPKey{}).(string)
	body, isObject := bytes.CutPrefix(bytes.TrimSpace(details), []byte("{"))
	if ip == "" || m == nil || !isObject {
		return details
	}
	key := "ip"
	if v, taken := m["ip"]; taken {
		if v == ip {
			return details
		}
		key = "client_ip"
	}
	value, err := json.Marshal(ip)
	if err != nil {
		return details
	}
	out := append([]byte(`{"`+key+`":`), value...)
	if len(m) > 0 {
		out = append(out, ',')
	}
	return append(out, body...)
}

// RequestRefused is the action of the row a request answered 403 writes under the
// account that made it (handlers.RecordRefusals). Its resource is the user
// (ConsoleRefusalResource, the user id), as a refused console's.
const RequestRefused = "request_refused"

// LocalRefusalAudited is the Fiber local of a request whose refusal has a row of its
// own (a refused console's or PBS shell's), so it gets no RequestRefused as well.
const LocalRefusalAudited = "refusal_audited"

// requestRefusalEvery is how often one credential's refusals on one route write a
// row. An hour, since a page left open may ask for the same thing all day; the
// access log has every request, with its account.
const requestRefusalEvery = time.Hour

// RequestRefusal is the details of a RequestRefused row and whether to write it: the
// first refusal of a user (or of one of their API keys), method and route in
// requestRefusalEvery. route is the declared pattern, never the path as sent: any
// Viewer reads details, and nothing a caller typed goes in.
func RequestRefusal(ctx context.Context, rdb *redis.Client, userID, apiKeyID uuid.UUID, method, route string) (json.RawMessage, bool) {
	details, _ := json.Marshal(map[string]string{"method": method, "route": route})
	key := "request:refused-audit:" + userID.String() + ":" + apiKeyID.String() + ":" + method + " " + route
	return details, firstIn(ctx, rdb, key, requestRefusalEvery)
}

// firstIn reports whether this is the first refusal under key in every, claimed in
// Redis. Without Redis, or when it does not answer in refusalWait, each one is.
func firstIn(ctx context.Context, rdb *redis.Client, key string, every time.Duration) bool {
	if rdb == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, refusalWait)
	defer cancel()
	first, err := redisutil.BoundedByContext(ctx, func(ctx context.Context) (bool, error) {
		return rdb.SetNX(ctx, key, "1", every).Result()
	})
	return err != nil || first
}
