/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package x509

import (
	"context"
	"fmt"

	"github.com/hyperledger/fabric-protos-go-apiv2/msp"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/config"
	mspdriver "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/msp/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/signature"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/proto"
	driver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

type SignerService interface {
	RegisterSigner(ctx context.Context, identity view.Identity, signer driver.Signer, verifier driver.Verifier) error
}

type Provider struct {
	sID          mspdriver.SigningIdentity
	id           []byte
	enrollmentID string
}

// NewProvider returns a new X509 provider and registers its signer, if any, under
// ctx. If the configuration path contains the secret key,
// then the provider can generate also signatures, otherwise it cannot.
func NewProvider(ctx context.Context, mspConfigPath, keyStorePath, mspID string, signerService SignerService) (*Provider, error) {
	return NewProviderWithBCCSPConfig(ctx, mspConfigPath, keyStorePath, mspID, signerService, nil)
}

// NewProviderWithBCCSPConfig returns a new X509 provider with the passed BCCSP configuration.
// If the configuration path contains the secret key,
// then the provider can generate also signatures, otherwise it cannot.
func NewProviderWithBCCSPConfig(ctx context.Context, mspConfigPath, keyStorePath, mspID string, signerService SignerService, bccspConfig *config.BCCSP) (*Provider, error) {
	p, err := buildProvider(ctx, mspConfigPath, keyStorePath, mspID, signerService, bccspConfig)
	if err == nil {
		return p, nil
	}
	if errors.Is(err, errPKCS11NoMLDSA) {
		// A PKCS#11 BCCSP configured for an ML-DSA signer cert is a
		// configuration error, not a reason to fall back to a non-signing
		// identity: surface it instead of masking it below.
		return nil, err
	}

	// load as verify only
	idRaw, err := SerializeFromMSP(mspID, mspConfigPath)
	if err != nil {
		return nil, errors.WithMessagef(err, "failed to load msp identity at [%s]", mspConfigPath)
	}
	enrollmentID, err := GetEnrollmentID(idRaw)
	if err != nil {
		return nil, errors.WithMessagef(err, "failed to extract enrollment id from msp identity at [%s]", mspConfigPath)
	}
	return &Provider{id: idRaw, enrollmentID: enrollmentID}, nil
}

func buildProvider(ctx context.Context, mspConfigPath, keyStorePath, mspID string, signerService SignerService, bccspConfig *config.BCCSP) (*Provider, error) {
	sID, err := GetSigningIdentity(mspConfigPath, keyStorePath, mspID, bccspConfig)
	if err != nil {
		return nil, err
	}
	idRaw, err := sID.Serialize()
	if err != nil {
		return nil, err
	}
	if signerService != nil {
		err = signerService.RegisterSigner(ctx, idRaw, sID, sID)
		if err != nil {
			return nil, errors.Wrap(err, "failed registering x509 signer")
		}
	}
	enrollmentID, err := GetEnrollmentID(idRaw)
	if err != nil {
		return nil, errors.Wrapf(err, "failed getting enrollment id for [%s:%s]", mspConfigPath, mspID)
	}

	return &Provider{sID: sID, id: idRaw, enrollmentID: enrollmentID}, nil
}

func (p *Provider) IsRemote() bool {
	return p.sID == nil
}

// Identity returns the provider's identity and its audit information. It does no
// I/O; it takes a context to be a [driver.GetIdentityFunc].
func (p *Provider) Identity(context.Context) (view.Identity, []byte, error) {
	revocationHandle, err := GetRevocationHandle(p.id)
	if err != nil {
		return nil, nil, errors.Wrap(err, "failed getting revocation handle")
	}
	ai := &AuditInfo{
		EnrollmentId:     p.enrollmentID,
		RevocationHandle: revocationHandle,
	}
	infoRaw, err := ai.Bytes()
	if err != nil {
		return nil, nil, err
	}

	return p.id, infoRaw, nil
}

func (p *Provider) EnrollmentID() string {
	return p.enrollmentID
}

// DeserializeVerifier extracts an ECDSA or ML-DSA public key from a
// serialized identity and returns a Verifier for it. It does NOT validate
// the identity against any MSP: there is no CA-chain validation, no
// expiration/CRL check, and no check that the claimed Mspid is trusted. Any
// caller-supplied bytes containing a well-formed msp.SerializedIdentity with
// a PEM-encoded ECDSA or ML-DSA public key will deserialize successfully,
// including a self-signed or entirely fabricated identity.
//
// This method is only reached via the "verify only" fallback constructed in
// NewProviderWithBCCSPConfig when full MSP loading fails, so its output
// must not be treated as an authorization decision on its own - callers
// must check the resulting identity against an explicit allow-list (e.g.
// the configured Admins/Clients/DefaultIdentity) before trusting it.
func (*Provider) DeserializeVerifier(raw []byte) (driver.Verifier, error) {
	si := &msp.SerializedIdentity{}
	err := proto.Unmarshal(raw, si)
	if err != nil {
		return nil, errors.Wrap(err, "failed to unmarshal to msp.SerializedIdentity{}")
	}
	genericPublicKey, err := PemDecodeKey(si.IdBytes)
	if err != nil {
		return nil, errors.Wrap(err, "failed parsing received public key")
	}
	verifier, err := signature.NewVerifier(genericPublicKey)
	if err != nil {
		return nil, errors.Wrap(err, "failed creating verifier")
	}

	return verifier, nil
}

func (*Provider) DeserializeSigner(_ []byte) (driver.Signer, error) {
	return nil, errors.New("not supported")
}

func (*Provider) Info(raw, _ []byte) (string, error) {
	si := &msp.SerializedIdentity{}
	err := proto.Unmarshal(raw, si)
	if err != nil {
		return "", err
	}
	cert, err := PemDecodeCert(si.IdBytes)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("MSP.x509: [%s][%s][%s]", view.Identity(raw).UniqueID(), si.Mspid, cert.Subject.CommonName), nil
}

func (p *Provider) SerializedIdentity() (mspdriver.SigningIdentity, error) {
	return p.sID, nil
}

func (p *Provider) String() string {
	return fmt.Sprintf("X509 Provider for EID [%s]", p.enrollmentID)
}
