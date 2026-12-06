package handlers

import (
	"crypto/hmac"
	"encoding/base64"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/crypto"
)

// The save token of a cluster-wide Proxmox config file that holds secrets. It is
// nodeConfigToken's design (node_config_token.go) for a file that is not a node's:
// Proxmox's digest of such a file is the unsalted SHA1 of content that includes the
// credentials, so a read hands out an HMAC of it under Nexara's key, never the digest.
// The token is bound to the cluster, the file and the object it was read for.

// pveConfigTokenPurpose names the use and the version of the token's subkey; a
// change to the encoding is a new purpose.
const pveConfigTokenPurpose = "nexara pve-config cas token v1"

// pveConfigChangedMessage is what a save is told when the file is not what it was
// read as.
const pveConfigChangedMessage = "The configuration changed since it was read — reload and try again."

// The files a token can be minted for.
const (
	pveCfgACMEPlugins = "acme/plugins.cfg"
	// pveCfgDomains is the realm file, which holds OpenID client keys and Yubico API keys.
	pveCfgDomains = "domains.cfg"
)

// pveConfigTokenMessage is what the tag covers: the cluster, then the file, the
// object and the digest, each led by its length so two different tuples never give
// one encoding.
func pveConfigTokenMessage(clusterID uuid.UUID, file, id, digest string) ([]byte, error) {
	msg := make([]byte, 0, len(clusterID)+12+len(file)+len(id)+len(digest))
	msg = append(msg, clusterID[:]...)
	var err error
	for _, field := range []string{file, id, digest} {
		if msg, err = appendFieldLength(msg, len(field)); err != nil {
			return nil, err
		}
		msg = append(msg, field...)
	}
	return msg, nil
}

// pveConfigToken is the token for the file as it is now; "" for a digest-less file,
// which has nothing to be based on.
func pveConfigToken(encryptionKey string, clusterID uuid.UUID, file, id, digest string) (string, error) {
	if digest == "" {
		return "", nil
	}
	msg, err := pveConfigTokenMessage(clusterID, file, id, digest)
	if err != nil {
		return "", err
	}
	tag, err := crypto.Tag(encryptionKey, pveConfigTokenPurpose, msg)
	if err != nil {
		return "", err
	}
	return nodeConfigTokenPrefix + base64.RawURLEncoding.EncodeToString(tag), nil
}

// pveConfigTokenMatches reports whether token is the token for this cluster, file,
// object and digest, in constant time. A wrong or foreign token is simply "no".
func pveConfigTokenMatches(encryptionKey string, clusterID uuid.UUID, file, id, digest, token string) (bool, error) {
	want, err := pveConfigToken(encryptionKey, clusterID, file, id, digest)
	if err != nil {
		return false, err
	}
	if want == "" {
		return false, nil
	}
	return hmac.Equal([]byte(token), []byte(want)), nil
}

// readPVEConfigToken is the token a read returns in `digest`.
func readPVEConfigToken(encryptionKey string, clusterID uuid.UUID, file, id, digest string) (string, error) {
	token, err := pveConfigToken(encryptionKey, clusterID, file, id, digest)
	if err != nil {
		return "", fiber.NewError(fiber.StatusInternalServerError, "Failed to build the save token")
	}
	return token, nil
}

// pveConfigSaveDigest decides the digest a save sends, from the read the save was
// checked against (readDigest, the file as it is NOW). With a token it must be the
// token of that read, else 409; either way the returned digest is the read's, so
// Proxmox refuses the write if the file moved after the check (a gate that read the
// stored credential is only true of that read). No token is an unconditional save,
// but still pinned to its own read.
func pveConfigSaveDigest(encryptionKey string, clusterID uuid.UUID, file, id, readDigest, token string) (string, error) {
	if token != "" {
		ok, err := pveConfigTokenMatches(encryptionKey, clusterID, file, id, readDigest, token)
		if err != nil {
			return "", fiber.NewError(fiber.StatusInternalServerError, "Failed to check the save token")
		}
		if !ok {
			return "", fiber.NewError(fiber.StatusConflict, pveConfigChangedMessage)
		}
	}
	return readDigest, nil
}
