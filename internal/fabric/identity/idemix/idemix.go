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

type Identity struct {
	Identity           *MSPIdentity
	SerializedIdentity *msppb.SerializedIdentity
}

type Idemix struct {
	Name            string
	Csp             types.BCCSP
	IssuerPublicKey types.Key
	RevocationPK    types.Key
	Epoch           int
	VerType         types.VerificationType
}

// Deserialize deserializes raw, a SerializedIdentity, into an identity of this
// issuer. If c has a Name, the identity's MSP ID must equal it, so a pseudonym
// of this issuer cannot claim another MSP. With checkValidity, the identity's
// credential is verified against the issuer.
func (i *Idemix) Deserialize(raw []byte, checkValidity bool) (*Identity, error) {
	si := &msppb.SerializedIdentity{}
	err := proto.Unmarshal(raw, si)
	if err != nil {
		return nil, errors.Wrap(err, "failed to unmarshal to msp.SerializedIdentity{}")
	}
	if i.Name != "" && si.Mspid != i.Name {
		return nil, errors.Errorf("expected MSP ID [%s], got [%s]", i.Name, si.Mspid)
	}

	serialized := new(msppb.SerializedIdemixIdentity)
	err = proto.Unmarshal(si.IdBytes, serialized)
	if err != nil {
		return nil, errors.Wrap(err, "could not deserialize a SerializedIdemixIdentity")
	}
	if serialized.NymX == nil || serialized.NymY == nil {
		return nil, errors.New("unable to deserialize idemix identity: pseudonym is invalid")
	}

	// Import NymPublicKey
	var rawNymPublicKey []byte
	rawNymPublicKey = append(rawNymPublicKey, serialized.NymX...)
	rawNymPublicKey = append(rawNymPublicKey, serialized.NymY...)
	NymPublicKey, err := i.Csp.KeyImport(
		rawNymPublicKey,
		&types.IdemixNymPublicKeyImportOpts{Temporary: true},
	)
	if err != nil {
		return nil, errors.WithMessage(err, "failed to import nym public key")
	}

	// OU
	ou := &msppb.OrganizationUnit{}
	err = proto.Unmarshal(serialized.Ou, ou)
	if err != nil {
		return nil, errors.Wrap(err, "cannot deserialize the OU of the identity")
	}

	// Role
	role := &msppb.MSPRole{}
	err = proto.Unmarshal(serialized.Role, role)
	if err != nil {
		return nil, errors.Wrap(err, "cannot deserialize the role of the identity")
	}

	id := &MSPIdentity{
		NymPublicKey:     NymPublicKey,
		Idemix:           i,
		Role:             role,
		OU:               ou,
		AssociationProof: serialized.Proof,
	}
	if checkValidity {
		if err := id.Validate(); err != nil {
			return nil, errors.Wrap(err, "cannot deserialize, invalid identity")
		}
	}

	return &Identity{
		Identity:           id,
		SerializedIdentity: si,
	}, nil
}
