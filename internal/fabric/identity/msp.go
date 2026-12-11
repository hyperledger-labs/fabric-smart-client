/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package identity

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fns"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/identity/driver"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
)

// ViewIdentityProvider models the identity provider of the view platform.
type ViewIdentityProvider interface {
	DefaultIdentity() view.Identity
}

// NewLocalMembership returns a new local membership whose configuration is
// configService, with its local identities loaded.
func NewLocalMembership(
	configService fns.ConfigService,
	kvss *kvs.KVS,
	sigService driver.SignerService,
	binderService driver.BinderService,
	idProvider ViewIdentityProvider,
	deserializerManager driver.DeserializerManager,
) (fdriver.LocalMembership, error) {
	// Local MSP Manager
	mspService := NewLocalMSPManager(
		configService,
		kvss,
		sigService,
		binderService,
		idProvider.DefaultIdentity(),
		deserializerManager,
		configService.MSPCacheSize(),
	)
	// Driver.New, which builds the network, takes no context, so the local
	// identities are loaded under the background one.
	if err := mspService.Load(context.Background()); err != nil {
		return nil, errors.Wrap(err, "failed loading local msp service")
	}
	return mspService, nil
}
