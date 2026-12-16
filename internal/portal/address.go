package portal

import "strings"

// DisplayAddress is the one spelling an address is shown in to a machine's people: lower case
// when it is plain ASCII (the rule FindInviteeAccounts matches by), as stored otherwise. A new
// account keeps the case it was typed in and an existing one its own, so showing either would
// tell an inviter which addresses already had an account.
func DisplayAddress(email string) string {
	for i := 0; i < len(email); i++ {
		if email[i] >= 0x80 {
			return email
		}
	}
	return strings.ToLower(email)
}
