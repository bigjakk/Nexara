package proxmox

import (
	"context"
	"testing"
)

// A PBS config read answers its file's digest beside data, not in it, and a
// write that sends it back is refused if the file changed.
func TestDoWithDigestReadsTheDigestBesideData(t *testing.T) {
	t.Parallel()
	const digest = "0f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c4b5a69788796a5b4c3d2e1f0"
	srv, _ := newRecordingServer(t, `{"data":{"name":"datastore01"},"digest":"`+digest+`"}`)
	var cfg PBSDatastoreConfig
	got, err := pbsTestClient(srv).doWithDigest(context.Background(), "/config/datastore/datastore01", &cfg)
	if err != nil || got != digest || cfg.Name != "datastore01" {
		t.Errorf("doWithDigest = %q, %v (%+v), want the digest and the config", got, err, cfg)
	}
}
