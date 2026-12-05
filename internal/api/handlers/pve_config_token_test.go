package handlers

import (
	"testing"

	"github.com/google/uuid"
)

// The token binds the cluster, the file, the object and the digest, and is not
// interchangeable with a node-config token (different purpose, same key).
func TestPVEConfigToken(t *testing.T) {
	t.Parallel()
	other := uuid.MustParse("3f2504e0-4f89-11d3-9a0c-0305e82c3302")
	tok, err := pveConfigToken(tokenTestKey, tokenCluster, pveCfgACMEPlugins, "plugin01", tokenDigest)
	if err != nil || tok == "" {
		t.Fatalf("token = %q, %v", tok, err)
	}
	nodeTok := mustToken(t, tokenTestKey, tokenCluster, "plugin01", tokenDigest)
	for _, tt := range []struct {
		name                        string
		key                         string
		cluster                     uuid.UUID
		file, id, digest, presented string
		want                        bool
	}{
		{"round trip", tokenTestKey, tokenCluster, pveCfgACMEPlugins, "plugin01", tokenDigest, tok, true},
		{"other cluster", tokenTestKey, other, pveCfgACMEPlugins, "plugin01", tokenDigest, tok, false},
		{"other file", tokenTestKey, tokenCluster, "domains.cfg", "plugin01", tokenDigest, tok, false},
		{"other id", tokenTestKey, tokenCluster, pveCfgACMEPlugins, "plugin02", tokenDigest, tok, false},
		{"other digest", tokenTestKey, tokenCluster, pveCfgACMEPlugins, "plugin01", tokenOtherDig, tok, false},
		{"other key", tokenOtherKey, tokenCluster, pveCfgACMEPlugins, "plugin01", tokenDigest, tok, false},
		{"a node-config token", tokenTestKey, tokenCluster, pveCfgACMEPlugins, "plugin01", tokenDigest, nodeTok, false},
		{"the raw digest", tokenTestKey, tokenCluster, pveCfgACMEPlugins, "plugin01", tokenDigest, tokenDigest, false},
		{"empty", tokenTestKey, tokenCluster, pveCfgACMEPlugins, "plugin01", tokenDigest, "", false},
	} {
		got, err := pveConfigTokenMatches(tt.key, tt.cluster, tt.file, tt.id, tt.digest, tt.presented)
		if err != nil || got != tt.want {
			t.Errorf("%s: matches = %v, %v, want %v", tt.name, got, err, tt.want)
		}
	}
}
