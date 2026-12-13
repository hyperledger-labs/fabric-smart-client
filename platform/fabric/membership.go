/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

type LocalMembership struct {
	network driver.FabricNetworkService
}

func (m *LocalMembership) DefaultSigningIdentity() view.SerializableSigner {
	return m.network.LocalMembership().DefaultSigningIdentity()
}

func (m *LocalMembership) DefaultIdentity() view.Identity {
	return m.network.LocalMembership().DefaultIdentity()
}

func (m *LocalMembership) IsMe(ctx context.Context, id view.Identity) bool {
	return m.network.LocalMembership().IsMe(ctx, id)
}

func (m *LocalMembership) AnonymousIdentity(ctx context.Context) (view.Identity, error) {
	return m.network.LocalMembership().AnonymousIdentity(ctx)
}

func (m *LocalMembership) GetIdentityByID(ctx context.Context, id string) (view.Identity, error) {
	return m.network.LocalMembership().GetIdentityByID(ctx, id)
}

type MSPManager struct {
	ch driver.ChannelMembership
}

func (m *MSPManager) IsValid(identity view.Identity) error {
	return m.ch.IsValid(identity)
}

func (m *MSPManager) GetMSPIdentifier(sid []byte) (string, error) {
	id, err := m.ch.MSPManager().DeserializeIdentity(sid)
	if err != nil {
		return "", errors.Wrapf(err, "failed deserializing identity [%s]", view.Identity(sid).UniqueID())
	}
	return id.GetMSPIdentifier(), nil
}

// IsIdemixMSP reports whether the channel's MSP mspID is of type Idemix. It is
// false for an MSP the channel does not have, and fails while the channel has
// no configuration in force: errors.Is(err, driver.ErrNotInitialized) while none
// has arrived, and errors.Is(err, driver.ErrConfigRejected) once one was refused.
func (m *MSPManager) IsIdemixMSP(mspID string) (bool, error) {
	return m.ch.IsIdemixMSP(mspID)
}

// GetVerifier returns a verifier for identity from the channel's MSPs. It only
// deserializes identity: it is not a validity check, and for an idemix identity
// it does not check the credential. Call IsValid for that.
func (m *MSPManager) GetVerifier(identity view.Identity) (view.Verifier, error) {
	return m.ch.GetVerifier(identity)
}
