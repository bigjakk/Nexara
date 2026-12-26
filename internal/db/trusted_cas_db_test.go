package db

import (
	"context"
	"testing"
	"time"

	gen "github.com/bigjakk/nexara/internal/db/generated"
)

// An import answers the certificates it added alone, and one that holds a certificate twice or a
// stored one does not fail. Skipped without NEXARA_TEST_DB_URL.
func TestAddTrustedCAs_SkipsTheOnesStored(t *testing.T) {
	env := setupMigration(t)
	defer env.Cleanup()
	migrateUp(t, env.Migrate)
	q := gen.New(env.Pool)
	purge := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = env.Pool.Exec(ctx, `DELETE FROM trusted_ca_certificates WHERE fingerprint LIKE 'test:%'`)
	}
	purge()
	defer purge()
	for _, step := range []struct {
		prints []string
		added  int
	}{
		{[]string{"test:01"}, 1},
		{[]string{"test:01", "test:02", "test:02"}, 1},
		{[]string{"test:01", "test:02"}, 0},
	} {
		rows, err := q.AddTrustedCAs(env.Ctx, gen.AddTrustedCAsParams{CertificatePems: step.prints, Fingerprints: step.prints})
		if err != nil || len(rows) != step.added {
			t.Errorf("import %v: %d added, %v; want %d", step.prints, len(rows), err, step.added)
		}
	}
}
