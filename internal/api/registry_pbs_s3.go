package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// pbsS3IDParam is an S3 endpoint's id, S3_CLIENT_ID_SCHEMA: a PBS safe id of 3 to
// 32 characters. Anchored, so a dot segment is refused.
var pbsS3IDParam = apischema.Property{
	Type:        apischema.String,
	Pattern:     pbsSafeIDPattern,
	MinLength:   apischema.Ptr(3),
	MaxLength:   apischema.Ptr(32),
	Typetext:    "<endpoint>",
	Description: "PBS S3 endpoint id, as the endpoint list reports it.",
}

// pbsS3BucketParam is a bucket's name, S3_BUCKET_NAME_SCHEMA's regex (PBS also
// refuses a few reserved prefixes and suffixes itself).
var pbsS3BucketParam = apischema.Property{
	Type:        apischema.String,
	Pattern:     `^[a-z0-9]([a-z0-9\-]*[a-z0-9])?$`,
	MinLength:   apischema.Ptr(3),
	MaxLength:   apischema.Ptr(63),
	Typetext:    "<bucket>",
	Description: "The S3 bucket's name.",
}

// pbsS3StoreParam is the datastore name an S3 request counter is keyed by: PBS
// builds the counter's shared-memory file name from it, so it is a PBS safe id.
var pbsS3StoreParam = apischema.Property{
	Type: apischema.String, Optional: true, Pattern: pbsSafeIDPattern, MaxLength: apischema.Ptr(64),
	Typetext: "<datastore>", Description: "The datastore name, when only its objects or counters are meant.",
}

// pbsS3QuirkValues are ProviderQuirks' values (4.0.10; the second 4.1.6).
var pbsS3QuirkValues = []string{"skip-if-none-match-header", "delete-objects-via-delete-object"}

// pbsS3DeletableKeys are the properties an update may clear (s3.rs DeletableProperty).
var pbsS3DeletableKeys = []string{
	"port", "region", "fingerprint", "path-style", "rate-in", "burst-in", "rate-out", "burst-out",
	"limit-active-requests", "limit-passive-requests", "provider-quirks", "use-node-proxy",
}

// pbsS3SettingParams are the endpoint settings a create and an update both take,
// under PBS's names. PBS judges each against the server's own version.
func pbsS3SettingParams() apischema.Properties {
	rate := func(what string) apischema.Property {
		return optString(32, "<size>", what+" as a size per second, such as \"10 MiB\" (PBS 4.0.21).")
	}
	return apischema.Properties{
		"endpoint": optString(253, "<host>",
			"The S3 endpoint, an address or a name that may hold {{bucket}} and {{region}}, without a scheme."),
		"port": {
			Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(1.0), Maximum: apischema.Ptr(65535.0),
			Typetext: "<1-65535>", Description: "The port. Omitted, 443.",
		},
		"region": {
			Type: apischema.String, Optional: true, Pattern: `^[_a-z\d][-_a-z\d]+$`, MaxLength: apischema.Ptr(32),
			Typetext: "<region>", Description: "The region. Omitted, us-west-1.",
		},
		"fingerprint": {
			Type: apischema.String, Optional: true, Pattern: pbsFingerprintPattern, Typetext: "<SHA256 fingerprint>",
			Description: "The server certificate's SHA-256 fingerprint, needed for a self-signed certificate.",
		},
		"access-key": optString(1024, "<key>", "The access key. Write-only: PBS's answer to a read is never passed on."),
		"secret-key": optString(1024, "<key>", "The secret key. Write-only: never returned, logged or audited."),
		"path-style": {Type: apischema.Boolean, Optional: true, Description: "Address buckets by path, not as a subdomain."},
		"provider-quirks": {
			Type: apischema.Array, Optional: true, MaxLength: apischema.Ptr(len(pbsS3QuirkValues)),
			Items:       &apischema.Property{Type: apischema.String, Enum: pbsS3QuirkValues},
			Typetext:    "<quirk>[,<quirk>...]",
			Description: "Provider quirks: skip-if-none-match-header (PBS 4.0.10), delete-objects-via-delete-object (4.1.6).",
		},
		"rate-in":   rate("Download rate limit"),
		"burst-in":  rate("Download burst"),
		"rate-out":  rate("Upload rate limit"),
		"burst-out": rate("Upload burst"),
		"limit-active-requests": {
			Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(1.0), Typetext: "<requests/s>",
			Description: "Combined limit of PUT, POST and DELETE requests per second (PBS 4.2.4).",
		},
		"limit-passive-requests": {
			Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(1.0), Typetext: "<requests/s>",
			Description: "Combined limit of GET and HEAD requests per second (PBS 4.2.4).",
		},
		"use-node-proxy": {
			Type: apischema.Boolean, Optional: true,
			Description: "Use the server's HTTP proxy for the endpoint's connections (PBS 4.2.4).",
		},
	}
}

// pbsS3Need is the sentence every S3 endpoint route's Description ends with.
const pbsS3Need = " PBS asks Nexara's token for Sys.Audit (reads) or Sys.Modify (changes) on /system/s3-endpoint " +
	"and below (per endpoint from PBS 4.0.9)."

// registerPBSS3Endpoints declares the S3 endpoint routes of a PBS server (PBS
// 4.0.4): its Configuration > S3 Endpoints tab. Every one gates through
// requirePBSHostPerm (resource pbs); the keys are write-only everywhere.
func registerPBSS3Endpoints(reg *Registry, h *handlers.BackupHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/s3-endpoints",
		Description: "List a PBS server's S3 endpoints, in PBS's names with the keys left out (access_key_set and " +
			"secret_key_set say they exist), each with the save_token of s3.cfg the change is sent with. " +
			"Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone." + pbsS3Need,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.ListPBSS3Endpoints,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/s3-endpoints/:endpoint_id",
		Description: "Read one S3 endpoint, its keys left out, with the save_token of s3.cfg. Requires view:pbs on " +
			"the server's cluster, or the instance-wide view:pbs when it is standalone." + pbsS3Need,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(apischema.Properties{"endpoint_id": pbsS3IDParam}),
		Handler:     h.GetPBSS3Endpoint,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/s3-endpoints/:endpoint_id/buckets",
		Description: "List the buckets an S3 endpoint's credentials reach (PBS 4.0.8): PBS asks the object store; one it cannot connect to answers 502, in one fixed sentence. " +
			"Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone. PBS asks " +
			"Nexara's token for Sys.Audit on /.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(apischema.Properties{"endpoint_id": pbsS3IDParam}),
		Handler:     h.ListPBSS3Buckets,
	})

	createParams := pbsS3SettingParams()
	createParams["endpoint_id"] = pbsS3IDParam
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/s3-endpoints",
		Description: "Add an S3 endpoint to a PBS server: id, endpoint, access-key and secret-key, and what else is " +
			"named. The keys are write-only and never audited. Requires manage:pbs on the server's cluster, or the " +
			"instance-wide manage:pbs when it is standalone." + pbsS3Need,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(requireS3Keys(createParams)),
		Handler:     h.CreatePBSS3Endpoint,
	})
	updateParams := pbsS3SettingParams()
	updateParams["endpoint_id"] = pbsS3IDParam
	updateParams["save_token"] = pbsSaveTokenParam
	updateParams["delete"] = apischema.Property{
		Type: apischema.Array, Optional: true, MaxLength: apischema.Ptr(len(pbsS3DeletableKeys)),
		Items:       &apischema.Property{Type: apischema.String, Enum: append([]string(nil), pbsS3DeletableKeys...)},
		Typetext:    "<setting>[,<setting>...]",
		Description: "Settings to clear. A setting cannot be set and cleared in one request.",
	}
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/s3-endpoints/:endpoint_id",
		Description: "Change an S3 endpoint: only what is named is sent, delete clears settings, and a key left out " +
			"stays as it is. Changing or clearing endpoint, port, region, path-style, fingerprint or use-node-proxy " +
			"needs a new access-key and secret-key together (400 otherwise, audited), since the stored keys would go to the new address, " +
			"and delete:backup as well, since it points the datastores on the endpoint at another store; " +
			"a setting cannot be both set and in delete. save_token, from the read, makes the change refuse an s3.cfg that changed since (409). " +
			"Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone." + pbsS3Need,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(updateParams),
		Handler:     h.UpdatePBSS3Endpoint,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pbsBackupScope + "/s3-endpoints/:endpoint_id",
		Description: "Remove an S3 endpoint. PBS refuses one a datastore uses (409, in PBS's words). Requires " +
			"delete:pbs on the server's cluster, or the instance-wide delete:pbs when it is standalone." + pbsS3Need,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"endpoint_id": pbsS3IDParam,
			"save_token":  pbsSaveTokenParam,
		}),
		Handler: h.DeletePBSS3Endpoint,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/s3-endpoints/:endpoint_id/check",
		Description: "Have PBS write, read and delete a test object in a bucket through the endpoint (PBS's own " +
			"interface never calls it); store-prefix is the datastore name its objects sit under. Requires " +
			"manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. PBS asks " +
			"Nexara's token for Sys.Modify on /.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"endpoint_id":  pbsS3IDParam,
			"bucket":       pbsS3BucketParam,
			"store-prefix": pbsS3StoreParam,
		}),
		Handler: h.CheckPBSS3Endpoint,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/s3-endpoints/:endpoint_id/reset-counters",
		Description: "Zero the request counters of an endpoint's bucket, or of one datastore within it with store " +
			"(PBS 4.1.7; PBS's own interface never calls it). Requires manage:pbs on the server's cluster, or the " +
			"instance-wide manage:pbs when it is standalone. PBS asks Nexara's token for Sys.Modify on /.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"endpoint_id": pbsS3IDParam,
			"bucket":      pbsS3BucketParam,
			"store":       pbsS3StoreParam,
		}),
		Handler: h.ResetPBSS3Counters,
	})
}

// requireS3Keys makes endpoint, access-key and secret-key required, as PBS's create does.
func requireS3Keys(props apischema.Properties) apischema.Properties {
	for _, key := range []string{"endpoint", "access-key", "secret-key"} {
		p := props[key]
		p.Optional = false
		p.MinLength = apischema.Ptr(1)
		props[key] = p
	}
	return props
}
