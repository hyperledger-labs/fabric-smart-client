/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package idemix

import (
	"github.com/IBM/idemix/bccsp/types"
	msppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

type MSPIdentity struct {
	NymPublicKey types.Key
	Idemix       *Idemix
	Role         *msppb.MSPRole
	OU           *msppb.OrganizationUnit
	// AssociationProof contains cryptographic proof that this identity
	// belongs to the MSP id.provider, i.e., it proves that the pseudonym
	// is constructed from a secret key on which the CA issued a credential.
	AssociationProof []byte
}

func (id *MSPIdentity) GetMSPIdentifier() string {
	return id.Idemix.Name
}

// Validate verifies the identity's association proof against its issuer.
func (id *MSPIdentity) Validate() error {
	return id.verifyProof()
}

func (id *MSPIdentity) Verify(msg, sig []byte) error {
	_, err := id.Idemix.Csp.Verify(
		id.NymPublicKey,
		sig,
		msg,
		&types.IdemixNymSignerOpts{
			IssuerPK: id.Idemix.IssuerPublicKey,
		},
	)
	return err
}

func (id *MSPIdentity) Serialize() ([]byte, error) {
	serialized := &msppb.SerializedIdemixIdentity{}

	raw, err := id.NymPublicKey.Bytes()
	if err != nil {
		return nil, errors.Wrapf(err, "could not serialize nym of identity in MSP [%s]", id.Idemix.Name)
	}
	// This is an assumption on how the underlying idemix implementation work.
	// TODO: change this in future version
	serialized.NymX = raw[:len(raw)/2]
	serialized.NymY = raw[len(raw)/2:]
	ouBytes, err := proto.Marshal(id.OU)
	if err != nil {
		return nil, errors.Wrapf(err, "could not marshal OU of identity in MSP [%s]", id.Idemix.Name)
	}

	roleBytes, err := proto.Marshal(id.Role)
	if err != nil {
		return nil, errors.Wrapf(err, "could not marshal role of identity in MSP [%s]", id.Idemix.Name)
	}

	serialized.Ou = ouBytes
	serialized.Role = roleBytes
	serialized.Proof = id.AssociationProof

	idemixIDBytes, err := proto.Marshal(serialized)
	if err != nil {
		return nil, err
	}

	sID := &msppb.SerializedIdentity{Mspid: id.GetMSPIdentifier(), IdBytes: idemixIDBytes}
	idBytes, err := proto.Marshal(sID)
	if err != nil {
		return nil, errors.Wrapf(err, "could not marshal a SerializedIdentity structure for identity in MSP [%s]", id.Idemix.Name)
	}

	return idBytes, nil
}

func (id *MSPIdentity) verifyProof() error {
	// Verify signature

	valid, err := id.Idemix.Csp.Verify(
		id.Idemix.IssuerPublicKey,
		id.AssociationProof,
		nil,
		&types.IdemixSignerOpts{
			Nym:                 id.NymPublicKey,
			RevocationPublicKey: id.Idemix.RevocationPK,
			Attributes: []types.IdemixAttribute{
				{Type: types.IdemixBytesAttribute, Value: []byte(id.OU.OrganizationalUnitIdentifier)},
				{Type: types.IdemixIntAttribute, Value: GetIdemixRoleFromMSPRole(id.Role)},
				{Type: types.IdemixHiddenAttribute},
				{Type: types.IdemixHiddenAttribute},
			},
			RhIndex:          RHIndex,
			EidIndex:         EIDIndex,
			Epoch:            id.Idemix.Epoch,
			VerificationType: id.Idemix.VerType,
		},
	)
	if err == nil && !valid {
		return errors.New("unexpected condition, an error should be returned for an invalid signature")
	}

	return err
}

type MSPSigningIdentity struct {
	*MSPIdentity
	UserKey types.Key
	NymKey  types.Key
}

func (id *MSPSigningIdentity) Sign(msg []byte) ([]byte, error) {
	// logger.Debugf("Idemix identity %s is signing", id.GetIdentifier())

	sig, err := id.Idemix.Csp.Sign(
		id.UserKey,
		msg,
		&types.IdemixNymSignerOpts{
			Nym:      id.NymKey,
			IssuerPK: id.Idemix.IssuerPublicKey,
		},
	)
	if err != nil {
		return nil, err
	}
	return sig, nil
}
