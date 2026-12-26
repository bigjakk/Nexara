package auth

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"unicode"

	"golang.org/x/crypto/bcrypt"
)

const bcryptCost = 12

// recoveryCodeCost is the work factor for recovery-code hashes.
const recoveryCodeCost = bcrypt.DefaultCost

var (
	ErrPasswordTooShort = errors.New("password must be at least 8 characters")
	ErrPasswordTooLong  = errors.New("password must be at most 72 characters")
	ErrPasswordWeak     = errors.New("password must contain uppercase, lowercase, digit, and special character")
)

// testBcryptCost, while non-zero, replaces both work factors above. Only
// SetBcryptCostForTesting sets it. It is atomic because a goroutine an earlier
// test left running may still be hashing when a later test changes it.
var testBcryptCost atomic.Int64

// SetBcryptCostForTesting makes every hash this package computes use cost
// instead of the production work factors, and returns a func that puts the
// previous setting back. Cost 0 means the production work factors. Tests only —
// it panics outside a test binary: under the race detector a single cost-12 hash
// takes seconds.
func SetBcryptCostForTesting(cost int) (restore func()) {
	if !testing.Testing() {
		panic("auth: SetBcryptCostForTesting called outside a test binary")
	}
	if cost != 0 && (cost < bcrypt.MinCost || cost > bcrypt.MaxCost) {
		panic(fmt.Sprintf("auth: bcrypt cost %d is outside [%d, %d]", cost, bcrypt.MinCost, bcrypt.MaxCost))
	}
	prev := testBcryptCost.Swap(int64(cost))
	return func() { testBcryptCost.Store(prev) }
}

func costOr(production int) int {
	if c := testBcryptCost.Load(); c != 0 {
		return int(c)
	}
	return production
}

// productionDummyHash is a bcrypt hash used to pad authentication failure paths so
// that login response time does not reveal whether a given email maps to a real
// local account: dummySeed at bcryptCost. It is written out because computing it
// takes 0.3 s, which every start of the program paid, `nexara healthcheck` every
// ten seconds included.
const productionDummyHash = "$2a$12$yylVbkZza7Pr12L8Ps8UNet3gXcMWuM3hpX/GBjCGkQfZg9DmO3Nm"

// dummySeed is arbitrary and public: typed as a password, it matches the dummy hash.
const dummySeed = "nexara-dummy-bcrypt-seed"

// dummyHashes holds the dummy hash at each other work factor, which only tests use.
var dummyHashes sync.Map // int → []byte

// dummyHash returns the dummy hash at cost.
func dummyHash(cost int) []byte {
	if cost == bcryptCost {
		return []byte(productionDummyHash)
	}
	if h, ok := dummyHashes.Load(cost); ok {
		return h.([]byte)
	}
	h, err := bcrypt.GenerateFromPassword([]byte(dummySeed), cost)
	if err != nil {
		// bcrypt.GenerateFromPassword can only error if cost is out of range,
		// which bcryptCost and SetBcryptCostForTesting's check rule out.
		panic("auth: failed to compute dummy bcrypt hash: " + err.Error())
	}
	actual, _ := dummyHashes.LoadOrStore(cost, h)
	return actual.([]byte)
}

// HashPassword hashes a plaintext password using bcrypt.
func HashPassword(password string) (string, error) {
	if err := ValidatePasswordStrength(password); err != nil {
		return "", fmt.Errorf("password validation: %w", err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), costOr(bcryptCost))
	if err != nil {
		return "", fmt.Errorf("password not hashed: %w", err)
	}
	return string(hash), nil
}

// CheckPassword compares a plaintext password against a bcrypt hash.
// Uses constant-time comparison internally via bcrypt.
func CheckPassword(hash, password string) error {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
}

// RunDummyBcrypt runs a bcrypt comparison against a precomputed hash so the
// caller burns CPU time equivalent to a real CheckPassword call. Used on
// authentication failure paths (nonexistent user, OIDC-source user trying
// password login, inactive account) so login response time does not leak
// whether the email maps to a real local account.
//
// The result is discarded on purpose: dummySeed itself matches, and must be
// refused like any other password.
func RunDummyBcrypt(password string) {
	_ = bcrypt.CompareHashAndPassword(currentDummyHash(), []byte(password))
}

// currentDummyHash is the dummy hash at the work factor HashPassword uses now.
func currentDummyHash() []byte {
	return dummyHash(costOr(bcryptCost))
}

// ValidatePasswordStrength checks that a password meets minimum complexity requirements.
func ValidatePasswordStrength(password string) error {
	if len(password) < 8 {
		return ErrPasswordTooShort
	}
	if len(password) > 72 {
		return ErrPasswordTooLong
	}

	var hasUpper, hasLower, hasDigit, hasSpecial bool
	for _, r := range password {
		switch {
		case unicode.IsUpper(r):
			hasUpper = true
		case unicode.IsLower(r):
			hasLower = true
		case unicode.IsDigit(r):
			hasDigit = true
		case unicode.IsPunct(r) || unicode.IsSymbol(r):
			hasSpecial = true
		}
	}

	if !hasUpper || !hasLower || !hasDigit || !hasSpecial {
		return ErrPasswordWeak
	}
	return nil
}
