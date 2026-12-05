package handlers

import (
	"context"
	"crypto/hmac"
	"encoding/base64"
	"net/url"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/crypto"
)

// The save token for PBS config files that hold a secret (node.cfg, domains.cfg,
// the ACME plugin file, metricserver.cfg, s3.cfg, remote.cfg). It is node_config_token.go's
// construction for PBS: a read hands out an HMAC of the file's SHA-256 digest
// under a key only Nexara has, never the digest itself, because a digest of a
// file with secrets in it can be tested against guesses offline. The save sends
// the token back; Nexara re-reads the file's current digest, mints the token for
// it, compares, and sends PBS the fresh raw digest so PBS's own check still
// covers the window between that read and the write.

// pbsConfigTokenPurpose is the token's own purpose, so a node-config token never
// verifies as a PBS one.
const pbsConfigTokenPurpose = "nexara pbs-config cas token v1"

// The files a token can be minted for. The file is in the MAC: a token minted
// for one never passes for another.
const (
	pbsCfgNode        = "node.cfg"
	pbsCfgDomains     = "domains.cfg"
	pbsCfgACMEPlugins = "acme/plugins.cfg"
	pbsCfgMetrics     = "metricserver.cfg"
	pbsCfgS3          = "s3.cfg"
	pbsCfgRemote      = "remote.cfg"
)

// pbsConfigTokenMessage is what the tag is computed over: the server (a fixed 16
// bytes), then the file and the digest, each led by its length.
func pbsConfigTokenMessage(pbsID uuid.UUID, file, digest string) ([]byte, error) {
	msg := make([]byte, 0, len(pbsID)+8+len(file)+len(digest))
	msg = append(msg, pbsID[:]...)
	var err error
	if msg, err = appendFieldLength(msg, len(file)); err != nil {
		return nil, err
	}
	msg = append(msg, file...)
	if msg, err = appendFieldLength(msg, len(digest)); err != nil {
		return nil, err
	}
	return append(msg, digest...), nil
}

// pbsConfigToken is the token for a PBS config file as it is now, or "" for a
// file that answered no digest.
func pbsConfigToken(encryptionKey string, pbsID uuid.UUID, file, digest string) (string, error) {
	if digest == "" {
		return "", nil
	}
	msg, err := pbsConfigTokenMessage(pbsID, file, digest)
	if err != nil {
		return "", err
	}
	tag, err := crypto.Tag(encryptionKey, pbsConfigTokenPurpose, msg)
	if err != nil {
		return "", err
	}
	return nodeConfigTokenPrefix + base64.RawURLEncoding.EncodeToString(tag), nil
}

// pbsConfigTokenMatches reports whether token is the token for this server, file
// and digest, comparing in constant time. Anything else is simply false.
func pbsConfigTokenMatches(encryptionKey string, pbsID uuid.UUID, file, digest, token string) (bool, error) {
	want, err := pbsConfigToken(encryptionKey, pbsID, file, digest)
	if err != nil {
		return false, err
	}
	if want == "" {
		return false, nil
	}
	return hmac.Equal([]byte(token), []byte(want)), nil
}

// pbsConfigSaveDigest turns a save's token into the digest PBS is to compare.
// No token: "" (the save is unconditional, as an API caller's may be). A token:
// the file's digest is read now through readDigest, and when the token matches
// that is returned for the caller to send on. A mismatch is 409; a failed read is
// mapProxmoxError's.
func pbsConfigSaveDigest(ctx context.Context, encryptionKey string, pbsID uuid.UUID, file, token string, //nolint:unparam // callers arrive with CR1, CS1, CC4, CM1, CB1
	readDigest func(context.Context) (string, error)) (string, error) {
	if token == "" {
		return "", nil
	}
	fresh, err := readDigest(ctx)
	if err != nil {
		return "", mapProxmoxError(err)
	}
	ok, err := pbsConfigTokenMatches(encryptionKey, pbsID, file, fresh, token)
	if err != nil {
		return "", fiber.NewError(fiber.StatusInternalServerError, "Failed to check the save token")
	}
	if !ok {
		return "", fiber.NewError(fiber.StatusConflict, pbsConfigChangedMessage)
	}
	return fresh, nil
}

// readPBSConfigToken is the token a read answers in place of PBS's digest. A
// failure is the server's (the encryption key).
func readPBSConfigToken(encryptionKey string, pbsID uuid.UUID, file, digest string) (string, error) { //nolint:unused // callers arrive with CR1, CS1, CC4, CM1, CB1
	token, err := pbsConfigToken(encryptionKey, pbsID, file, digest)
	if err != nil {
		return "", fiber.NewError(fiber.StatusInternalServerError, "Failed to build the save token")
	}
	return token, nil
}

// pbsDeleteList adds an update's delete list to its form, refusing a setting that
// is both set and cleared.
func pbsDeleteList(p *apischema.Params, form url.Values) error {
	for _, key := range p.Strings("delete") {
		if form.Has(key) {
			return fiber.NewError(fiber.StatusBadRequest, key+" cannot be set and deleted in one request")
		}
		form.Add("delete", key)
	}
	return nil
}
