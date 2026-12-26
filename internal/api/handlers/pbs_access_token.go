package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The API tokens of a PBS server's users. A token's secret is PBS's to show
// once: it is in the answer of the create or the regenerate that made it
// (Cache-Control: no-store), and nowhere else. Nothing stores it but Nexara's
// own rotated secret, encrypted as a server's token always is, and nothing logs
// or audits it (proxmox.PBSTokenSecret prints without it; an audit row names
// the token id only).

// SetTxPool gives the handler the pool the transactions of Rotate begin on.
func (h *BackupHandler) SetTxPool(pool txOptionsBeginner) { h.pool = pool }

// pbsTokenOwnRegenerateRefusal is the 409 of a regenerate of the token Nexara
// uses: PBS would stop honouring the stored secret, and only Rotate stores the new one.
func pbsTokenOwnRegenerateRefusal(force bool, ownTokenID, userid, name string) error {
	if force {
		return nil
	}
	if _, conflict := selfCredentialSubject(ownTokenID, userid, name); !conflict {
		return nil
	}
	return credentialGuardRefusal("This is the token Nexara uses to reach this PBS server: use Rotate, which " +
		"stores the new secret. Retry with force=true to regenerate it without storing it.")
}

// pbsTokenPathParams reads the user and the token name of a token route.
func pbsTokenPathParams(p *apischema.Params) (userid, name string, err error) {
	if userid, err = accessParam(p.String("userid"), "userid"); err != nil {
		return "", "", err
	}
	name, err = accessParam(p.String("token_name"), "token_name")
	return userid, name, err
}

// ListPBSTokens handles GET /api/v1/pbs-servers/:pbs_id/access/users/:userid/token.
func (h *BackupHandler) ListPBSTokens(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return err
	}
	userid, err := accessParam(p.String("userid"), "userid")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	tokens, err := client.ListTokens(c.Context(), userid)
	if err != nil {
		return mapPBSHostError(err, "users")
	}
	return RespondItems(c, tokens)
}

// GetPBSToken handles GET /api/v1/pbs-servers/:pbs_id/access/users/:userid/token/:token_name.
func (h *BackupHandler) GetPBSToken(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return err
	}
	userid, name, err := pbsTokenPathParams(p)
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	token, _, err := client.GetToken(c.Context(), userid, name)
	if err != nil {
		return mapPBSHostError(err, "users")
	}
	return c.JSON(token)
}

// pbsTokenForm is the form a token create or change sends PBS: each property
// the caller named, an enable flag as true or false, and the digest.
func pbsTokenForm(p *apischema.Params) url.Values {
	form := url.Values{}
	if v, ok := p.OptString("comment"); ok {
		form.Set("comment", v)
	}
	if on, ok := p.OptBool("enable"); ok {
		form.Set("enable", strconv.FormatBool(on))
	}
	if n, ok := p.OptInt("expire"); ok {
		form.Set("expire", strconv.FormatInt(n, 10))
	}
	if digest, ok := p.OptString("digest"); ok {
		form.Set("digest", digest)
	}
	return form
}

// pbsTokenSecretAnswer sends a secret PBS showed once: no cache keeps it.
func pbsTokenSecretAnswer(c fiber.Ctx, status string, secret *proxmox.PBSTokenSecret) error {
	c.Set("Cache-Control", "no-store")
	return c.JSON(fiber.Map{"status": status, "tokenid": secret.TokenID, "secret": secret.Value})
}

// CreatePBSToken handles POST /api/v1/pbs-servers/:pbs_id/access/users/:userid/token/:token_name.
func (h *BackupHandler) CreatePBSToken(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	if err := h.pbsAccessWriteScope(c, scope); err != nil {
		return err
	}
	userid, name, err := pbsTokenPathParams(p)
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	// PBS makes a token for a user it does not have (its generate_token checks nothing): ask first.
	if _, _, err := client.GetUser(c.Context(), userid); err != nil {
		return pbsUserReadError(err)
	}
	form := pbsTokenForm(p)
	secret, err := client.CreateToken(c.Context(), userid, name, form)
	if err != nil {
		return mapPBSWriteError(err, "users-act")
	}
	tokenID := userid + "!" + name
	h.auditPBS(c, scope, pbsID, "", "pbs_token_created", map[string]any{
		"resource_name": tokenID, "tokenid": tokenID, "fields": pbsFormFields(form),
	})
	return pbsTokenSecretAnswer(c, "created", secret)
}

// UpdatePBSToken handles PUT /api/v1/pbs-servers/:pbs_id/access/users/:userid/token/:token_name.
func (h *BackupHandler) UpdatePBSToken(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	if err := h.pbsAccessWriteScope(c, scope); err != nil {
		return err
	}
	userid, name, err := pbsTokenPathParams(p)
	if err != nil {
		return err
	}
	form := pbsTokenForm(p)
	for _, key := range p.Strings("delete") {
		form.Add("delete", key)
	}
	regenerate, _ := p.OptBool("regenerate")
	if regenerate {
		form.Set("regenerate", "true")
	}
	force := p.Bool("force")
	own, err := h.pbsOwnTokenID(c, pbsID)
	if err != nil {
		return err
	}
	switch {
	case regenerate:
		err = pbsTokenOwnRegenerateRefusal(force, own, userid, name)
	case form.Get("enable") == "false" || form.Get("expire") != "" && form.Get("expire") != "0":
		err = pbsSelfCredentialRefusal(force, own, userid, name)
	}
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	secret, err := client.UpdateToken(c.Context(), userid, name, form)
	if err != nil {
		return mapPBSWriteError(err, "users-act")
	}
	tokenID := userid + "!" + name
	action := "pbs_token_updated"
	if regenerate {
		action = "pbs_token_regenerated"
	}
	h.auditPBS(c, scope, pbsID, "", action, map[string]any{
		"resource_name": tokenID, "tokenid": tokenID, "fields": pbsFormFields(form),
	})
	if secret != nil {
		return pbsTokenSecretAnswer(c, "regenerated", secret)
	}
	return c.JSON(fiber.Map{"status": "updated"})
}

// DeletePBSToken handles DELETE /api/v1/pbs-servers/:pbs_id/access/users/:userid/token/:token_name.
func (h *BackupHandler) DeletePBSToken(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "delete")
	if err != nil {
		return err
	}
	if err := h.pbsAccessWriteScope(c, scope); err != nil {
		return err
	}
	userid, name, err := pbsTokenPathParams(p)
	if err != nil {
		return err
	}
	own, err := h.pbsOwnTokenID(c, pbsID)
	if err != nil {
		return err
	}
	if err := pbsSelfCredentialRefusal(p.Bool("force"), own, userid, name); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	digest, _ := p.OptString("digest")
	if err := client.DeleteToken(c.Context(), userid, name, digest); err != nil {
		return mapPBSWriteError(err, "users-act")
	}
	tokenID := userid + "!" + name
	h.auditPBS(c, scope, pbsID, "", "pbs_token_deleted", map[string]any{"resource_name": tokenID, "tokenid": tokenID})
	return c.JSON(fiber.Map{"status": "deleted"})
}

// pbsRotateTimeout bounds the whole of a rotation: PBS's regenerate and the
// store, while the server's row is held.
const pbsRotateTimeout = 45 * time.Second

// pbsRotateBreak says the token was regenerated on PBS and Nexara could not
// keep the new secret: the stored one no longer works, and the new one is not
// shown (Edit server takes a fresh token).
const pbsRotateBreak = "PBS regenerated the token, but Nexara could not store the new secret, and it is not shown " +
	"here. Nexara cannot reach this server until it is given a new token. Generate one in PBS and enter it with " +
	"Edit server."

// RotatePBSToken handles POST /api/v1/pbs-servers/:pbs_id/rotate-token: PBS
// regenerates the token Nexara uses on this server, and Nexara stores the new
// secret, in one transaction that holds the server's row (FOR UPDATE), so an
// Edit server cannot change the token or the address between the two. The
// stored pairing (token_cluster_api_url) is kept. Every query runs on the
// transaction's own connection: the PBS client is built from the locked row,
// not through the cache, which would take a second connection while this holds
// one. The answer never carries the secret.
func (h *BackupHandler) RotatePBSToken(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	if err := h.pbsAccessWriteScope(c, scope); err != nil {
		return err
	}
	if h.pool == nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to rotate the token")
	}
	ctx, cancel := context.WithTimeout(c.Context(), pbsRotateTimeout)
	defer cancel()

	tx, err := h.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return InternalError(err, "Failed to rotate the token")
	}
	defer releaseTx(tx, "PBS token rotation")()
	q := h.queries.WithTx(tx)

	row, err := q.LockPBSServerForUpdate(ctx, pbsID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fiber.NewError(fiber.StatusNotFound, "PBS server not found")
		}
		return InternalError(err, "Failed to get PBS server")
	}
	userid, name, ok := splitFullTokenID(row.TokenID)
	if !ok {
		return fiber.NewError(fiber.StatusConflict, "Nexara's token for this server is not a PBS API token id, so there is nothing to rotate")
	}
	current, err := crypto.Decrypt(row.TokenSecretEncrypted, h.encryptionKey)
	if err != nil {
		return InternalError(err, "Failed to decrypt PBS credentials")
	}
	client, err := proxmox.NewPBSClient(proxmox.ClientConfig{
		BaseURL: row.ApiUrl, TokenID: row.TokenID, TokenSecret: current,
		TLSFingerprint: row.TlsFingerprint, Timeout: 30 * time.Second,
	})
	if err != nil {
		return InternalError(err, "Failed to create PBS client")
	}

	secret, err := client.UpdateToken(ctx, userid, name, url.Values{"regenerate": {"true"}})
	if err != nil {
		return mapPBSWriteError(err, "users-act")
	}
	if secret == nil {
		return fiber.NewError(fiber.StatusBadGateway, "PBS did not answer a new secret, so the token is unchanged")
	}

	storeErr := h.storeRotatedSecret(ctx, q, tx, row, secret.Value)
	h.auditPBS(c, scope, pbsID, "", "pbs_token_rotated", map[string]any{
		"resource_name": row.TokenID, "tokenid": row.TokenID, "stored": storeErr == nil,
	})
	if storeErr != nil {
		return InternalError(storeErr, pbsRotateBreak)
	}
	if cache := proxmoxCacheFromCtx(c); cache != nil {
		cache.PublishInvalidation(c.Context(), proxmox.CacheKindPBS, pbsID)
	}
	return c.JSON(fiber.Map{"status": "rotated", "tokenid": row.TokenID})
}

// storeRotatedSecret writes the new secret on the transaction that holds the
// row and commits; it answers nil when the row now holds it. Whenever it fails it
// first ends the transaction, so the connection that holds the row is back in
// the pool before anything else takes one (the audit row, the read-back). A
// commit that failed may still have landed (a lost reply), so the row is read
// back on a fresh connection and compared before the secret is called lost.
func (h *BackupHandler) storeRotatedSecret(ctx context.Context, q *db.Queries, tx pgx.Tx, row db.PbsServer, secret string) error {
	endTx := releaseTx(tx, "PBS token rotation")
	encrypted, err := crypto.Encrypt(secret, h.encryptionKey)
	if err != nil {
		endTx()
		return fmt.Errorf("new secret not encrypted: %w", err)
	}
	if _, err = q.UpdatePBSServerTokenSecret(ctx, db.UpdatePBSServerTokenSecretParams{
		ID: row.ID, TokenID: row.TokenID, ApiUrl: row.ApiUrl, TokenSecretEncrypted: encrypted,
	}); err != nil {
		endTx()
		return fmt.Errorf("new secret not stored: %w", err)
	}
	if err = tx.Commit(ctx); err == nil {
		return nil
	}
	endTx()
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	now, readErr := h.queries.GetPBSServer(readCtx, row.ID)
	if readErr != nil {
		return fmt.Errorf("new secret not committed: %w", errors.Join(err, readErr))
	}
	held, decErr := crypto.Decrypt(now.TokenSecretEncrypted, h.encryptionKey)
	if decErr != nil || held != secret {
		return fmt.Errorf("new secret not committed: %w", errors.Join(err, decErr))
	}
	return nil
}
