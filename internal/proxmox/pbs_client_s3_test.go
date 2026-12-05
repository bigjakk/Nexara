package proxmox

import (
	"context"
	"testing"
)

// PBS answers an endpoint with its access key in the clear and no secret key;
// the client keeps neither, only that they are set. A datastore's RRD carries
// the S3 series under the RRD's own slash-separated names.
func TestPBSClientS3Decoding(t *testing.T) {
	t.Parallel()
	srv := pbsTestServer(t, map[string]interface{}{
		"/config/s3": []map[string]any{{
			"id": "endpoint01", "endpoint": "s3.example.com", "port": 9000, "path-style": 1,
			"access-key": "AKIAEXAMPLEKEY01", "rate-in": "10 MiB", "provider-quirks": []string{"skip-if-none-match-header"},
		}},
		"/admin/datastore/datastore01/rrd": []map[string]any{{
			"time": 1700000000, "s3/uploaded": 10.5, "s3/total/get": 7, "s3/total/delete": 1,
		}},
	})
	defer srv.Close()
	client := pbsTestClient(srv)

	endpoints, _, err := client.ListS3Endpoints(context.Background())
	if err != nil || len(endpoints) != 1 {
		t.Fatalf("ListS3Endpoints = %v, %v", endpoints, err)
	}
	e := endpoints[0]
	if !e.AccessKeySet || !e.SecretKeySet || e.PathStyle == nil || !*e.PathStyle || e.Port == nil || *e.Port != 9000 ||
		e.RateIn != "10 MiB" || len(e.ProviderQuirks) != 1 {
		t.Errorf("endpoint = %+v, want PBS's settings and both keys set", e)
	}

	rrd, err := client.GetDatastoreRRD(context.Background(), "datastore01", "hour", "AVERAGE")
	if err != nil || len(rrd) != 1 {
		t.Fatalf("GetDatastoreRRD = %v, %v", rrd, err)
	}
	if r := rrd[0]; r.S3Uploaded == nil || *r.S3Uploaded != 10.5 || r.S3TotalGet == nil || *r.S3TotalGet != 7 ||
		r.S3TotalDelete == nil || *r.S3TotalDelete != 1 || r.S3Downloaded != nil {
		t.Errorf("rrd entry = %+v, want the S3 series PBS sent and nothing for the rest", r)
	}
}
