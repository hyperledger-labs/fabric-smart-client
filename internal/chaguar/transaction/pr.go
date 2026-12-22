/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package transaction

import (
	"encoding/json"
	"encoding/pem"

	"github.com/Chaguar/common/api/applicationpb"
	fmsppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// ProposalResponse wraps a peer.ProposalResponse received from a
// counterparty, before its signature has been verified. Endorsement and
// Response are optional protobuf fields that a syntactically valid message
// can omit, so every accessor below reads them through the generated
// Get*() methods instead of dereferencing the pointers directly.
type ProposalResponse struct {
	pr *pb.ProposalResponse
}

func NewProposalResponseFromResponse(proposalResponse *pb.ProposalResponse) (*ProposalResponse, error) {
	return &ProposalResponse{
		pr: proposalResponse,
	}, nil
}

func NewProposalResponseFromBytes(raw []byte) (*ProposalResponse, error) {
	proposalResponse := &pb.ProposalResponse{}
	if err := proto.Unmarshal(raw, proposalResponse); err != nil {
		return nil, errors.Wrap(err, "unmarshal proposal response")
	}
	return NewProposalResponseFromResponse(proposalResponse)
}

func (p *ProposalResponse) Endorser() []byte {
	return p.pr.GetEndorsement().GetEndorser()
}

func (p *ProposalResponse) Payload() []byte {
	return p.pr.Payload
}

func (p *ProposalResponse) EndorserSignature() []byte {
	return p.pr.GetEndorsement().GetSignature()
}

func (p *ProposalResponse) Results() []byte {
	return p.pr.GetPayload()
}

func (p *ProposalResponse) PR() *pb.ProposalResponse {
	return p.pr
}

func (p *ProposalResponse) ResponseStatus() int32 {
	return p.pr.GetResponse().GetStatus()
}

func (p *ProposalResponse) ResponseMessage() string {
	return p.pr.GetResponse().GetMessage()
}

func (p *ProposalResponse) Bytes() ([]byte, error) {
	raw, err := proto.Marshal(p.pr)
	if err != nil {
		return nil, errors.Wrap(err, "marshal proposal response")
	}
	return raw, nil
}

// Endorses reports whether p endorses tx: when tx has a non-empty ID, p's
// Response.Payload must match it.
func (p *ProposalResponse) Endorses(tx driver.Transaction) error {
	if tx.ID() == "" {
		return nil
	}
	if string(p.pr.GetResponse().GetPayload()) != tx.ID() {
		return errors.Errorf("proposal response does not endorse transaction [%s]", tx.ID())
	}
	return nil
}

// VerifyEndorsement checks that the endorser is an X.509 identity, that the
// response carries exactly one endorsement per namespace, that each endorsement
// claims the endorser's MSP, and that each signature verifies under the verifier
// that provider gives for the endorser. It
// does not check the claimed certificate ID, which needs the channel MSP: the
// transaction checks it when it builds the envelope.
func (p *ProposalResponse) VerifyEndorsement(provider driver.VerifierProvider) error {
	// we first get the verifier for the endorser
	endorser := view.Identity(p.pr.GetEndorsement().GetEndorser())
	v, err := provider.GetVerifier(endorser)
	if err != nil {
		return errors.Wrapf(err, "getting verifier for [%s]", endorser)
	}

	// unmarshal payload to Tx
	var tx applicationpb.Tx
	if err := proto.Unmarshal(p.pr.Payload, &tx); err != nil {
		return errors.Wrapf(err, "unmarshal proposal response payload for [%s]", endorser)
	}

	// unmarshal endorsement signatures for each namespace
	endorsements, err := unmarshalEndorsementsFromProposalResponse(p.EndorserSignature())
	if err != nil {
		return errors.Wrap(err, "unmarshal endorsement signatures")
	}

	// a tx without namespaces carries no signature to check, so it would verify vacuously
	if len(tx.GetNamespaces()) == 0 {
		return errors.Errorf("proposal response from [%s] has no namespaces", endorser)
	}

	// check that we have a signature for each namespace
	if len(tx.GetNamespaces()) != len(endorsements) {
		return errors.New("mismatch number of signatures and namespaces")
	}

	// get the txID from metadata
	txID := string(p.PR().GetResponse().GetPayload())

	sID := &fmsppb.SerializedIdentity{}
	if err := proto.Unmarshal(endorser, sID); err != nil {
		return errors.Wrapf(err, "unmarshal endorser identity [%s]", endorser)
	}
	endorserMSPID := sID.GetMspid()
	if block, _ := pem.Decode(sID.GetIdBytes()); block == nil {
		return errors.Errorf("endorser of MSP [%s] is not an X.509 identity", endorserMSPID)
	}

	// check each namespace signature with the corresponding signature using the endorser verifier
	for idx, ns := range tx.GetNamespaces() {

		digest, err := tx.Namespaces[idx].ASN1Marshal(txID, nil)
		if err != nil {
			return errors.Wrapf(err, "failed asn1 marshal for [txID=%s] [ns=%s]", txID, ns)
		}

		items := endorsements[idx].GetEndorsementsWithIdentity()
		if len(items) == 0 {
			return errors.Errorf("missing endorsement for [txID=%s] [ns=%s]", txID, ns)
		}

		// a single ProposalResponse comes from a single endorsing identity, so
		// exactly one endorsement is expected per namespace (see how
		// EndorseProposalResponseWithIdentity builds it in transaction.go).
		// Anything else is either malformed or an attempt to smuggle extra,
		// unverified entries past this check -- they would otherwise ride
		// along, unverified, into mergeProposalResponseEndorsements.
		if len(items) > 1 {
			return errors.Errorf("expected exactly one endorsement for [txID=%s] [ns=%s], got %d", txID, ns, len(items))
		}

		eid := items[0]

		// the endorsement's claimed MSP must be the MSP of the endorser that
		// produced this proposal response -- otherwise a single
		// malicious/compromised endorser could mislabel its own genuine
		// signature (or an arbitrary one) as having come from a different org.
		// The claimed certificate ID is checked against the channel MSP when
		// the envelope is built (see checkClaimedIdentities).
		if eid.GetIdentity().GetMspId() != endorserMSPID {
			return errors.Errorf("claimed identity does not correspond to endorser for [txID=%s] [ns=%s]: MSP [%s] is not the endorser's MSP [%s]", txID, ns, eid.GetIdentity().GetMspId(), endorserMSPID)
		}

		sig := eid.GetEndorsement()

		// TODO: for threshold-based endorsement we need to first aggregate signatures shares before verifying.

		if err := v.Verify(digest, sig); err != nil {
			return errors.Wrapf(err, "invalid namespace signature for [txID=%s] [ns=%s]", txID, ns)
		}
	}

	return nil
}

func unmarshalEndorsementsFromProposalResponse(raw []byte) ([]*applicationpb.Endorsements, error) {
	var rawEndorsements [][]byte
	if err := json.Unmarshal(raw, &rawEndorsements); err != nil {
		return nil, errors.Wrap(err, "unmarshal serialized endorsements")
	}

	endorsements := make([]*applicationpb.Endorsements, len(rawEndorsements))
	for i, item := range rawEndorsements {
		if len(item) == 0 {
			endorsements[i] = &applicationpb.Endorsements{}
			continue
		}

		e := &applicationpb.Endorsements{}
		if err := proto.Unmarshal(item, e); err != nil {
			return nil, errors.Wrapf(err, "unmarshal endorsement at index %d", i)
		}
		endorsements[i] = e
	}

	return endorsements, nil
}

func marshalEndorsementsForProposalResponse(endorsements []*applicationpb.Endorsements) ([]byte, error) {
	rawEndorsements := make([][]byte, len(endorsements))
	for i, endorsement := range endorsements {
		if endorsement == nil {
			rawEndorsements[i] = nil
			continue
		}

		raw, err := proto.Marshal(endorsement)
		if err != nil {
			return nil, errors.Wrapf(err, "marshal endorsement at index %d", i)
		}
		rawEndorsements[i] = raw
	}

	raw, err := json.Marshal(rawEndorsements)
	if err != nil {
		return nil, errors.Wrap(err, "marshal serialized endorsements")
	}
	return raw, nil
}
