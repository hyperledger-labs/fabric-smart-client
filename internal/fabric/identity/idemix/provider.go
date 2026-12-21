/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package idemix

import (
	"context"
	"fmt"

	"github.com/IBM/idemix/bccsp/types"
	"github.com/IBM/idemix/msp"
	"github.com/IBM/idemix/msp/config"
	"github.com/IBM/mathlib"
	msppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/protoadapt"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/identity/driver"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

var logger = logging.MustGetLogger()

const (
	EIDIndex = 2
	RHIndex  = 3
)

type KVS interface {
	Exists(ctx context.Context, id string) bool
	Put(ctx context.Context, id string, state any) error
	Get(ctx context.Context, id string, state any) error
}

// kvsAdapter is the keystore of the idemix BCCSP. The library's keystore
// interface takes no context and the keystore outlives any call, so its reads and
// writes run under context.Background().
type kvsAdapter struct {
	kvs KVS
}

func (k *kvsAdapter) Put(id string, state any) error {
	return k.kvs.Put(context.Background(), id, state) //nolint:forbidigo // see kvsAdapter
}

func (k *kvsAdapter) Get(id string, state any) error {
	return k.kvs.Get(context.Background(), id, state) //nolint:forbidigo // see kvsAdapter
}

type Provider struct {
	*Idemix
	userKey       types.Key
	conf          *config.IdemixMSPConfig
	SignerService driver.SignerService
}

// NewProviderWithKVS returns a provider whose crypto keys are stored in kvs.
// Like the Idemix MSP, it takes the scheme under which the issuer public key
// imports, dlog first and then Aries (BBS+), on the curve the config names in
// its curve ID, as idemixgen writes it into the signer config. A config
// without one uses FP256BN_AMCL for dlog and BLS12_381_BBS for Aries.
func NewProviderWithKVS(conf1 *msppb.MSPConfig, kvs KVS, sp driver.SignerService) (*Provider, error) {
	if conf1 == nil {
		return nil, errors.New("setup error: nil conf reference")
	}
	var conf config.IdemixMSPConfig
	if err := proto.Unmarshal(conf1.Config, protoadapt.MessageV2Of(&conf)); err != nil {
		return nil, errors.Wrap(err, "failed unmarshalling idemix provider config")
	}
	named := math.CurveID(-1)
	if conf.CurveId != "" {
		// mathlib's own curves only: math.CurveIDToString panics on a curve
		// another package appends to math.Curves.
		for id := math.FP256BN_AMCL; id <= math.BLS12_381_BBS_GURVY; id++ {
			if math.CurveIDToString(id) == conf.CurveId {
				named = id
			}
		}
		if named < 0 {
			return nil, errors.Errorf("unsupported curve [%s]", conf.CurveId)
		}
	}
	// The schemes and default curves of tryScheme in github.com/IBM/idemix/msp;
	// TestProvider_Curves fails if the channel's MSP stops agreeing.
	var errs []error
	for _, scheme := range []struct {
		name  string
		aries bool
		curve math.CurveID
	}{{"dlog", false, math.FP256BN_AMCL}, {"aries", true, math.BLS12_381_BBS}} {
		if named >= 0 {
			scheme.curve = named
		}
		cryptoProvider, err := NewKSVBCCSP(&kvsAdapter{kvs}, scheme.curve, scheme.aries)
		if err == nil {
			if _, err = cryptoProvider.KeyImport(conf.Ipk, issuerPublicKeyImportOpts()); err == nil {
				return NewProvider(conf1, sp, cryptoProvider)
			}
		}
		errs = append(errs, errors.WithMessage(err, scheme.name))
	}
	return nil, errors.WithMessage(errors.Join(errs...), "issuer public key imports under no scheme")
}

// issuerPublicKeyImportOpts returns the options that import an issuer public
// key with the attributes of an MSP credential.
func issuerPublicKeyImportOpts() *types.IdemixIssuerPublicKeyImportOpts {
	return &types.IdemixIssuerPublicKeyImportOpts{
		Temporary: true,
		AttributeNames: []string{
			msp.AttributeNameOU,
			msp.AttributeNameRole,
			msp.AttributeNameEnrollmentId,
			msp.AttributeNameRevocationHandle,
		},
	}
}

func NewProvider(conf1 *msppb.MSPConfig, signerService driver.SignerService, cryptoProvider types.BCCSP) (*Provider, error) {
	logger.Debugf("Setting up Idemix-based MSP instance")

	if conf1 == nil {
		return nil, errors.New("setup error: nil conf reference")
	}

	// IdemixMSPConfig implements only the protobuf v1 API.
	var conf config.IdemixMSPConfig
	err := proto.Unmarshal(conf1.Config, protoadapt.MessageV2Of(&conf))
	if err != nil {
		return nil, errors.Wrap(err, "failed unmarshalling idemix provider config")
	}

	logger.Debugf("Setting up Idemix MSP instance %s", conf.Name)

	// Import Issuer Public Key
	issuerPublicKey, err := cryptoProvider.KeyImport(conf.Ipk, issuerPublicKeyImportOpts())
	if err != nil {
		return nil, err
	}

	// Import revocation public key
	RevocationPublicKey, err := cryptoProvider.KeyImport(
		conf.RevocationPk,
		&types.IdemixRevocationPublicKeyImportOpts{Temporary: true},
	)
	if err != nil {
		return nil, errors.WithMessage(err, "failed to import revocation public key")
	}

	if conf.Signer == nil {
		// No credential in config, so we don't setup a default signer
		return nil, errors.New("no signer information found")
	}

	var userKey types.Key
	if len(conf.Signer.Sk) != 0 && len(conf.Signer.Cred) != 0 {
		// A credential is present in the config, so we set up a default signer
		logger.Debugf("the signer contains key material, load it")

		// Import User secret key
		userKey, err = cryptoProvider.KeyImport(conf.Signer.Sk, &types.IdemixUserSecretKeyImportOpts{Temporary: true})
		if err != nil {
			return nil, errors.WithMessage(err, "failed importing signer secret key")
		}

		// Verify credential
		role := &msppb.MSPRole{
			MspIdentifier: conf.Name,
			Role:          msppb.MSPRole_MEMBER,
		}
		if CheckRole(int(conf.Signer.Role), ADMIN) {
			role.Role = msppb.MSPRole_ADMIN
		}
		valid, err := cryptoProvider.Verify(
			userKey,
			conf.Signer.Cred,
			nil,
			&types.IdemixCredentialSignerOpts{
				IssuerPK: issuerPublicKey,
				Attributes: []types.IdemixAttribute{
					{Type: types.IdemixBytesAttribute, Value: []byte(conf.Signer.OrganizationalUnitIdentifier)},
					{Type: types.IdemixIntAttribute, Value: GetIdemixRoleFromMSPRole(role)},
					{Type: types.IdemixBytesAttribute, Value: []byte(conf.Signer.EnrollmentId)},
					{Type: types.IdemixHiddenAttribute},
				},
			},
		)
		if err != nil {
			return nil, errors.WithMessage(err, "credential is not cryptographically valid")
		}
		if !valid {
			return nil, errors.New("credential is not cryptographically valid")
		}
	} else {
		logger.Debugf("the signer does not contain full key material [cred=%d,sk=%d]", len(conf.Signer.Cred), len(conf.Signer.Sk))
	}

	return &Provider{
		Idemix: &Idemix{
			Name:            conf.Name,
			Csp:             cryptoProvider,
			IssuerPublicKey: issuerPublicKey,
			RevocationPK:    RevocationPublicKey,
			Epoch:           0,
			VerType:         types.ExpectStandard,
		},
		userKey:       userKey,
		conf:          &conf,
		SignerService: signerService,
	}, nil
}

// Identity derives a new pseudonym and registers its signer under ctx.
func (p *Provider) Identity(ctx context.Context) (view.Identity, []byte, error) {
	// Derive NymPublicKey
	nymKey, err := p.Csp.KeyDeriv(
		p.userKey,
		&types.IdemixNymKeyDerivationOpts{
			Temporary: false,
			IssuerPK:  p.IssuerPublicKey,
		},
	)
	if err != nil {
		return nil, nil, errors.WithMessage(err, "failed deriving nym")
	}
	NymPublicKey, err := nymKey.PublicKey()
	if err != nil {
		return nil, nil, errors.Wrap(err, "failed getting public nym key")
	}

	role := &msppb.MSPRole{
		MspIdentifier: p.Name,
		Role:          msppb.MSPRole_MEMBER,
	}
	if CheckRole(int(p.conf.Signer.Role), ADMIN) {
		role.Role = msppb.MSPRole_ADMIN
	}

	ou := &msppb.OrganizationUnit{
		MspIdentifier:                p.Name,
		OrganizationalUnitIdentifier: p.conf.Signer.OrganizationalUnitIdentifier,
		CertifiersIdentifier:         p.IssuerPublicKey.SKI(),
	}

	// Create the cryptographic evidence that this identity is valid
	sigOpts := &types.IdemixSignerOpts{
		Credential: p.conf.Signer.Cred,
		Nym:        nymKey,
		IssuerPK:   p.IssuerPublicKey,
		Attributes: []types.IdemixAttribute{
			{Type: types.IdemixBytesAttribute},
			{Type: types.IdemixIntAttribute},
			{Type: types.IdemixHiddenAttribute},
			{Type: types.IdemixHiddenAttribute},
		},
		RhIndex:  RHIndex,
		EidIndex: EIDIndex,
		CRI:      p.conf.Signer.CredentialRevocationInformation,
		SigType:  types.Standard,
	}
	proof, err := p.Csp.Sign(
		p.userKey,
		nil,
		sigOpts,
	)
	if err != nil {
		return nil, nil, errors.WithMessage(err, "Failed to setup cryptographic proof of identity")
	}

	// Set up default signer
	sID := &MSPSigningIdentity{
		MSPIdentity: &MSPIdentity{
			NymPublicKey:     NymPublicKey,
			Idemix:           p.Idemix,
			Role:             role,
			OU:               ou,
			AssociationProof: proof,
		},
		UserKey: p.userKey,
		NymKey:  nymKey,
	}
	raw, err := sID.Serialize()
	if err != nil {
		return nil, nil, err
	}

	// Every identity is a new pseudonym, and DeserializeSigner rebuilds its signer from the nym
	// key in the key store, so the signer service may evict it.
	if p.SignerService != nil {
		if err := p.SignerService.RegisterEphemeralSigner(ctx, raw, sID, sID); err != nil {
			return nil, nil, err
		}
	}

	return raw, nil, nil
}

func (p *Provider) DeserializeVerifier(raw []byte) (view.Verifier, error) {
	r, err := p.Deserialize(raw, true)
	if err != nil {
		return nil, err
	}

	return r.Identity, nil
}

func (p *Provider) DeserializeSigner(raw []byte) (view.Signer, error) {
	r, err := p.Deserialize(raw, true)
	if err != nil {
		return nil, err
	}

	nymKey, err := p.Csp.GetKey(r.Identity.NymPublicKey.SKI())
	if err != nil {
		return nil, errors.Wrap(err, "cannot find nym secret key")
	}

	si := &MSPSigningIdentity{
		MSPIdentity: r.Identity,
		UserKey:     p.userKey,
		NymKey:      nymKey,
	}
	msg := []byte("hello world!!!")
	sigma, err := si.Sign(msg)
	if err != nil {
		return nil, errors.Wrap(err, "failed generating verification signature")
	}
	if err := si.Verify(msg, sigma); err != nil {
		return nil, errors.Wrap(err, "failed verifying verification signature")
	}
	return si, nil
}

func (p *Provider) Info(raw, _ []byte) (string, error) {
	r, err := p.Deserialize(raw, true)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("MSP.Idemix: [%s][%s][%s][%s]", view.Identity(raw).UniqueID(), r.SerializedIdentity.Mspid, r.Identity.OU.OrganizationalUnitIdentifier, r.Identity.Role.Role.String()), nil
}

func (p *Provider) String() string {
	return fmt.Sprintf("Idemix Provider [%s]", logging.SHA256Base64(p.conf.Ipk))
}

func (p *Provider) EnrollmentID() string {
	return p.conf.Signer.EnrollmentId
}
