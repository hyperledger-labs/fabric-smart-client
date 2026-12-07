/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// GetIdentityFunc returns an identity and its audit information under the
// caller's context.
type GetIdentityFunc func(ctx context.Context) (view.Identity, []byte, error)

type IdentityInfo struct {
	ID           string
	EnrollmentID string
	GetIdentity  GetIdentityFunc
}

type SigningIdentity interface {
	Serialize() ([]byte, error)
	Sign(msg []byte) ([]byte, error)
}

type LocalMembership struct {
	network driver.FabricNetworkService
}

func (s *LocalMembership) RegisterIdemixMSP(ctx context.Context, id, path, mspID string) error {
	return s.network.LocalMembership().RegisterIdemixMSP(ctx, id, path, mspID)
}

func (s *LocalMembership) RegisterX509MSP(ctx context.Context, id, path, mspID string) error {
	return s.network.LocalMembership().RegisterX509MSP(ctx, id, path, mspID)
}

func (s *LocalMembership) DefaultSigningIdentity() SigningIdentity {
	return s.network.LocalMembership().DefaultSigningIdentity()
}

func (s *LocalMembership) DefaultIdentity() view.Identity {
	return s.network.LocalMembership().DefaultIdentity()
}

func (s *LocalMembership) IsMe(ctx context.Context, id view.Identity) bool {
	return s.network.LocalMembership().IsMe(ctx, id)
}

func (s *LocalMembership) AnonymousIdentity(ctx context.Context) (view.Identity, error) {
	return s.network.LocalMembership().AnonymousIdentity(ctx)
}

func (s *LocalMembership) GetIdentityByID(ctx context.Context, id string) (view.Identity, error) {
	return s.network.LocalMembership().GetIdentityByID(ctx, id)
}

func (s *LocalMembership) GetIdentityInfoByLabel(mspType, label string) *IdentityInfo {
	iInfo := s.network.LocalMembership().GetIdentityInfoByLabel(mspType, label)
	if iInfo == nil {
		return nil
	}
	return &IdentityInfo{
		ID:           iInfo.ID,
		EnrollmentID: iInfo.EnrollmentID,
		GetIdentity:  GetIdentityFunc(iInfo.GetIdentity),
	}
}

func (s *LocalMembership) GetIdentityInfoByIdentity(ctx context.Context, mspType string, id view.Identity) *IdentityInfo {
	iInfo := s.network.LocalMembership().GetIdentityInfoByIdentity(ctx, mspType, id)
	if iInfo == nil {
		return nil
	}
	return &IdentityInfo{
		ID:           iInfo.ID,
		EnrollmentID: iInfo.EnrollmentID,
		GetIdentity:  GetIdentityFunc(iInfo.GetIdentity),
	}
}

func (s *LocalMembership) Refresh(ctx context.Context) error {
	return s.network.LocalMembership().Refresh(ctx)
}

// Verifier is an interface which wraps the Verify method.
type Verifier = driver.Verifier

type MSPManager struct {
	ch driver.ChannelMembership
}

// GetMSPIDs returns the MSP IDs of the organizations in the channel's current
// configuration. It fails while the channel has no configuration in force:
// callers racing node startup can detect that with
// errors.Is(err, driver.ErrNotInitialized), and a configuration that arrived and
// was refused with errors.Is(err, driver.ErrConfigRejected).
func (c *MSPManager) GetMSPIDs() ([]string, error) {
	return c.ch.GetMSPIDs()
}

func (c *MSPManager) IsValid(identity view.Identity) error {
	return c.ch.IsValid(identity)
}

func (c *MSPManager) GetMSPIdentifier(sid []byte) (string, error) {
	id, err := c.ch.MSPManager().DeserializeIdentity(sid)
	if err != nil {
		return "", errors.Wrapf(err, "failed deserializing identity [%s]", view.Identity(sid).UniqueID())
	}
	return id.GetMSPIdentifier(), nil
}

// IsIdemixMSP reports whether the channel's MSP mspID is of type Idemix. It is
// false for an MSP the channel does not have, and fails while the channel has
// no configuration in force, see GetMSPIDs.
func (c *MSPManager) IsIdemixMSP(mspID string) (bool, error) {
	return c.ch.IsIdemixMSP(mspID)
}

// GetVerifier returns a verifier for identity from the channel's MSPs. It only
// deserializes identity: it is not a validity check, and for an idemix identity
// it does not check the credential. Call IsValid for that.
func (c *MSPManager) GetVerifier(identity view.Identity) (Verifier, error) {
	return c.ch.GetVerifier(identity)
}
