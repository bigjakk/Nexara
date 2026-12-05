package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// pbsEncryptionKeyParam is a key's id, CRYPT_KEY_ID_SCHEMA: a PBS safe id of 3 to 32 characters.
var pbsEncryptionKeyParam = apischema.Property{
	Type: apischema.String, Pattern: pbsSafeIDPattern, MinLength: apischema.Ptr(3), MaxLength: apischema.Ptr(32),
	Typetext: "<key>", Description: "The key's id, fixed once it is made.",
}

// pbsEncryptionKeyNeed is the sentence every key route's Description ends with.
const pbsEncryptionKeyNeed = " Needs PBS 4.1.9 (501 before). PBS asks Nexara's token for Sys.Audit (reads) or " +
	"Sys.Modify (changes) on /system/encryption-keys and below."

// registerPBSEncryptionKeyEndpoints declares the sync encryption keys of a PBS
// server (its Configuration > Encryption Keys tab; tape keys are not covered).
// Every one gates through requirePBSHostPerm. A key is shown by the create's
// answer once and is never readable again.
func registerPBSEncryptionKeyEndpoints(reg *Registry, h *handlers.BackupHandler) {
	key := apischema.Properties{"key_id": pbsEncryptionKeyParam}
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/encryption-keys",
		Description: "List a PBS server's sync encryption keys the token may audit: id, kdf, created, modified, " +
			"fingerprint, hint and archived-at, never the key, each with the digest a change is sent with. " +
			"Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone." +
			pbsEncryptionKeyNeed,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{"include_archived": {
			Type: apischema.Boolean, Optional: true, Description: "List archived keys too. Omitted, only active ones.",
		}}),
		Handler: h.ListPBSEncryptionKeys,
	})
	create := withParams(key, apischema.Properties{"key": {
		Type: apischema.String, Optional: true, MaxLength: apischema.Ptr(4096), Typetext: "<key file>",
		Description: "An existing key file's text to take as the key. Omitted, PBS makes a new one. Write-only.",
	}})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/encryption-keys",
		Description: "Add a sync encryption key: made by PBS, or the key file sent as key. The answer is {id, key} " +
			"and is the only time the key is returned: it is never audited, logged or readable again. " +
			"Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone." +
			pbsEncryptionKeyNeed,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(create),
		Handler:     h.CreatePBSEncryptionKey,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/encryption-keys/:key_id",
		Description: "Archive a key (it no longer encrypts new content) or restore it. The key is read first and " +
			"PBS is sent the toggle only when its state differs, so a repeat changes nothing. PBS refuses " +
			"archiving a sync job's active key (409, in PBS's words). Requires manage:pbs on the server's " +
			"cluster, or the instance-wide manage:pbs when it is standalone." + pbsEncryptionKeyNeed,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(withParams(key, apischema.Properties{
			"archived": {Type: apischema.Boolean, Description: "true to archive the key, false to restore it."},
			"digest":   pbsDigestParam,
		})),
		Handler: h.UpdatePBSEncryptionKey,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pbsBackupScope + "/encryption-keys/:key_id",
		Description: "Remove a key. What was encrypted with it can no longer be read, so it needs delete:backup " +
			"as well as delete:pbs on the server's cluster (or instance-wide when it is standalone). PBS " +
			"refuses a key a sync job uses (409, in PBS's words)." + pbsEncryptionKeyNeed,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(withParams(key, apischema.Properties{"digest": pbsDigestParam})),
		Handler:     h.DeletePBSEncryptionKey,
	})
}
