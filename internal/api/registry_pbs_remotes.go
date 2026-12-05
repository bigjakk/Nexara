package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// pbsRemoteNameParam is a new remote's id, REMOTE_ID_SCHEMA: a PBS safe id of 3 to 32 characters.
var pbsRemoteNameParam = apischema.Property{
	Type: apischema.String, Pattern: pbsSafeIDPattern, MinLength: apischema.Ptr(3), MaxLength: apischema.Ptr(32),
	Typetext: "<remote>", Description: "The remote's id, fixed once it is made.",
}

// pbsRemoteDeletableKeys are the properties an update may clear (remote.rs DeletableProperty).
var pbsRemoteDeletableKeys = []string{"comment", "fingerprint", "port", "use-node-proxy"}

// pbsRemoteSettingParams are the settings a create and an update both take, under PBS's names.
func pbsRemoteSettingParams() apischema.Properties {
	return apischema.Properties{
		"host": {
			Type: apischema.String, Optional: true, MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(253),
			Typetext: "<host>", Description: "The remote's DNS name or IP address, without a port or a scheme.",
		},
		"port": {
			Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(1.0), Maximum: apischema.Ptr(65535.0),
			Typetext: "<1-65535>", Description: "The port. A create without one uses 8007; a change without one leaves it as it is (delete clears it).",
		},
		"auth-id": {
			Type: apischema.String, Optional: true, MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(256),
			Typetext: "<auth-id>", Description: "The user or API token the server signs in to the remote as, such as alice@pbs or alice@pbs!token01.",
		},
		"password": {
			Type: apischema.String, Optional: true, MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(1024),
			Typetext: "<password>", Description: "The password or token secret. Write-only: never returned, logged or audited.",
		},
		"fingerprint": {
			Type: apischema.String, Optional: true, Pattern: pbsFingerprintPattern, Typetext: "<SHA256 fingerprint>",
			Description: "The remote certificate's SHA-256 fingerprint, needed for a self-signed certificate.",
		},
		"comment": pbsSingleLineCommentParam(),
		"use-node-proxy": {
			Type: apischema.Boolean, Optional: true,
			Description: "Use the server's HTTP proxy for the remote's connections (PBS 4.1.6).",
		},
	}
}

// pbsRemoteNeed is the sentence every remote write's Description ends with.
const pbsRemoteNeed = " PBS asks Nexara's token for Remote.Modify on /remote."

// registerPBSRemoteEndpoints declares the remote routes the list in registry_pbs_sync.go
// lacks (PBS's Configuration > Remotes tab): one read, and the writes, which gate through
// requirePBSHostPerm because remote.cfg holds a credential.
func registerPBSRemoteEndpoints(reg *Registry, h *handlers.BackupHandler) {
	remote := apischema.Properties{"remote": pbsRemoteParam}
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/remotes/:remote",
		Description: "Read one remote, without its password, with the save_token of remote.cfg the change is sent with. " +
			"Requires view:backup on the server's cluster, or the instance-wide view:backup when it is standalone; " +
			"PBS asks Nexara's token for Remote.Audit on the remote.",
		Group:       "Backup",
		Permissions: Permissions{Deferred: backupDeferredReason},
		Parameters:  pbsParams(remote),
		Handler:     h.GetPBSRemote,
	})

	create := pbsRemoteSettingParams()
	create["name"] = pbsRemoteNameParam
	for _, key := range []string{"host", "auth-id", "password"} {
		p := create[key]
		p.Optional = false
		create[key] = p
	}
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/remotes",
		Description: "Add a remote: name, host, auth-id and password, and what else is named. The password is " +
			"write-only and never audited. Requires manage:pbs on the server's cluster, or the instance-wide " +
			"manage:pbs when it is standalone." + pbsRemoteNeed,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(create),
		Handler:     h.CreatePBSRemote,
	})

	update := pbsRemoteSettingParams()
	update["remote"] = pbsRemoteParam
	update["save_token"] = pbsSaveTokenParam
	update["delete"] = apischema.Property{
		Type: apischema.Array, Optional: true, MaxLength: apischema.Ptr(len(pbsRemoteDeletableKeys)),
		Items:       &apischema.Property{Type: apischema.String, Enum: append([]string(nil), pbsRemoteDeletableKeys...)},
		Typetext:    "<setting>[,<setting>...]",
		Description: "Settings to clear. A setting cannot be set and cleared in one request.",
	}
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/remotes/:remote",
		Description: "Change a remote: only what is named is sent, delete clears settings, and a password left out " +
			"stays as it is. Setting or clearing host, port, fingerprint or use-node-proxy needs a new password " +
			"(400 otherwise, audited), since the stored one would go to the new address, and a new password needs " +
			"the save_token. Changing host, port or auth-id also needs delete:backup when a sync job on the remote " +
			"removes vanished groups, or cannot be told to not. A setting cannot be both " +
			"set and in delete. save_token, from the read, makes the change refuse a remote.cfg that changed since (409). " +
			"Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone." + pbsRemoteNeed,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(update),
		Handler:     h.UpdatePBSRemote,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pbsBackupScope + "/remotes/:remote",
		Description: "Remove a remote. PBS refuses one a sync job uses (409, in PBS's words). Requires delete:pbs " +
			"on the server's cluster, or the instance-wide delete:pbs when it is standalone." + pbsRemoteNeed,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(withParams(remote, apischema.Properties{"save_token": pbsSaveTokenParam})),
		Handler:     h.DeletePBSRemote,
	})
}
