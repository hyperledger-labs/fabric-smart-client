/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/verifier_provider.go -fake-name VerifierProvider . VerifierProvider

// VerifierProvider returns a Verifier for the passed identity. Applications
// implement it to verify endorsements, see endorser.Transaction.AppendVerifierProvider.
type VerifierProvider interface {
	// GetVerifier returns a Verifier for the passed identity.
	GetVerifier(identity view.Identity) (view.Verifier, error)
}
