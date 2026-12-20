package handlers

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// Trusted devices keep their own sign-in budget (OWASP's device cookies). Every password
// sign-in that succeeds, local or directory and before any second factor, seals an entry
// for the identifier it used into the browser's nexara_device cookie. A later sign-in
// with that identifier from that browser is counted in the device's own budget
// (loginDeviceSubject), not the identifier's, and a directory sign-in in the device's
// own entry budget too, under the same policy and 429. So failures sent from elsewhere
// lock the identifier for every browser but those that have signed in with it.
//
// An entry is v1.<nonce>.<issued>.<account>.<epoch>.<seal>, sealed with the JWT secret
// over the identifier's lockout subject (loginSubject), so the cookie holds no
// identifier. It counts only while its account keeps the auth epoch it was issued
// under: a password change in Nexara, a sign-out everywhere or a deactivation bumps the
// epoch and so ends every device's trust, and entries saved by someone who once had the
// password are no use against the next one. A password changed in a directory moves no
// epoch: sign out everywhere after one. The account is read only for an entry whose seal
// already holds for the typed identifier, which only a past sign-in with it can give, so
// the lockout stays no oracle for which accounts exist. Rotating JWT_SECRET forgets every
// device.
const (
	loginDeviceCookie = "nexara_device"
	loginDeviceLife   = 90 * 24 * time.Hour
	loginDeviceMax    = 3 // entries a cookie keeps, newest first
	loginDeviceSkew   = time.Minute
)

// loginDevice is what an entry was sealed for besides its identifier.
type loginDevice struct {
	nonce   string
	account uuid.UUID
	epoch   int64
}

// loginDeviceSeal is an entry's seal for the identifier subject it was issued to.
func (h *AuthHandler) loginDeviceSeal(subject uuid.UUID, nonce, issued, account, epoch string) string {
	d := h.jwtService.Digest("login device", subject.String()+"|"+nonce+"|"+issued+"|"+account+"|"+epoch)
	return base64.RawURLEncoding.EncodeToString(d[:])
}

// loginDeviceEntry reads one entry, and whether it is sealed for subject (compared in
// constant time). live is false for an entry that is malformed, older than
// loginDeviceLife or issued in the future, whoever it was sealed for.
func (h *AuthHandler) loginDeviceEntry(entry string, subject uuid.UUID, now time.Time) (d loginDevice, live, sealed bool) {
	parts := strings.Split(entry, ".")
	if len(parts) != 6 || parts[0] != "v1" || parts[1] == "" || parts[5] == "" {
		return d, false, false
	}
	issued, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return d, false, false
	}
	if age := now.Sub(time.Unix(issued, 0)); age >= loginDeviceLife || age < -loginDeviceSkew {
		return d, false, false
	}
	account, err := uuid.Parse(parts[3])
	if err != nil {
		return d, false, false
	}
	epoch, err := strconv.ParseInt(parts[4], 10, 64)
	if err != nil {
		return d, false, false
	}
	want := h.loginDeviceSeal(subject, parts[1], parts[2], parts[3], parts[4])
	return loginDevice{nonce: parts[1], account: account, epoch: epoch}, true,
		subtle.ConstantTimeCompare([]byte(parts[5]), []byte(want)) == 1
}

// loginDeviceEntries are the entries of every nexara_device cookie the request carries,
// at most as many from each as a cookie keeps: a stray one under another path, which the
// browser sends first, must not hide the real one, nor a long header cost a seal each.
func loginDeviceEntries(c fiber.Ctx) []string {
	var out []string
	for name, value := range c.Request().Header.Cookies() {
		if string(name) == loginDeviceCookie {
			entries := strings.Split(string(value), "~")
			out = append(out, entries[:min(len(entries), loginDeviceMax)]...)
		}
	}
	return out
}

// trustedLoginDevice is the nonce of an entry the request carries that is sealed for
// subject and whose account still has the epoch it was issued under, or "" (always
// without a JWT service, in tests). account is the caller's when known; otherwise the
// entry's account is read.
func (h *AuthHandler) trustedLoginDevice(c fiber.Ctx, subject uuid.UUID, account *db.User) string {
	if h.jwtService == nil {
		return ""
	}
	now := time.Now()
	for _, entry := range loginDeviceEntries(c) {
		d, live, sealed := h.loginDeviceEntry(entry, subject, now)
		if !live || !sealed {
			continue
		}
		owner := account
		if owner == nil {
			ctx, cancel := h.dbContext(c)
			u, err := h.queries.GetUserByID(ctx, d.account)
			cancel()
			if err != nil {
				continue // gone, or not readable now: not trusted
			}
			owner = &u
		}
		if owner.ID == d.account && owner.AuthEpoch == d.epoch && owner.IsActive {
			return d.nonce
		}
	}
	return ""
}

// loginDeviceSubject is a trusted device's budget in place of the identifier's; with a
// dn, in place of that directory entry's (loginEntrySubject).
func (h *AuthHandler) loginDeviceSubject(nonce, dn string) uuid.UUID {
	d := h.jwtService.Digest("login device budget", nonce+"|"+strings.ToLower(dn))
	return uuid.UUID(d[:16])
}

// rememberLoginDevice answers a sign-in that succeeded with subject's identifier, for
// account, with the device cookie: a new entry for subject first, then the request's
// other live entries, at most loginDeviceMax. HttpOnly, SameSite=Strict, the refresh
// cookie's Secure, sent only to the auth routes, for loginDeviceLife from now.
func (h *AuthHandler) rememberLoginDevice(c fiber.Ctx, subject uuid.UUID, account db.User) {
	if h.jwtService == nil {
		return
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return
	}
	now := time.Now()
	nonce, issued := base64.RawURLEncoding.EncodeToString(raw[:]), strconv.FormatInt(now.Unix(), 10)
	id, epoch := account.ID.String(), strconv.FormatInt(account.AuthEpoch, 10)
	entries := []string{strings.Join([]string{"v1", nonce, issued, id, epoch, h.loginDeviceSeal(subject, nonce, issued, id, epoch)}, ".")}
	for _, entry := range loginDeviceEntries(c) {
		if _, live, sealed := h.loginDeviceEntry(entry, subject, now); live && !sealed && len(entries) < loginDeviceMax &&
			!slices.Contains(entries, entry) {
			entries = append(entries, entry)
		}
	}
	c.Cookie(&fiber.Cookie{
		Name: loginDeviceCookie, Value: strings.Join(entries, "~"), Path: RefreshCookiePath,
		HTTPOnly: true, Secure: refreshCookieSecure(c), SameSite: "Strict", MaxAge: int(loginDeviceLife / time.Second),
	})
}
