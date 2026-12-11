/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import (
	"context"
	"maps"
	"slices"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	msppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

type sbeMetaHandler struct{}

func (*sbeMetaHandler) StoreMeta(ctx context.Context, ns *Namespace, s any, namespace, key string, options *addOutputOptions) error {
	if !options.sbe {
		return nil
	}

	os, ok := s.(Ownable)
	if !ok {
		// Nothing to set
		return nil
	}

	// parse policy
	ep, err := newStateEP(nil)
	if err != nil {
		return errors.Wrap(err, "failed creating new EP state")
	}
	for _, owner := range os.Owners() {
		ep.addOwner(owner)
	}
	policyBytes, err := ep.Policy()
	if err != nil {
		return errors.Wrap(err, "failed creating policy")
	}

	// update meta
	rws, err := ns.RWSet(ctx)
	if err != nil {
		return errors.Wrap(err, "failed getting rw set")
	}

	meta, err := rws.GetStateMetadata(ctx, namespace, key, driver.FromIntermediate)
	if err != nil {
		return errors.Wrap(err, "failed getting metadata")
	}
	if len(meta) == 0 {
		meta = map[string][]byte{}
	}
	meta[pb.MetaDataKeys_VALIDATION_PARAMETER.String()] = policyBytes
	err = rws.SetStateMetadata(ctx, namespace, key, meta)
	if err != nil {
		return errors.Wrap(err, "failed setting metadata")
	}

	return nil
}

// stateEP implements the KeyEndorsementPolicy
type stateEP struct {
	orgs       map[string]msppb.MSPRole_MSPRoleType
	identities []view.Identity
}

// newStateEP constructs a state-based endorsement policy from a given
// serialized EP byte array. If the byte array is empty, a new EP is created.
func newStateEP(policy []byte) (*stateEP, error) {
	s := &stateEP{
		orgs:       make(map[string]msppb.MSPRole_MSPRoleType),
		identities: []view.Identity{},
	}
	if policy != nil {
		spe := &cb.SignaturePolicyEnvelope{}
		if err := proto.Unmarshal(policy, spe); err != nil {
			return nil, errors.Errorf("error unmarshaling to SignaturePolicy: %s", err)
		}

		err := s.setMSPIDsFromSP(spe)
		if err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Policy returns the endorsement policy as bytes
func (s *stateEP) Policy() ([]byte, error) {
	spe, err := s.policyFromMSPIDs()
	if err != nil {
		return nil, errors.Wrap(err, "failed building policy")
	}
	logger.Debugf("StateEP Policy [\n%s\n]", spe.String())
	spBytes, err := proto.Marshal(spe)
	if err != nil {
		return nil, errors.Wrap(err, "failed marshalling policy")
	}
	return spBytes, nil
}

func (s *stateEP) addOwner(owner view.Identity) {
	logger.Debugf("SBE Adding Owner [%s]", string(owner))
	s.identities = append(s.identities, owner)
}

func (s *stateEP) setMSPIDsFromSP(sp *cb.SignaturePolicyEnvelope) error {
	// iterate over the identities in this envelope
	for _, identity := range sp.Identities {
		// this implementation only supports the ROLE type
		if identity.PrincipalClassification == msppb.MSPPrincipal_ROLE {
			msprole := &msppb.MSPRole{}
			err := proto.Unmarshal(identity.Principal, msprole)
			if err != nil {
				return errors.Errorf("error unmarshaling msp principal: %s", err)
			}
			s.orgs[msprole.GetMspIdentifier()] = msprole.GetRole()
		}
	}
	return nil
}

// listOrgs returns an array of channel orgs that are required to endorse changes
func (s *stateEP) listOrgs() []string {
	return slices.Sorted(maps.Keys(s.orgs))
}

func (s *stateEP) policyFromMSPIDs() (*cb.SignaturePolicyEnvelope, error) {
	mspids := s.listOrgs()
	identities := s.identities

	principals := make([]*msppb.MSPPrincipal, len(mspids)+len(identities))
	sigspolicy := make([]*cb.SignaturePolicy, len(mspids)+len(identities))
	i := 0
	for _, id := range mspids {
		principal, err := proto.Marshal(
			&msppb.MSPRole{
				Role:          s.orgs[id],
				MspIdentifier: id,
			},
		)
		if err != nil {
			return nil, err
		}
		principals[i] = &msppb.MSPPrincipal{
			PrincipalClassification: msppb.MSPPrincipal_ROLE,
			Principal:               principal,
		}
		sigspolicy[i] = &cb.SignaturePolicy{
			Type: &cb.SignaturePolicy_SignedBy{
				SignedBy: int32(i),
			},
		}
		i++
	}

	for _, id := range identities {
		principals[i] = &msppb.MSPPrincipal{
			PrincipalClassification: msppb.MSPPrincipal_IDENTITY,
			Principal:               id,
		}
		sigspolicy[i] = &cb.SignaturePolicy{
			Type: &cb.SignaturePolicy_SignedBy{
				SignedBy: int32(i),
			},
		}
		i++
	}

	// create the policy: it requires exactly 1 signature from all of the principals
	p := &cb.SignaturePolicyEnvelope{
		Version: 0,
		Rule: &cb.SignaturePolicy{
			Type: &cb.SignaturePolicy_NOutOf_{
				NOutOf: &cb.SignaturePolicy_NOutOf{
					N:     int32(len(sigspolicy)),
					Rules: sigspolicy,
				},
			},
		},
		Identities: principals,
	}
	return p, nil
}
