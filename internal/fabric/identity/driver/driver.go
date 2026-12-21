/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

type MSP struct {
	Name         string `yaml:"name,omitempty"`
	Type         string `yaml:"type,omitempty"`
	EnrollmentID string
	GetIdentity  driver.GetIdentityFunc
}

//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/config.go -fake-name Config . Config
type Config interface {
	NetworkName() string
	DefaultMSP() string
	MSPs() ([]config.MSP, error)
	TranslatePath(path string) string
}

//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/signer_service.go -fake-name SignerService . SignerService
type SignerService interface {
	RegisterSigner(ctx context.Context, identity view.Identity, signer view.Signer, verifier view.Verifier) error
	// RegisterEphemeralSigner registers a signer the service's deserializer can rebuild from
	// identity, which the service may therefore evict; a signer the deserializer cannot
	// rebuild goes to RegisterSigner. See sig.Service.RegisterEphemeralSigner.
	RegisterEphemeralSigner(ctx context.Context, identity view.Identity, signer view.Signer, verifier view.Verifier) error
	IsMe(ctx context.Context, id view.Identity) bool
}

//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/binder_service.go -fake-name BinderService . BinderService
type BinderService interface {
	// Bind binds identities created at runtime, such as Idemix pseudonyms, as
	// endpoint.Service.Bind does.
	Bind(ctx context.Context, longTerm view.Identity, ephemeral ...view.Identity) error
	// AddLocalIdentities registers the node's own identities, as
	// endpoint.Service.AddLocalIdentities does.
	AddLocalIdentities(ctx context.Context, longTerm view.Identity, ids ...view.Identity) error
	GetIdentity(label string, pkiID []byte) (view.Identity, error)
}

type DeserializerManager interface {
	AddDeserializer(deserializer vdriver.SigDeserializer)
}

//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/manager.go -fake-name Manager . Manager
type Manager interface {
	AddDeserializer(deserializer vdriver.SigDeserializer)
	// AddMSP adds a local MSP. closer, if not nil, releases what idGetter holds; the manager
	// calls it on a reload or when it is closed.
	AddMSP(ctx context.Context, name, mspType, enrollmentID string, idGetter driver.GetIdentityFunc, closer func()) error
	Config() Config
	DefaultMSP() string
	SignerService() SignerService
	CacheSize() int
	SetDefaultIdentity(id string, defaultIdentity view.Identity, defaultSigningIdentity SigningIdentity)
}

type IdentityLoader interface {
	Load(ctx context.Context, manager Manager, config config.MSP) error
}

// Identity refers to the creator of a tx;
type Identity interface {
	Serialize() ([]byte, error)

	Verify(msg, sig []byte) error
}

// SigningIdentity defines the functions necessary to sign an
// array of bytes; it is needed to sign the commands transmitted to
// the prover peer service.
//
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/signing_identity.go -fake-name SigningIdentity . SigningIdentity
type SigningIdentity interface {
	Identity // extends Identity

	Sign(msg []byte) ([]byte, error)
}
