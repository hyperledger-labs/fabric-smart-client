/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/identity_provider.go -fake-name IdentityProvider . IdentityProvider

// IdentityProvider models the identity provider
//
// Implemented by FSC only; methods may be added in minor releases.
type IdentityProvider interface {
	// Identity returns the identity the endpoint service binds to label, and an
	// error if it binds none.
	Identity(label string) (view.Identity, error)
}
