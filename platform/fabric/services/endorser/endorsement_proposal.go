/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package endorser

import (
	"context"
	"encoding/json"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fabricpb"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/session"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint"
)

// EndorsementsOnProposalTransaction models a transaction on which to collect endorsements on the transaction's proposal
//
// Implemented by FSC only; methods may be added in minor releases.
type EndorsementsOnProposalTransaction interface {
	Network() string
	// EndorseProposalResponseWithIdentity adds id's endorsement of the transaction's read-write
	// set.
	EndorseProposalResponseWithIdentity(ctx context.Context, id view.Identity) error
	ProposalResponses() ([][]byte, error)
	FabricNetworkService() *fabric.NetworkService
}

// response is the JSON object endorsementsOnProposalResponderView answers with for a
// transaction whose driver registers no transaction format; for any other it answers with an
// EndorsementResponse. Receivers read both.
type response struct {
	ProposalResponses [][]byte
}

type answer struct {
	prs   [][]byte
	err   error
	party view.Identity
}

// defaultParallelEndorsementTimeout is the timeout applied when none has been configured via
// WithTimeout. It matters beyond just the final receive step: session establishment and
// sending the proposal to each party (both done inside collectEndorsement, before its own
// receive-timeout kicks in) are not otherwise bounded, so an unresponsive or malicious party
// could park its goroutine indefinitely and, with it, this view's wait on answerChannel.
// See parallelEndorsementDeadlineGrace for how the timeout maps onto the two deadlines.
const defaultParallelEndorsementTimeout = 30 * time.Second

// parallelEndorsementDeadlineGrace is how much longer the aggregate deadline runs than the
// per-party receive timeout that collectEndorsement arms with the configured timeout. Without
// it the two expire together and the select in Call picks between them at random, so a silent
// party is reported as often by the generic aggregate error as by the per-party one that names
// it. The grace lets the per-party timeout land first, leaving the aggregate deadline as what
// it is meant to be: the backstop for the session setup and send steps, which nothing else
// bounds.
//
// The practical consequence is that the configured timeout bounds each party individually,
// and the initiator gives up after timeout+grace overall rather than at timeout exactly. The
// grace is a fixed amount, not a fraction, so it is negligible next to the default timeout but
// dominates a caller-configured one in the tens of milliseconds.
const parallelEndorsementDeadlineGrace = 500 * time.Millisecond

// ParallelCollectEndorsementsOnProposalView asks every party at once to endorse the proposal
// of a transaction and collects their endorsements; WithTimeout bounds the wait. Create it
// with [NewParallelCollectEndorsementsOnProposalView]; the zero value is not usable.
type ParallelCollectEndorsementsOnProposalView struct {
	tx      *Transaction
	parties []view.Identity

	timeout time.Duration
}

// NewParallelCollectEndorsementsOnProposalView returns a view that asks all parties at once to
// endorse the proposal of tx. As [NewCollectEndorsementsView] does, it reaches a party over the
// session viewCtx.GetSession(viewCtx.Initiator(), party) returns, reusing one the initiator view
// opened earlier.
func NewParallelCollectEndorsementsOnProposalView(tx *Transaction, parties ...view.Identity) *ParallelCollectEndorsementsOnProposalView {
	return &ParallelCollectEndorsementsOnProposalView{tx: tx, parties: parties}
}

// Call collects the endorsements into the transaction and returns it.
func (c *ParallelCollectEndorsementsOnProposalView) Call(viewCtx view.Context) (any, error) {
	// send Transaction to each party and wait for their responses
	if err := RequireChannelKey(viewCtx.Context(), c.tx.Transaction); err != nil {
		return nil, err
	}
	stateRaw, err := c.tx.Bytes()
	if err != nil {
		return nil, err
	}
	stateRaw, err = WireBytes(c.tx, stateRaw)
	if err != nil {
		return nil, errors.WithMessage(err, "failed encoding transaction")
	}
	answerChannel := make(chan *answer, len(c.parties))

	timeout := c.timeout
	if timeout <= 0 {
		timeout = defaultParallelEndorsementTimeout
	}

	logger.DebugfContext(viewCtx.Context(), "Collect endorsements from %d parties for TX [%s]", len(c.parties), c.tx.ID())
	for _, party := range c.parties {
		go c.collectEndorsement(viewCtx, party, stateRaw, timeout, answerChannel)
	}

	fns, err := fabric.GetFabricNetworkService(viewCtx, c.tx.Network())
	if err != nil {
		return nil, errors.WithMessagef(err, "fabric network service [%s] not found", c.tx.Network())
	}
	tm := fns.TransactionManager()

	ch, err := fns.Channel(c.tx.Channel())
	if err != nil {
		return nil, errors.Wrapf(err, "failed getting channel [%s:%s]", c.tx.Network(), c.tx.Channel())
	}
	vProviders := []driver.VerifierProvider{ch.MSPManager()}

	deadline := time.NewTimer(timeout + parallelEndorsementDeadlineGrace)
	defer deadline.Stop()

	for i := 0; i < len(c.parties); i++ {
		logger.DebugfContext(viewCtx.Context(), "Wait for endorsement")
		var a *answer
		select {
		case a = <-answerChannel:
		case <-deadline.C:
			return nil, errors.Errorf("timeout waiting for endorsement from [%d] parties", len(c.parties)-i)
		}
		logger.DebugfContext(viewCtx.Context(), "Received endorsement")
		if a.err != nil {
			return nil, errors.Wrapf(a.err, "got failure from [%s]", a.party.String())
		}

		logger.Debugf("answer from [%s] contains [%d] responses, adding them", a.party, len(a.prs))

		for _, pr := range a.prs {
			logger.DebugfContext(viewCtx.Context(), "New proposal from bytes")
			proposalResponse, err := tm.NewProposalResponseFromBytes(pr)
			if err != nil {
				return nil, errors.Wrap(err, "failed unmarshalling received proposal response")
			}

			endorserID := view.Identity(proposalResponse.Endorser())
			if !endorserID.Equal(a.party) {
				endpoints, err := endpoint.GetService(viewCtx)
				if err != nil {
					return nil, err
				}
				if !endpoints.IsBoundTo(viewCtx.Context(), endorserID, a.party) {
					return nil, errors.Errorf("invalid endorsement, expected one signed by [%s]", a.party.String())
				}
			}

			verified := false
			for _, provider := range vProviders {
				if err := proposalResponse.VerifyEndorsement(provider); err == nil {
					verified = true
					break
				}
			}
			if !verified {
				return nil, errors.Errorf("failed to verify signature for party [%s]", a.party.String())
			}
			if err := proposalResponse.Endorses(c.tx.Transaction); err != nil {
				return nil, errors.Wrapf(err, "received proposal response for wrong transaction from party [%s]", a.party.String())
			}

			logger.DebugfContext(viewCtx.Context(), "Appended proposal")
			err = c.tx.AppendProposalResponse(proposalResponse)
			if err != nil {
				return nil, errors.Wrapf(err, "failed appending response from [%s]", a.party.String())
			}
		}
	}
	return c.tx, nil
}

// WithTimeout sets how long each contacted party has to answer. Call gives up on the
// collection as a whole after timeout+parallelEndorsementDeadlineGrace, so that a party that
// answers nothing is reported by name rather than by the generic aggregate error; see
// parallelEndorsementDeadlineGrace. A timeout of zero or less selects
// defaultParallelEndorsementTimeout.
func (c *ParallelCollectEndorsementsOnProposalView) WithTimeout(timeout time.Duration) *ParallelCollectEndorsementsOnProposalView {
	c.timeout = timeout
	return c
}

func (c *ParallelCollectEndorsementsOnProposalView) collectEndorsement(
	viewCtx view.Context,
	party view.Identity,
	raw []byte,
	timeout time.Duration,
	answerChan chan *answer,
) {
	defer logger.Debugf("Received answer for endorsement of TX [%s] from [%v]", c.tx.ID(), party)
	s, err := session.NewJSON(viewCtx, viewCtx.Initiator(), party)
	if err != nil {
		answerChan <- &answer{err: err, party: party}
		return
	}
	// Wait to receive a Transaction back
	logger.Debugf("Send transaction for TX [%s] signing to [%v]", c.tx.ID(), party)
	err = s.SendRaw(viewCtx.Context(), raw)
	logger.Debugf("Successfully sent transaction for TX [%s] signing to [%v]", c.tx.ID(), party)
	if err != nil {
		answerChan <- &answer{err: err, party: party}
		return
	}
	reply, err := s.ReceiveRawWithTimeout(viewCtx.Context(), timeout)
	var prs [][]byte
	if err == nil {
		prs, err = decodeResponses(reply)
	}
	if err != nil {
		answerChan <- &answer{err: err, party: party}
		return
	}
	answerChan <- &answer{prs: prs, party: party}
}

type endorsementsOnProposalResponderView struct {
	tx         EndorsementsOnProposalTransaction
	identities []view.Identity
}

// NewEndorsementOnProposalResponderView returns the responder view that adds the endorsement
// of tx's read-write set by each of identities, or by the default identity if identities is
// empty, and sends all of tx's proposal responses back on the session. It returns tx.
func NewEndorsementOnProposalResponderView(tx EndorsementsOnProposalTransaction, identities ...view.Identity) view.View {
	return &endorsementsOnProposalResponderView{tx: tx, identities: identities}
}

func (v *endorsementsOnProposalResponderView) Call(viewCtx view.Context) (any, error) {
	if len(v.identities) == 0 {
		fns, err := fabric.GetFabricNetworkService(viewCtx, v.tx.Network())
		if err != nil {
			return nil, errors.WithMessagef(err, "fabric network service [%s] not found", v.tx.Network())
		}
		v.identities = []view.Identity{fns.IdentityProvider().DefaultIdentity()}
	}

	for _, id := range v.identities {
		logger.Debugf("endorse proposal response with [%s]", id)
		err := v.tx.EndorseProposalResponseWithIdentity(viewCtx.Context(), id)
		if err != nil {
			return nil, err
		}
	}

	prs, err := v.tx.ProposalResponses()
	if err != nil {
		return nil, err
	}
	logger.Debugf("number of endorse proposal response produced [%d], send them back", len(prs))

	// Send the proposal responses back, as protobuf if the driver registers a transaction format.
	sess := viewCtx.Session()
	var raw []byte
	if sendsEnvelope(v.tx) {
		raw, err = proto.Marshal(&fabricpb.EndorsementResponse{ProposalResponses: prs})
	} else {
		raw, err = json.Marshal(&response{ProposalResponses: prs})
	}
	if err != nil {
		return nil, errors.Wrap(err, "failed marshalling endorsement response")
	}
	err = sess.Send(viewCtx.Context(), raw)
	if err != nil {
		return nil, err
	}
	return v.tx, nil
}
