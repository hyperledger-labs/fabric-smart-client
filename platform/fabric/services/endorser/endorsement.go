/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package endorser

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fabricpb"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rejection"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/session"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/security"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type collectEndorsementsView struct {
	tx      *Transaction
	parties []view.Identity
}

func (c *collectEndorsementsView) Call(viewCtx view.Context) (any, error) {
	// Prepare verifiers
	ch, err := c.tx.FabricNetworkService().Channel(c.tx.Channel())
	if err != nil {
		return nil, errors.Wrapf(err, "failed getting channel [%s:%s]", c.tx.Network(), c.tx.Channel())
	}
	vProviders := append(slices.Clone(c.tx.verifierProviders), driver.VerifierProvider(ch.MSPManager()))

	// Get results to send
	logger.DebugfContext(viewCtx.Context(), "Get results to send")
	res, err := c.tx.Results(viewCtx.Context())
	if err != nil {
		return nil, errors.Wrap(err, "failed getting tx results")
	}

	// Contact sequentially all parties.
	logger.DebugfContext(viewCtx.Context(), "Collect Endorsements from [%d] parties [%v]", len(c.parties), c.parties)
	for _, party := range c.parties {
		logger.DebugfContext(viewCtx.Context(), "Collect Endorsements On Simulation from [%s]", party)

		var err error
		if viewCtx.IsMe(party) {
			logger.DebugfContext(viewCtx.Context(), "This is me %s, endorse locally.", party)
			// Endorse it
			err = c.tx.EndorseWithIdentity(viewCtx.Context(), party)
			if err != nil {
				return nil, errors.Wrap(err, "failed endorsing transaction")
			}
			continue
		}

		if err := RequireChannelKey(viewCtx.Context(), c.tx.Transaction); err != nil {
			return nil, err
		}
		var txRaw []byte
		logger.DebugfContext(viewCtx.Context(), "Get transaction bytes")
		txRaw, err = c.tx.Bytes()
		if err != nil {
			return nil, errors.Wrap(err, "failed marshalling transaction content")
		}

		logger.DebugfContext(viewCtx.Context(), "Get session with party")
		s, err := viewCtx.GetSession(viewCtx.Initiator(), party)
		if err != nil {
			return nil, errors.Wrap(err, "failed getting session")
		}
		txRaw, err = WireBytes(c.tx, txRaw)
		if err != nil {
			return nil, errors.WithMessage(err, "failed encoding transaction")
		}

		// Get a channel to receive the answer
		logger.DebugfContext(viewCtx.Context(), "Start receiving from party")
		ch := s.Receive()

		// Send transaction
		logger.DebugfContext(viewCtx.Context(), "Send raw transaction to party")
		err = s.Send(viewCtx.Context(), txRaw)
		if err != nil {
			return nil, errors.Wrap(err, "failed sending transaction content")
		}

		timeout := time.NewTimer(time.Minute)

		logger.DebugfContext(viewCtx.Context(), "Wait for transaction")
		// Wait for the answer
		var msg *view.Message
		select {
		case m, ok := <-ch:
			timeout.Stop()
			if !ok {
				return nil, &textError{msg: fmt.Sprintf("session to party %s closed", party), err: session.ErrClosed}
			}
			msg = m
		case <-viewCtx.Context().Done():
			timeout.Stop()
			return nil, errors.Wrapf(viewCtx.Context().Err(), "stopped waiting for party %s", party)
		case <-timeout.C:
			timeout.Stop()
			return nil, &textError{msg: fmt.Sprintf("Timeout from party %s", party), err: context.DeadlineExceeded}
		}
		logger.DebugfContext(viewCtx.Context(), "Received transaction from party")
		if msg.Status == view.ERROR {
			return nil, replyError(msg)
		}

		logger.Debugf("got response from party [%s]", party)

		responses, err := decodeResponses(msg.Payload)
		if err != nil {
			return nil, err
		}

		found := false
		fns, err := fabric.GetFabricNetworkService(viewCtx, c.tx.Network())
		if err != nil {
			return nil, errors.WithMessagef(err, "fabric network service [%s] not found", c.tx.Network())
		}
		tm := fns.TransactionManager()
		for _, response := range responses {
			logger.DebugfContext(viewCtx.Context(), "Parse proposal response")
			proposalResponse, err := tm.NewProposalResponseFromBytes(response)
			if err != nil {
				return nil, errors.Wrap(err, "failed unmarshalling received proposal response")
			}

			endorser := view.Identity(proposalResponse.Endorser())

			// Check the validity of the response
			logger.DebugfContext(viewCtx.Context(), "Check response validity")
			if endorser.Equal(party) {
				found = true
			} else {
				endpoints, err := endpoint.GetService(viewCtx)
				if err != nil {
					return nil, err
				}
				found = found || endpoints.IsBoundTo(viewCtx.Context(), endorser, party)
			}

			// TODO: check the verifier providers, if any
			verified := false
			logger.DebugfContext(viewCtx.Context(), "Start verification with providers")
			for _, provider := range vProviders {
				logger.DebugfContext(viewCtx.Context(), "Verify endorsement")
				err := proposalResponse.VerifyEndorsement(provider)
				if err == nil {
					logger.DebugfContext(viewCtx.Context(), "endorsement [%s] is valid", endorser)
					verified = true
					break
				}
				logger.DebugfContext(viewCtx.Context(), "endorsement [%s] is invalid, reason [%s]", endorser, err)
			}
			if !verified {
				return nil, errors.Errorf("failed to verify signature for party [%s][%s]", endorser.String(), string(endorser))
			}
			if err := proposalResponse.Endorses(c.tx.Transaction); err != nil {
				return nil, errors.Wrapf(err, "received proposal response for wrong transaction from party [%s]", party)
			}
			// Check the content of the response
			// Now results can be equal to what this node has proposed or different
			if !bytes.Equal(res, proposalResponse.Results()) {
				return nil, errors.New("received different results")
			}

			logger.DebugfContext(viewCtx.Context(), "append response from party [%s]", party)
			err = c.tx.AppendProposalResponse(proposalResponse)
			logger.DebugfContext(viewCtx.Context(), "Appended proposal response")
			if err != nil {
				return nil, errors.Wrap(err, "failed appending received proposal response")
			}
		}

		if !found {
			return nil, errors.Errorf("invalid endorsement, expected one signed by [%s]", party.String())
		}
	}
	return c.tx, nil
}

// replyError returns the error for msg, an error reply from a party. Its text is the payload.
// For a rejection, such as a draining or busy node, it wraps session.ErrRejected and the
// reason's sentinel, as session.RejectionError does; any other reply wraps nothing.
func replyError(msg *view.Message) error {
	return &textError{msg: string(msg.Payload), err: session.RejectionError(msg)}
}

// textError is an error whose text is msg and that wraps err, so that errors.Is matches err
// while the text stays msg.
type textError struct {
	msg string
	err error
}

func (e *textError) Error() string { return e.msg }

func (e *textError) Unwrap() error { return e.err }

// NewCollectEndorsementsView returns a view that endorses tx with each of parties in turn:
// locally for an identity of this node, and otherwise by sending tx to the party and waiting
// up to a minute for its endorsement. It stops at the first party that fails, and a caller can
// match the error with errors.Is:
//   - session.ErrRejected and the rejection's sentinel, such as session.ErrDraining,
//     session.ErrBusy or session.ErrUnknownView, when the party rejected the session;
//   - a refusal from session.NewRefusal when the party's responder failed with it;
//   - session.ErrClosed when the session closed before the party answered;
//   - context.DeadlineExceeded when the party did not answer within the minute, and the
//     context's error when the view's context ended first;
//   - the send's error, such as a dial error, when tx could not be sent.
//
// Any other failure, such as an error reply that is not a rejection or an endorsement that
// does not verify, wraps none of these. Each endorsement is added to tx as soon as it
// verifies, and a failure does not remove those added before it; a party that fails before
// its reply verifies adds nothing.
//
// tx goes to a party over the session that viewCtx.GetSession(viewCtx.Initiator(), party)
// returns. A session the initiator view opened to the party earlier in the same view context
// is reused, so the party's responder receives tx on that session after the messages already
// exchanged. Without one, a new session reaches the responder registered for the initiator's
// type, or for the protocol name the initiator declares.
func NewCollectEndorsementsView(tx *Transaction, parties ...view.Identity) view.View {
	return &collectEndorsementsView{tx: tx, parties: parties}
}

type endorseView struct {
	tx         *Transaction
	identities []view.Identity
}

func (v *endorseView) Call(viewCtx view.Context) (any, error) {
	if len(v.identities) == 0 {
		fns, err := fabric.GetFabricNetworkService(viewCtx, v.tx.Network())
		if err != nil {
			return nil, errors.WithMessagef(err, "fabric network service [%s] not found", v.tx.Network())
		}
		v.identities = []view.Identity{fns.IdentityProvider().DefaultIdentity()}
	}

	// The transaction may come from the remote peer; check it before signing or storing it.
	if err := checkReceived(viewCtx, sessionCaller(viewCtx), v.tx.Transaction); err != nil {
		return nil, err
	}

	var responses [][]byte
	for _, id := range v.identities {
		err := v.tx.EndorseWithIdentity(viewCtx.Context(), id)
		if err != nil {
			return nil, err
		}

		pr, err := v.tx.ProposalResponse()
		if err != nil {
			return nil, err
		}
		responses = append(responses, pr)
	}

	txRaw, err := v.tx.Bytes()
	if err != nil {
		return nil, errors.Wrap(err, "failed marshalling tx")
	}
	ch, err := v.tx.FabricNetworkService().Channel(v.tx.Channel())
	if err != nil {
		return nil, errors.WithMessagef(err, "failed getting channel [%s]", v.tx.Channel())
	}
	err = ch.Vault().StoreTransaction(viewCtx.Context(), v.tx.ID(), txRaw)
	if errors.Is(err, vstore.ErrConflict) {
		security.GetRejections(viewCtx).Report(viewCtx.Context(), security.Rejection{Kind: rejection.KindStoreConflict, Peer: sessionCaller(viewCtx), Ref: v.tx.ID(), Reason: "a different transaction is stored under this txID"})
	}
	if err != nil {
		return nil, errors.WithMessagef(err, "failed storing tx env [%s]", v.tx.ID())
	}

	// Send the proposal responses back, as protobuf if the driver registers a transaction format.
	sess := viewCtx.Session()
	var raw []byte
	if sendsEnvelope(v.tx) {
		raw, err = proto.Marshal(&fabricpb.EndorsementResponse{ProposalResponses: responses})
	} else {
		raw, err = json.Marshal(responses)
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

// NewEndorseView returns the responder view that endorses tx, received from the session's
// caller, with each of ids, or with the default identity if ids is empty, stores tx in the
// vault, and sends the proposal responses back on the session. It returns tx.
func NewEndorseView(tx *Transaction, ids ...view.Identity) view.View {
	return &endorseView{tx: tx, identities: ids}
}
