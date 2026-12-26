// Package platform adapts the service runtime to the application's ports.
package platform

import (
	"context"

	"milton_prism/core/services/nw100r/domain"
	"milton_prism/core/services/nw100r/ports"
	"milton_prism/core/shared/svcruntime"
)

// CallerUser gives @USER from the authenticated caller of the call.
//
// PORT-GAP: [The job user of the PSDS is the authenticated caller's subject] The program
// stamps CMCHUS with the 5250 job's user profile (PSDS positions 254 to 263); a stateless
// service has no job, so the caller's token subject or certificate name stands in, upper
// case and cut to the characters of a profile name. A caller named differently from its
// IBM i profile is stamped under the other name, and a call with no caller is stamped blank.
type CallerUser struct{}

var _ ports.UserSource = CallerUser{}

// JobUser is the user profile name stamped on a change.
func (CallerUser) JobUser(ctx context.Context) string {
	c, ok := svcruntime.CallerFromContext(ctx)
	if !ok {
		return ""
	}
	return domain.User(c.Subject)
}
