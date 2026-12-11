/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package idemix

import (
	"bytes"

	"github.com/IBM/idemix/bccsp/types"
	msppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/msp"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

type MSPIdentity struct {
	NymPublicKey types.Key
	Idemix       *Idemix
	ID           *msp.IdentityIdentifier
	Role         *msppb.MSPRole
	OU           *msppb.OrganizationUnit
	// AssociationProof contains cryptographic proof that this identity
	// belongs to the MSP id.provider, i.e., it proves that the pseudonym
	// is constructed from a secret key on which the CA issued a credential.
	AssociationProof []byte
	VerificationType types.VerificationType
}

func NewMSPIdentityWithVerType(idemix *Idemix, nymPublicKey types.Key, role *msppb.MSPRole, ou *msppb.OrganizationUnit, proof []byte, verificationType types.VerificationType) (*MSPIdentity, error) {
	id := &MSPIdentity{}
	id.Idemix = idemix
	id.NymPublicKey = nymPublicKey
	id.Role = role
	id.OU = ou
	id.AssociationProof = proof
	id.VerificationType = verificationType

	raw, err := nymPublicKey.Bytes()
	if err != nil {
		return nil, errors.Wrap(err, "failed to marshal nym public key")
	}
	id.ID = &msp.IdentityIdentifier{
		Mspid: idemix.Name,
		Id:    bytes.NewBuffer(raw).String(),
	}

	return id, nil
}

func (id *MSPIdentity) GetMSPIdentifier() string {
	return id.Idemix.Name
}

func (id *MSPIdentity) Validate() error {
	// logger.Debugf("Validating identity %+v", id)
	if id.GetMSPIdentifier() != id.Idemix.Name {
		return errors.New("the supplied identity does not belong to this msp")
	}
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
		return nil, errors.Wrapf(err, "could not serialize nym of identity %s", id.ID)
	}
	// This is an assumption on how the underlying idemix implementation work.
	// TODO: change this in future version
	serialized.NymX = raw[:len(raw)/2]
	serialized.NymY = raw[len(raw)/2:]
	ouBytes, err := proto.Marshal(id.OU)
	if err != nil {
		return nil, errors.Wrapf(err, "could not marshal OU of identity %s", id.ID)
	}

	roleBytes, err := proto.Marshal(id.Role)
	if err != nil {
		return nil, errors.Wrapf(err, "could not marshal role of identity %s", id.ID)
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
		return nil, errors.Wrapf(err, "could not marshal a SerializedIdentity structure for identity %s", id.ID)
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
			VerificationType: id.VerificationType,
		},
	)
	if err == nil && !valid {
		return errors.New("unexpected condition, an error should be returned for an invalid signature")
	}

	return err
}

type MSPSigningIdentity struct {
	*MSPIdentity `json:"-"`
	Cred         []byte
	UserKey      types.Key `json:"-"`
	NymKey       types.Key `json:"-"`
	//nolint:revive // var-naming: renaming this exported struct field is an API break; see follow-up
	EnrollmentId string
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
