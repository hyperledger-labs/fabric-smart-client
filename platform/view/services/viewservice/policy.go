/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package viewservice

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice/viewservicepb"
)

// A PolicyChecker decides whether the view service accepts a command. The service calls Check
// for every command on every transport, after the header and the TLS binding are validated and
// before the replay check, so a refused command is never remembered as accepted. A non-nil
// error refuses the command and is sent to the client as error text; a refusal of an
// authenticated caller wraps view.ErrDenied. Check runs under the context of the request, so a
// checker that does I/O ends with it. Check may be called concurrently. A module adds one with
// the view SDK's PolicyCheckerEntry.
type PolicyChecker interface {
	// Check returns nil to accept c, signed in sc, or an error to refuse it.
	Check(ctx context.Context, sc *viewservicepb.SignedCommand, c *viewservicepb.Command) error
}
