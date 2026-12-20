package main

import (
	"context"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/config"
	"github.com/bigjakk/nexara/internal/passwordreset"
)

// TestClearSignInLock_DoesNotQuoteARedisURLItCannotParse: the parse error quotes the URL,
// its password included, and the warning that carries the error is printed.
func TestClearSignInLock_DoesNotQuoteARedisURLItCannotParse(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{RedisURL: "redis://:s3cret-pw@redis.example.com:notaport/0", JWTSecret: "a-jwt-secret-of-sixteen-or-more"}
	err := clearSignInLock(context.Background(), cfg, nil, passwordreset.Result{})
	if err == nil || strings.Contains(err.Error(), "s3cret-pw") {
		t.Errorf("clearSignInLock = %v, want an error that does not quote the password", err)
	}
}
