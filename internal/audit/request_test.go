package audit

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// The address goes in beside what the caller recorded, never over it, and only for
// work a request asked for.
func TestAddClientIP(t *testing.T) {
	t.Parallel()
	request := WithClientIP(context.Background(), "192.0.2.7")
	for _, tt := range []struct {
		name          string
		ctx           context.Context
		details, want string
	}{
		{"no other details", request, `{}`, `{"ip":"192.0.2.7"}`},
		{"the rest byte for byte", request, ` {"size": 9007199254740993}`, `{"ip":"192.0.2.7","size": 9007199254740993}`},
		{"a row that names it already", request, `{"ip":"192.0.2.7"}`, `{"ip":"192.0.2.7"}`},
		{"a row whose ip is a guest's", request, `{"ip":"192.0.2.9"}`, `{"client_ip":"192.0.2.7","ip":"192.0.2.9"}`},
		{"not an object", request, `[1]`, `[1]`},
		{"background work", context.Background(), `{"a":1}`, `{"a":1}`},
	} {
		details, m := prepare(json.RawMessage(tt.details), uuid.Nil)
		if got := string(addClientIP(tt.ctx, details, m)); got != tt.want {
			t.Errorf("%s: %s, want %s", tt.name, got, tt.want)
		}
	}
}

// One row an hour per account, key, method and route: a page left open must not
// fill the audit log, and one refusal must not hide a different one.
func TestRequestRefusalIsOncePerHour(t *testing.T) {
	t.Parallel()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	user, key := uuid.New(), uuid.New()
	ask := func(user, key uuid.UUID, method, route string) bool {
		_, write := RequestRefusal(context.Background(), rdb, user, key, method, route)
		return write
	}
	for _, tt := range []struct {
		name          string
		user, key     uuid.UUID
		method, route string
		want          bool
	}{
		{"first", user, uuid.Nil, "PUT", "/a/:id", true},
		{"again", user, uuid.Nil, "PUT", "/a/:id", false},
		{"another method", user, uuid.Nil, "DELETE", "/a/:id", true},
		{"another route", user, uuid.Nil, "PUT", "/b", true},
		{"their API key", user, key, "PUT", "/a/:id", true},
		{"another account", uuid.New(), uuid.Nil, "PUT", "/a/:id", true},
	} {
		if got := ask(tt.user, tt.key, tt.method, tt.route); got != tt.want {
			t.Errorf("%s: write %v, want %v", tt.name, got, tt.want)
		}
	}
	mr.FastForward(requestRefusalEvery)
	if !ask(user, uuid.Nil, "PUT", "/a/:id") {
		t.Error("an hour later the refusal is not written")
	}
}
