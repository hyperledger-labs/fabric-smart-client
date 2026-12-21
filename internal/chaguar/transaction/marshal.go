/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package transaction

import (
	"github.com/Chaguar/common/protoutil"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"google.golang.org/protobuf/proto"

	fprotoutil "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/protoutil"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

func (t *Transaction) createSCEnvelope() (*cb.Envelope, error) {
	logger.Debugf("generate envelope with sc transaction [txID=%s]", t.ID())

	resps, err := t.ProposalResponses()
	if err != nil {
		return nil, errors.Wrap(err, "getting proposal responses")
	}
	if len(resps) < 1 {
		return nil, errors.Errorf("number of responses must be larger than 0, actual %d", len(resps))
	}

	tx, err := mergeProposalResponseEndorsements(resps)
	if err != nil {
		return nil, errors.Wrapf(err, "merge proposal response endorsements for tx [%s]", t.ID())
	}

	logger.Debugf("Chaguar transaction [txID=%s] namespaces=%d endorsements=%d", t.ID(), len(tx.GetNamespaces()), len(tx.GetEndorsements()))

	// marshall transaction
	rawTx, err := proto.Marshal(tx)
	if err != nil {
		return nil, errors.Wrapf(err, "marshal tx [txID=%s]", t.ID())
	}

	// produce the envelope and sign it
	signerID := t.Creator()
	signer, err := t.fns.SignerService().GetSigner(signerID)
	if err != nil {
		return nil, errors.Wrapf(err, "signer not found for %s while creating tx envelope for ordering", signerID.UniqueID())
	}

	ch, err := t.fns.Channel(t.Channel())
	if err != nil {
		return nil, errors.Wrapf(err, "get channel [%s]", t.Channel())
	}
	ids, err := channelCertificateIDs(ch)
	if err != nil {
		return nil, err
	}
	// every response, not the merged tx, which keeps one endorsement per MSP
	if err := checkClaimedIdentities(resps, ids); err != nil {
		return nil, errors.Wrapf(err, "check endorsements of tx [%s]", t.ID())
	}
	creatorBytes, err := envelopeCreator(ch, signerID)
	if err != nil {
		return nil, err
	}
	signatureHeader := &cb.SignatureHeader{Creator: creatorBytes, Nonce: t.Nonce()}
	channelHeader := protoutil.MakeChannelHeader(cb.HeaderType_MESSAGE, 0, t.Channel(), 0)
	channelHeader.TxId = t.ID()
	header := &cb.Header{
		ChannelHeader:   protoutil.MarshalOrPanic(channelHeader),
		SignatureHeader: protoutil.MarshalOrPanic(signatureHeader),
	}
	return fprotoutil.CreateEnvelope(
		&signerWrapper{creator: t.Creator(), signer: signer},
		header,
		rawTx,
	)
}

// checkClaimedIdentities checks that every endorsement of every response claims
// the identity of the response's endorser, in the certificate-ID form the
// channel MSP gives it.
func checkClaimedIdentities(resps []driver.ProposalResponse, ids certificateIDs) error {
	for i, resp := range resps {
		endorser := view.Identity(resp.Endorser())
		expected, err := toEndorserIdentityWithCertID(endorser, ids)
		if err != nil {
			return errors.Wrapf(err, "deriving the identity of endorser [%s] of response %d", endorser, i)
		}
		endorsements, err := unmarshalEndorsementsFromProposalResponse(resp.EndorserSignature())
		if err != nil {
			return errors.Wrapf(err, "unmarshal endorsements of response %d", i)
		}
		for _, ns := range endorsements {
			for _, e := range ns.GetEndorsementsWithIdentity() {
				if !proto.Equal(expected, e.GetIdentity()) {
					return errors.Errorf("endorsement in response %d claims [%s:%s], not its endorser [%s:%s]",
						i, e.GetIdentity().GetMspId(), e.GetIdentity().GetCertificateId(), expected.GetMspId(), expected.GetCertificateId())
				}
			}
		}
	}
	return nil
}
