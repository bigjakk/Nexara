package passwordreset

import (
	"errors"
	"testing"

	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// TestResettable: only a local account is reset here, never the system actor, and a
// deactivated one only with --activate. internal/db's TestPasswordReset_AgainstPostgres
// runs Reset itself.
func TestResettable(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		user     db.User
		activate bool
		want     error // nil: it may be reset
	}{
		{"a local account", db.User{AuthSource: "local", IsActive: true}, false, nil},
		{"Nexara's system account", db.User{ID: auth.SystemUserID, AuthSource: "local"}, true, ErrSystemAccount},
		{"an LDAP account", db.User{AuthSource: "ldap", IsActive: true}, false, ErrDirectoryAccount},
		{"a single sign-on account", db.User{AuthSource: "oidc", IsActive: true}, false, ErrSSOAccount},
		{"a service user", db.User{AuthSource: "service", IsActive: true}, false, ErrServiceUser},
		{"a deactivated account", db.User{AuthSource: "local"}, false, ErrDeactivated},
		{"a deactivated account with --activate", db.User{AuthSource: "local"}, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := resettable(tc.user, Options{Activate: tc.activate}); !errors.Is(err, tc.want) {
				t.Errorf("resettable = %v, want %v", err, tc.want)
			}
		})
	}
}
