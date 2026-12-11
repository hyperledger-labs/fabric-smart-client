/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// GetIdentityFunc returns an identity and its audit information. An idemix
// getter can wait for a pseudonym and register its signer, so it takes the
// caller's context.
type GetIdentityFunc func(ctx context.Context) (view.Identity, []byte, error)

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/local_membership.go -fake-name LocalMembership . LocalMembership

type LocalMembership interface {
	DefaultIdentity() view.Identity
	AnonymousIdentity(ctx context.Context) (view.Identity, error)
	IsMe(ctx context.Context, id view.Identity) bool
	DefaultSigningIdentity() view.SerializableSigner
	GetIdentityByID(ctx context.Context, id string) (view.Identity, error)
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/msp_identity.go -fake-name MSPIdentity . MSPIdentity

type MSPIdentity interface {
	GetMSPIdentifier() string
	Validate() error
	Verify(message, sigma []byte) error
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/msp_manager.go -fake-name MSPManager . MSPManager

// MSPManager resolves serialized identities against the MSPs of a channel.
//
// A manager reflects the channel configuration in force at the time each of its
// methods is called, not the configuration in force when it was obtained, so
// callers should not memoize one.
type MSPManager interface {
	// DeserializeIdentity turns a serialized identity into an MSPIdentity
	// belonging to one of the channel's MSPs. It fails if the identity does not
	// belong to any of them, and reports ErrNotInitialized or ErrConfigRejected
	// while the channel has no configuration in force.
	DeserializeIdentity(serializedIdentity []byte) (MSPIdentity, error)
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/channel_membership.go -fake-name ChannelMembership . ChannelMembership

// ChannelMembership answers membership questions about a channel from its
// current configuration, such as whether a given identity is one the channel
// recognizes.
//
// A channel's configuration is not available as soon as the channel exists: it
// is loaded asynchronously, with the first configuration block on Fabric and
// with the first successful poll of the config monitor on Chaguar. Until a
// configuration is in force, every method here reports an error rather than
// answering from an empty one, and names which of two situations applies:
//
//   - ErrNotInitialized, while no configuration has arrived. A caller racing
//     node startup can detect this with errors.Is and retry; treating it as a
//     permanent failure will misreport a node that is merely still coming up.
//   - ErrConfigRejected, once one has arrived and been refused. Retrying will
//     not clear this, so a caller should surface it — but the channel is not
//     finished either, and recovers if a later configuration is accepted.
//
// Both are absent-configuration answers; they differ only in whether retrying
// can help, so a caller that cannot act on the difference may test for either.
type ChannelMembership interface {
	// MSPManager returns a manager backed by the channel's current
	// configuration. It never returns nil and may be called before a
	// configuration is in force; that failure surfaces from the manager's own
	// methods. Callers should not memoize the returned value.
	MSPManager() MSPManager
	// IsValid reports whether identity is one the channel recognizes, by
	// deserializing it against the channel's MSPs and validating it. A nil
	// error means the identity is valid. It reports one of the errors above
	// while the channel has no configuration in force.
	IsValid(identity view.Identity) error
	// GetVerifier returns a Verifier that checks signatures produced by
	// identity. It fails if identity does not deserialize against the channel's
	// MSPs, and reports one of the errors above while the channel has no
	// configuration in force. It is not a validity check; use IsValid for that.
	GetVerifier(identity view.Identity) (view.Verifier, error)
	// CheckACL checks that the creator of signedProp satisfies the channel's
	// policy for proposals to a peer (the Peer/Propose resource). The Fabric
	// driver does not enforce ACLs and returns ErrNotImplemented; the Chaguar
	// driver reports one of the errors above while the channel has no
	// configuration in force.
	CheckACL(signedProp SignedProposal) error
	// IsIdemixMSP reports whether the MSP with the given ID is of type Idemix.
	// It returns false for an MSP that is not Idemix and for an ID the channel
	// has no MSP for. A channel with no configuration in force reports one of
	// the errors above instead, so callers choosing an identity encoding from
	// this cannot mistake an absent configuration for a real answer.
	IsIdemixMSP(mspID string) (bool, error)
	// ConfigSequence returns the sequence number of the channel configuration
	// currently in force. It is 0 for a channel's genesis configuration and
	// increases by one for every configuration update the node has applied, so
	// a caller can tell whether a configuration change has reached this node
	// yet. A channel with no configuration in force reports one of the errors
	// above instead.
	ConfigSequence() (uint64, error)
}
