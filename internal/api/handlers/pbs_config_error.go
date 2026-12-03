package handlers

import "github.com/gofiber/fiber/v3"

// pbsConfigChangedMessage answers a PBS config write refused for its digest.
const pbsConfigChangedMessage = "The PBS configuration changed since this opened. Reload and save again."

// mapPBSConfigError maps the error of a PBS config write that sent a digest. PBS
// refuses a stale one with detect_modified_configuration_file's bail
// (proxmox-backup pbs-config/src/lib.rs), "detected modified configuration -
// file changed by other user? Try again.", a 400 whose phrase is the one
// staleDigestPhrases holds for Proxmox VE: 409. Anything else is
// mapProxmoxError's, in PBS's own words.
func mapPBSConfigError(err error) error {
	return pbsClientRefusal(err, mapProxmoxDieError(fiber.StatusConflict, pbsConfigChangedMessage, staleDigestPhrases, err))
}
