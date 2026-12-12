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

// LocalMembership holds the identities this node uses on a network.
//
// Implemented by FSC only; methods may be added in minor releases.
type LocalMembership interface {
	// DefaultIdentity returns the node's default identity on the network, or nil if
	// none has been loaded yet.
	DefaultIdentity() view.Identity
	// AnonymousIdentity returns an anonymous identity of this node, from its local
	// MSP labelled idemix.
	AnonymousIdentity(ctx context.Context) (view.Identity, error)
	// IsMe reports whether id is an identity this node can sign with.
	IsMe(ctx context.Context, id view.Identity) bool
	// DefaultSigningIdentity returns the signer of [LocalMembership.DefaultIdentity],
	// or nil if none has been loaded yet.
	DefaultSigningIdentity() view.SerializableSigner
	// GetIdentityByID returns the identity this node holds under id, such as the name
	// or enrollment ID of one of its local MSPs.
	GetIdentityByID(ctx context.Context, id string) (view.Identity, error)
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/msp_identity.go -fake-name MSPIdentity . MSPIdentity

// MSPIdentity is an identity deserialized by an MSPManager.
//
// Implemented by FSC only; methods may be added in minor releases.
type MSPIdentity interface {
	// GetMSPIdentifier returns the ID of the MSP the identity belongs to.
	GetMSPIdentifier() string
	// Validate returns nil if the identity is valid under its MSP, and an error
	// otherwise.
	Validate() error
	// Verify returns nil if sigma is a valid signature of message by this identity,
	// and an error otherwise.
	Verify(message, sigma []byte) error
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/msp_manager.go -fake-name MSPManager . MSPManager

// MSPManager resolves serialized identities against the MSPs of a channel.
//
// A manager reflects the channel configuration in force at the time each of its
// methods is called, not the configuration in force when it was obtained, so
// callers should not memoize one.
//
// Implemented by FSC only; methods may be added in minor releases.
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
// is loaded asynchronously, on Fabric with the first configuration block. Until a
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
//
// Implemented by FSC only; methods may be added in minor releases.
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
	// driver does not enforce ACLs and returns ErrNotImplemented; a driver that
	// does reports one of the errors above while the channel has no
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
