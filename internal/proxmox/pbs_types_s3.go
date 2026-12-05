package proxmox

// PBSS3Endpoint is an S3 endpoint of PBS's s3.cfg (proxmox-s3-client
// S3ClientConfigWithoutSecret) as Nexara serves it: PBS's names, the keys left
// out. PBS answers the access key in the clear and never the secret key; both
// are write-only here, and the two booleans say whether one is set.
type PBSS3Endpoint struct {
	ID          string `json:"id"`
	Endpoint    string `json:"endpoint"`
	Port        *int   `json:"port,omitempty"`
	Region      string `json:"region,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	PathStyle   *bool  `json:"path-style,omitempty"`
	// ProviderQuirks are skip-if-none-match-header and
	// delete-objects-via-delete-object (4.0.10).
	ProviderQuirks []string `json:"provider-quirks,omitempty"`
	// Rate and burst are HumanByte strings such as "10 MiB" (4.0.21).
	RateIn               string `json:"rate-in,omitempty"`
	BurstIn              string `json:"burst-in,omitempty"`
	RateOut              string `json:"rate-out,omitempty"`
	BurstOut             string `json:"burst-out,omitempty"`
	LimitActiveRequests  *int64 `json:"limit-active-requests,omitempty"`
	LimitPassiveRequests *int64 `json:"limit-passive-requests,omitempty"`
	UseNodeProxy         *bool  `json:"use-node-proxy,omitempty"`
	// PutRateLimit is deprecated for limit-active-requests.
	PutRateLimit *int64 `json:"put-rate-limit,omitempty"`
	AccessKeySet bool   `json:"access-key-set"`
	SecretKeySet bool   `json:"secret-key-set"`
}

// pbsS3EndpointWire is the endpoint as PBS sends it, the access key included.
// It never leaves this package.
type pbsS3EndpointWire struct {
	ID                   string     `json:"id"`
	Endpoint             string     `json:"endpoint"`
	Port                 *int       `json:"port"`
	Region               string     `json:"region"`
	Fingerprint          string     `json:"fingerprint"`
	AccessKey            string     `json:"access-key"`
	PathStyle            *FlexBool  `json:"path-style"`
	ProviderQuirks       []string   `json:"provider-quirks"`
	RateIn               FlexString `json:"rate-in"`
	BurstIn              FlexString `json:"burst-in"`
	RateOut              FlexString `json:"rate-out"`
	BurstOut             FlexString `json:"burst-out"`
	LimitActiveRequests  *int64     `json:"limit-active-requests"`
	LimitPassiveRequests *int64     `json:"limit-passive-requests"`
	UseNodeProxy         *FlexBool  `json:"use-node-proxy"`
	PutRateLimit         *int64     `json:"put-rate-limit"`
}

// endpoint drops the access key, leaving only that it is set. The secret key is
// never sent to a reader; PBS requires one, so it is always set.
func (w pbsS3EndpointWire) endpoint() PBSS3Endpoint {
	e := PBSS3Endpoint{
		ID: w.ID, Endpoint: w.Endpoint, Port: w.Port, Region: w.Region, Fingerprint: w.Fingerprint,
		ProviderQuirks: w.ProviderQuirks,
		RateIn:         w.RateIn.String(), BurstIn: w.BurstIn.String(),
		RateOut: w.RateOut.String(), BurstOut: w.BurstOut.String(),
		LimitActiveRequests: w.LimitActiveRequests, LimitPassiveRequests: w.LimitPassiveRequests,
		PutRateLimit: w.PutRateLimit,
		AccessKeySet: w.AccessKey != "", SecretKeySet: true,
	}
	if w.PathStyle != nil {
		v := bool(*w.PathStyle)
		e.PathStyle = &v
	}
	if w.UseNodeProxy != nil {
		v := bool(*w.UseNodeProxy)
		e.UseNodeProxy = &v
	}
	return e
}

// PBSS3Bucket is one bucket an endpoint's credentials can list.
type PBSS3Bucket struct {
	Name string `json:"name"`
}

// PBSS3Statistics is an S3 datastore's request and traffic counters since they
// were last reset (pbs-api-types S3Statistics, PBS 4.1.7).
type PBSS3Statistics struct {
	Downloaded int64 `json:"downloaded"`
	Uploaded   int64 `json:"uploaded"`
	Get        int64 `json:"get"`
	Post       int64 `json:"post"`
	Put        int64 `json:"put"`
	Head       int64 `json:"head"`
	Delete     int64 `json:"delete"`
}

// PBSDatastoreS3Status is what GET /admin/datastore/{store}/status says of the
// datastore's backend: its type and, for an S3 one from PBS 4.1.7, the counters.
// The sizes PBS answers beside them are not passed on: the datastore list has them.
type PBSDatastoreS3Status struct {
	BackendType  string           `json:"backend-type"`
	S3Statistics *PBSS3Statistics `json:"s3-statistics"`
}
