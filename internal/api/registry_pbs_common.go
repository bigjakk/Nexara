package api

import "github.com/bigjakk/nexara/internal/api/apischema"

// The vocabulary the PBS area registrars share (registry_pbs_content.go,
// registry_pbs_sync.go, registry_pbs_jobs.go, registry_pbs_datastore.go),
// beside registry_backup.go's pbsParams, pbsDatastoreParam and pbsJobIDParam.
// Each is PBS's own schema as its API viewer publishes it (pbs-api-types), so
// nothing PBS accepts is refused here.

// pbsNamespaceParam is a PBS backup namespace, pbs-api-types'
// BACKUP_NAMESPACE_SCHEMA: its levels joined by "/", the empty string being the
// root. Optional, since an omitted namespace is the root too and is sent to PBS
// as nothing (proxmox.setNS). source is where it arrives: SourceBody on a
// DELETE, for which ResolveSource would infer the query string.
func pbsNamespaceParam(source apischema.Source) apischema.Property {
	return apischema.Property{
		Type:        apischema.String,
		Source:      source,
		Optional:    true,
		Pattern:     apischema.Rule("pbs-backup-ns"),
		MaxLength:   apischema.Ptr(256),
		Typetext:    "<namespace>",
		Description: "PBS namespace, its levels joined by \"/\". Empty or omitted is the root namespace.",
	}
}

// pbsMaxDepthParam is how many namespace levels below a namespace a PBS call
// reaches, NS_MAX_DEPTH_SCHEMA's 0 to 7.
var pbsMaxDepthParam = apischema.Property{
	Type:        apischema.Integer,
	Optional:    true,
	Minimum:     apischema.Ptr(0.0),
	Maximum:     apischema.Ptr(7.0),
	Typetext:    "<0-7>",
	Description: "How many namespace levels below to include, 0 being the namespace alone. Omitted, every level.",
}

// pbsDigestParam is the digest a PBS config read answers beside its data, sent
// back with the write it opened: PROXMOX_CONFIG_DIGEST_SCHEMA, a SHA-256 in
// lowercase hex. PBS refuses a write whose digest is stale, which
// handlers.mapPBSConfigError answers 409.
var pbsDigestParam = apischema.Property{
	Type:     apischema.String,
	Optional: true,
	Pattern:  `^[a-f0-9]{64}$`,
	Typetext: "<digest>",
	Description: "The digest the read answered. PBS refuses the change when its configuration has changed " +
		"since; omitted, the change is made whatever has changed.",
}

// pbsSingleLineCommentParam is PBS's SINGLE_LINE_COMMENT_SCHEMA: one line of up
// to 128 characters. The listing types (jobs, remotes, users) keep it; the
// datastore's own comment is multi-line (pbsDatastoreOptionParams).
func pbsSingleLineCommentParam() apischema.Property {
	return apischema.Property{
		Type: apischema.String, Optional: true, Typetext: "<string>",
		Pattern: `^[[:^cntrl:]]*$`, MaxLength: apischema.Ptr(128),
		Description: "One line of up to 128 characters. Empty clears it.",
	}
}

// pbsSaveTokenParam is what a PBS config read answers in place of the digest for
// a file that holds a secret (handlers.pbsConfigToken): an HMAC of the digest, sent
// back with the write it opened.
var pbsSaveTokenParam = apischema.Property{ //nolint:unused // routes arrive with CR1, CS1, CC4, CM1, CB1
	Type:        apischema.String,
	Optional:    true,
	MaxLength:   apischema.Ptr(128),
	Typetext:    "<token>",
	Description: "The save token the read answered. Omitted, the change is made whatever has changed.",
}

// pbsRemoteParam is a PBS remote's id as a PATH parameter, anchored for the
// reason pbsDatastoreParam is: PBS's remote ids are PROXMOX_SAFE_ID too.
var pbsRemoteParam = apischema.Property{
	Type:        apischema.String,
	Pattern:     pbsSafeIDPattern,
	MaxLength:   apischema.Ptr(64),
	Typetext:    "<remote>",
	Description: "PBS remote id, as the server's list of remotes reports it.",
}
