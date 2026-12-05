package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// PBS's S3 endpoints (proxmox-backup src/api2/config/s3.rs, admin/s3.rs; PBS
// 4.0.4). The list and the read answer s3.cfg's digest beside the data, and a
// write sends it back. s3.cfg holds the secret keys, which PBS never answers and
// the digest does not cover.

// ListS3Endpoints lists the endpoints the token may audit, and the digest of
// s3.cfg.
func (c *PBSClient) ListS3Endpoints(ctx context.Context) ([]PBSS3Endpoint, string, error) {
	var wire []pbsS3EndpointWire
	digest, err := c.doWithDigest(ctx, "/config/s3", &wire)
	if err != nil {
		return nil, "", fmt.Errorf("list PBS S3 endpoints: %w", err)
	}
	out := make([]PBSS3Endpoint, 0, len(wire))
	for _, w := range wire {
		out = append(out, w.endpoint())
	}
	return out, digest, nil
}

// GetS3Endpoint reads one endpoint, its keys left out, and the digest of s3.cfg.
func (c *PBSClient) GetS3Endpoint(ctx context.Context, id string) (*PBSS3Endpoint, string, error) {
	if err := validatePathSegment("endpoint id", id); err != nil {
		return nil, "", err
	}
	var wire pbsS3EndpointWire
	digest, err := c.doWithDigest(ctx, "/config/s3/"+url.PathEscape(id), &wire)
	if err != nil {
		return nil, "", fmt.Errorf("get PBS S3 endpoint %s: %w", id, err)
	}
	endpoint := wire.endpoint()
	return &endpoint, digest, nil
}

// CreateS3Endpoint adds an endpoint: form holds id, endpoint, access-key,
// secret-key and what else is set. The keys are scrubbed from an error's text.
func (c *PBSClient) CreateS3Endpoint(ctx context.Context, form url.Values) error {
	if err := c.doPost(ctx, "/config/s3", form, nil); err != nil {
		return fmt.Errorf("create PBS S3 endpoint: %w", err)
	}
	return nil
}

// UpdateS3Endpoint changes an endpoint: form holds what is set, delete the
// properties to clear and the digest of s3.cfg the change was made from.
func (c *PBSClient) UpdateS3Endpoint(ctx context.Context, id string, form url.Values) error {
	if err := validatePathSegment("endpoint id", id); err != nil {
		return err
	}
	if err := c.doPut(ctx, "/config/s3/"+url.PathEscape(id), form, nil); err != nil {
		return fmt.Errorf("update PBS S3 endpoint %s: %w", id, err)
	}
	return nil
}

// DeleteS3Endpoint removes an endpoint; PBS refuses one a datastore still uses.
// digest, when set, is the digest of s3.cfg the caller read.
func (c *PBSClient) DeleteS3Endpoint(ctx context.Context, id, digest string) error {
	if err := validatePathSegment("endpoint id", id); err != nil {
		return err
	}
	path := "/config/s3/" + url.PathEscape(id)
	if digest != "" {
		path += "?" + url.Values{"digest": {digest}}.Encode()
	}
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete PBS S3 endpoint %s: %w", id, err)
	}
	return nil
}

// ListS3Buckets lists the buckets the endpoint's credentials reach (4.0.8).
func (c *PBSClient) ListS3Buckets(ctx context.Context, id string) ([]PBSS3Bucket, error) {
	if err := validatePathSegment("endpoint id", id); err != nil {
		return nil, err
	}
	var buckets []PBSS3Bucket
	if err := c.do(ctx, "/config/s3/"+url.PathEscape(id)+"/list-buckets", &buckets); err != nil {
		return nil, fmt.Errorf("list buckets of PBS S3 endpoint %s: %w", id, err)
	}
	return buckets, nil
}

// CheckS3Endpoint has PBS write, read and delete a test object in the bucket
// (PBS's check; Sys.Modify on /). storePrefix is the datastore name an S3
// datastore keeps its objects under, or "".
func (c *PBSClient) CheckS3Endpoint(ctx context.Context, id, bucket, storePrefix string) error {
	return c.s3Operation(ctx, id, "check", bucket, storePrefix)
}

// ResetS3Counters zeroes the request counters of an endpoint's bucket, or of the
// datastore within it when storePrefix is set (4.1.7).
func (c *PBSClient) ResetS3Counters(ctx context.Context, id, bucket, storePrefix string) error {
	return c.s3Operation(ctx, id, "reset-counters", bucket, storePrefix)
}

func (c *PBSClient) s3Operation(ctx context.Context, id, op, bucket, storePrefix string) error {
	if err := validatePathSegment("endpoint id", id); err != nil {
		return err
	}
	form := url.Values{"bucket": {bucket}}
	if storePrefix != "" {
		form.Set("store-prefix", storePrefix)
	}
	if err := c.doPut(ctx, "/admin/s3/"+url.PathEscape(id)+"/"+op, form, nil); err != nil {
		return fmt.Errorf("%s PBS S3 endpoint %s: %w", op, id, err)
	}
	return nil
}

// RefreshPBSS3Datastore has PBS refresh an S3 datastore's local cache from the
// bucket as a task and returns its UPID (admin/datastore.rs s3_refresh). The
// datastore is in maintenance ("S3 Refresh") while it runs.
func (c *PBSClient) RefreshPBSS3Datastore(ctx context.Context, store string) (string, error) {
	if err := validatePathSegment("datastore name", store); err != nil {
		return "", err
	}
	var upid optionalUPID
	if err := c.doPut(ctx, "/admin/datastore/"+url.PathEscape(store)+"/s3-refresh", nil, &upid); err != nil {
		return "", fmt.Errorf("refresh PBS S3 datastore %s: %w", store, err)
	}
	return string(upid), nil
}

// GetDatastoreS3Status reads the datastore's backend type and S3 counters. A
// PBS before 4.1.7 answers none, which is a nil S3Statistics.
func (c *PBSClient) GetDatastoreS3Status(ctx context.Context, store string) (*PBSDatastoreS3Status, error) {
	if err := validatePathSegment("datastore name", store); err != nil {
		return nil, err
	}
	var status PBSDatastoreS3Status
	if err := c.do(ctx, "/admin/datastore/"+url.PathEscape(store)+"/status", &status); err != nil {
		return nil, fmt.Errorf("get S3 statistics of PBS datastore %s: %w", store, err)
	}
	return &status, nil
}
