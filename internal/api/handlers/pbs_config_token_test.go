package handlers

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

func TestPBSConfigToken(t *testing.T) {
	t.Parallel()
	pbsA := uuid.MustParse("3f2504e0-4f89-11d3-9a0c-0305e82c3301")
	pbsB := uuid.MustParse("3f2504e0-4f89-11d3-9a0c-0305e82c3302")
	digest := strings.Repeat("ab", 32)
	other := strings.Repeat("cd", 32)
	mint := func(key string, id uuid.UUID, file, d string) string {
		tok, err := pbsConfigToken(key, id, file, d)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	tok := mint(tokenTestKey, pbsA, pbsCfgS3, digest)
	// Same length as pbsCfgACMEPlugins, so only the file's bytes tell them apart.
	emptyDigest := "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	metricsTok := mint(tokenTestKey, pbsA, pbsCfgMetrics, emptyDigest)
	nodeTok := mustToken(t, tokenTestKey, pbsA, pbsCfgS3, digest)
	for _, tt := range []struct {
		name  string
		pbs   uuid.UUID
		file  string
		dig   string
		token string
		want  bool
	}{
		{"round trip", pbsA, pbsCfgS3, digest, tok, true},
		{"another server", pbsB, pbsCfgS3, digest, tok, false},
		{"another file", pbsA, pbsCfgMetrics, digest, tok, false},
		{"another file of the same length", pbsA, pbsCfgACMEPlugins, emptyDigest, metricsTok, false},
		{"another digest", pbsA, pbsCfgS3, other, tok, false},
		{"the raw digest", pbsA, pbsCfgS3, digest, digest, false},
		{"a node-config token", pbsA, pbsCfgS3, digest, nodeTok, false},
		{"no token", pbsA, pbsCfgS3, digest, "", false},
	} {
		got, err := pbsConfigTokenMatches(tokenTestKey, tt.pbs, tt.file, tt.dig, tt.token)
		if err != nil || got != tt.want {
			t.Errorf("%s: got %v, %v; want %v", tt.name, got, err, tt.want)
		}
	}
	if strings.Contains(tok, digest) {
		t.Error("the token holds the raw digest")
	}

	// The save: no token sends nothing, a match sends the fresh digest, a
	// mismatch is 409, a failed read is not a 409.
	read := func(d string, err error) func(context.Context) (string, error) {
		return func(context.Context) (string, error) { return d, err }
	}
	if d, err := pbsConfigSaveDigest(context.Background(), tokenTestKey, pbsA, pbsCfgS3, "", read("", errors.New("unused"))); d != "" || err != nil {
		t.Errorf("no token: %q, %v", d, err)
	}
	if d, err := pbsConfigSaveDigest(context.Background(), tokenTestKey, pbsA, pbsCfgS3, tok, read(digest, nil)); d != digest || err != nil {
		t.Errorf("match: %q, %v", d, err)
	}
	_, err := pbsConfigSaveDigest(context.Background(), tokenTestKey, pbsA, pbsCfgS3, tok, read(other, nil))
	var fe *fiber.Error
	if !errors.As(err, &fe) || fe.Code != fiber.StatusConflict {
		t.Errorf("mismatch: %v", err)
	}
	_, err = pbsConfigSaveDigest(context.Background(), tokenTestKey, pbsA, pbsCfgS3, tok, read("", errors.New("boom")))
	if err == nil || (errors.As(err, &fe) && fe.Code == fiber.StatusConflict) {
		t.Errorf("a failed read is 409: %v", err)
	}
}
