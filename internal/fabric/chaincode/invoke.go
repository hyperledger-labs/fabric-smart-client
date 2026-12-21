/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package chaincode

import (
	"bytes"
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/peerclient"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/protoutil"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/transaction"
	"github.com/hyperledger-labs/fabric-smart-client/internal/retry"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

type Invoke struct {
	Chaincode                *Chaincode
	TxID                     driver.TxIDComponents
	SignerIdentity           view.Identity
	ChaincodeName            string
	ChaincodeVersion         string
	TransientMap             map[string][]byte
	EndorsersMSPIDs          []string
	ImplicitCollectionMSPIDs []string
	EndorsersFromMyOrg       bool
	EndorsersByConnConfig    []*grpcconn.ConnectionConfig
	Function                 string
	Args                     []any
	MatchEndorsementPolicy   bool
	NumRetries               int
	RetrySleep               time.Duration
}

func NewInvoke(chaincode *Chaincode, function string, args ...any) *Invoke {
	return &Invoke{
		Chaincode:     chaincode,
		ChaincodeName: chaincode.name,
		Function:      function,
		Args:          args,
		NumRetries:    int(chaincode.NumRetries),
		RetrySleep:    chaincode.RetrySleep,
	}
}

func (i *Invoke) Endorse(ctx context.Context) (driver.Envelope, error) {
	for j := 0; j < i.NumRetries; j++ {
		res, err := i.doEndorse(ctx)
		if err != nil {
			if j+1 >= i.NumRetries {
				return nil, err
			}
			if werr := i.waitToRetry(ctx); werr != nil {
				return nil, errors.Join(werr, err)
			}
			continue
		}
		return res, nil
	}
	return nil, errors.New("failed to perform endorse")
}

func (i *Invoke) doEndorse(ctx context.Context) (driver.Envelope, error) {
	_, prop, responses, signer, err := i.prepare(ctx, false)
	if err != nil {
		return nil, err
	}

	proposalResp := responses[0]
	if proposalResp == nil {
		return nil, errors.New("error during query: received nil proposal response")
	}

	// assemble a signed transaction (it's an Envelope message)
	env, err := protoutil.CreateSignedTx(prop, signer, responses...)
	if err != nil {
		return nil, errors.WithMessage(err, "could not assemble transaction")
	}

	return transaction.NewEnvelopeFromEnv(env)
}

func (i *Invoke) Query(ctx context.Context) ([]byte, error) {
	for j := 0; j < i.NumRetries; j++ {
		res, err := i.doQuery(ctx)
		if err != nil {
			if j+1 >= i.NumRetries {
				return nil, err
			}
			if werr := i.waitToRetry(ctx); werr != nil {
				return nil, errors.Join(werr, err)
			}
			continue
		}
		return res, nil
	}
	return nil, errors.New("failed to perform query")
}

func (i *Invoke) doQuery(ctx context.Context) ([]byte, error) {
	_, _, responses, _, err := i.prepare(ctx, !i.MatchEndorsementPolicy)
	if err != nil {
		return nil, err
	}

	if err := checkQueryResponses(responses); err != nil {
		return nil, err
	}
	return responses[0].Response.Payload, nil
}

// checkQueryResponses returns an error unless there is at least one response,
// every response is endorsed, and all agree on status, message and payload. The
// error names a response by its index, never by its payload. For a response
// without endorsement it carries the peer's status and message, which callers
// match: Fabric's qscc reports an unknown transaction as `no such transaction
// ID [<txID>]`.
func checkQueryResponses(responses []*pb.ProposalResponse) error {
	if len(responses) == 0 {
		return errors.New("endorsement failure during query: no responses")
	}
	for i, r := range responses {
		switch {
		case r == nil:
			return errors.Errorf("endorsement failure during query: response [%d] is nil", i)
		case r.Response == nil:
			return errors.Errorf("endorsement failure during query: response [%d] has no response", i)
		case r.Endorsement == nil:
			// A peer that fails the query sends no endorsement; its message says why.
			return errors.Errorf("endorsement failure during query: response [%d] has no endorsement: status [%d], message [%s]",
				i, r.Response.Status, r.Response.Message)
		}
		first := responses[0].Response
		switch {
		case !bytes.Equal(r.Response.Payload, first.Payload):
			return errors.Errorf("endorsement failure during query: response [%d] payload does not match response [0]", i)
		case r.Response.Status != first.Status:
			return errors.Errorf("endorsement failure during query: response [%d] status does not match response [0]", i)
		case r.Response.Message != first.Message:
			return errors.Errorf("endorsement failure during query: response [%d] message does not match response [0]", i)
		}
	}
	return nil
}

func (i *Invoke) Submit(ctx context.Context) (string, []byte, error) {
	for j := 0; j < i.NumRetries; j++ {
		txID, res, err := i.doSubmit(ctx)
		if err != nil {
			if j+1 >= i.NumRetries {
				return "", nil, err
			}
			if werr := i.waitToRetry(ctx); werr != nil {
				return "", nil, errors.Join(werr, err)
			}
			continue
		}
		return txID, res, nil
	}
	return "", nil, errors.New("failed to perform submit")
}

func (i *Invoke) doSubmit(ctx context.Context) (string, []byte, error) {
	txID, prop, responses, signer, err := i.prepare(ctx, false)
	if err != nil {
		return "", nil, err
	}

	proposalResp := responses[0]
	if proposalResp == nil {
		return "", nil, errors.New("error during query: received nil proposal response")
	}

	// assemble a signed transaction (it's an Envelope message)
	env, err := protoutil.CreateSignedTx(prop, signer, responses...)
	if err != nil {
		return txID, proposalResp.GetResponse().GetPayload(), errors.WithMessage(err, "could not assemble transaction")
	}

	// Broadcast envelope and wait for finality
	err = i.broadcast(ctx, txID, env)
	if err != nil {
		return "", nil, err
	}

	return txID, proposalResp.GetResponse().GetPayload(), nil
}

// waitToRetry waits RetrySleep before the next attempt of Endorse, Query or Submit. It
// returns early, with an error wrapping the context's error, when the invocation's
// context ends first.
func (i *Invoke) waitToRetry(ctx context.Context) error {
	if err := retry.Sleep(ctx, i.RetrySleep); err != nil {
		return errors.Wrap(err, "stopped retrying chaincode invocation")
	}
	return nil
}

func (i *Invoke) WithTransientEntry(k string, v any) (driver.ChaincodeInvocation, error) {
	if i.TransientMap == nil {
		i.TransientMap = map[string][]byte{}
	}
	b, err := i.toBytes(v)
	if err != nil {
		return nil, errors.WithMessage(err, "error converting transient entry to bytes")
	}
	i.TransientMap[k] = b
	return i, nil
}

func (i *Invoke) WithEndorsersByMSPIDs(mspIDs ...string) driver.ChaincodeInvocation {
	i.EndorsersMSPIDs = mspIDs
	return i
}

func (i *Invoke) WithEndorsersFromMyOrg() driver.ChaincodeInvocation {
	i.EndorsersFromMyOrg = true
	return i
}

func (i *Invoke) WithMatchEndorsementPolicy() driver.ChaincodeInvocation {
	i.MatchEndorsementPolicy = true
	return i
}

func (i *Invoke) WithSignerIdentity(id view.Identity) driver.ChaincodeInvocation {
	i.SignerIdentity = id
	return i
}

func (i *Invoke) WithEndorsersByConnConfig(ccs ...*grpcconn.ConnectionConfig) driver.ChaincodeInvocation {
	i.EndorsersByConnConfig = ccs
	return i
}

func (i *Invoke) WithImplicitCollections(mspIDs ...string) driver.ChaincodeInvocation {
	i.ImplicitCollectionMSPIDs = mspIDs
	return i
}

func (i *Invoke) WithTxID(id driver.TxIDComponents) driver.ChaincodeInvocation {
	i.TxID = id
	return i
}

func (i *Invoke) WithNumRetries(numRetries uint) driver.ChaincodeInvocation {
	i.NumRetries = int(numRetries)
	return i
}

func (i *Invoke) WithRetrySleep(duration time.Duration) driver.ChaincodeInvocation {
	i.RetrySleep = duration
	return i
}

func (i *Invoke) prepare(ctx context.Context, query bool) (string, *pb.Proposal, []*pb.ProposalResponse, view.SerializableSigner, error) {
	var endorsers []endorser
	defer func() {
		for _, e := range endorsers {
			e.client.Close()
		}
	}()

	if i.SignerIdentity.IsNone() {
		return "", nil, nil, nil, errors.New("no invoker specified")
	}
	if len(i.ChaincodeName) == 0 {
		return "", nil, nil, nil, errors.New("no chaincode specified")
	}

	// load endorsers
	var discoveredPeers []driver.DiscoveredPeer
	var discovery *Discovery
	switch {
	case len(i.EndorsersByConnConfig) != 0:
		// get a peer client for each connection config; the peers form one group
		for _, config := range i.EndorsersByConnConfig {
			peerClient, err := i.Chaincode.Services.PeerClient(*config)
			if err != nil {
				return "", nil, nil, nil, err
			}
			endorsers = append(endorsers, endorser{client: peerClient})
		}
	default:
		if i.EndorsersFromMyOrg && len(i.EndorsersMSPIDs) == 0 {
			// retrieve invoker's MSP-ID
			invokerMSPID, err := i.Chaincode.MSPProvider.MSPManager().DeserializeIdentity(i.SignerIdentity)
			if err != nil {
				return "", nil, nil, nil, errors.WithMessage(err, "failed to deserializer the invoker identity")
			}
			i.EndorsersMSPIDs = []string{invokerMSPID.GetMSPIdentifier()}
		}

		// discover
		var err error
		discovery = NewDiscovery(
			i.Chaincode,
		)
		discovery.WithFilterByMSPIDs(
			i.EndorsersMSPIDs...,
		).WithImplicitCollections(
			i.ImplicitCollectionMSPIDs...,
		)
		if query {
			discovery.WithForQuery()
		}
		peers, err := discovery.Call(ctx)
		if err != nil {
			return "", nil, nil, nil, err
		}
		discoveredPeers = peers
	}

	// get a peer client for all discovered peers
	discovered, err := i.peerEndorsers(discoveredPeers, nil)
	endorsers = append(endorsers, discovered...)
	if err != nil {
		return "", nil, nil, nil, err
	}
	if len(endorsers) == 0 {
		return "", nil, nil, nil, errors.New("no endorser clients retrieved with the current filters")
	}

	// load signer
	signer, err := i.Chaincode.SignerService.GetSigningIdentity(i.SignerIdentity)
	if err != nil {
		return "", nil, nil, nil, err
	}

	// prepare proposal
	signedProp, prop, txID, err := i.prepareProposal(signer)
	if err != nil {
		return "", nil, nil, nil, err
	}

	// collect responses
	var responses []*pb.ProposalResponse
	if discovery != nil && !query {
		// An endorsement replaces an endorser that fails with another layout discovery picks,
		// which still satisfies the endorsement policy; the replacements' clients are closed
		// with the others.
		responses, err = i.endorseReplacing(ctx, discovery, signedProp, &endorsers)
	} else {
		responses, err = collectResponses(ctx, endorsers, signedProp, query)
	}
	if err != nil {
		return "", nil, nil, nil, errors.Wrap(err, "failed collecting proposal responses")
	}

	if len(responses) == 0 {
		// this should only happen if some new code has introduced a bug
		return "", nil, nil, nil, errors.New("no proposal responses received - this might indicate a bug")
	}

	return txID, prop, responses, signer, nil
}

func (i *Invoke) prepareProposal(signer view.SerializableSigner) (*pb.SignedProposal, *pb.Proposal, string, error) {
	spec, err := i.getChaincodeSpec()
	if err != nil {
		return nil, nil, "", err
	}
	invocation := &pb.ChaincodeInvocationSpec{ChaincodeSpec: spec}

	creator, err := signer.Serialize()
	if err != nil {
		return nil, nil, "", errors.WithMessage(err, "error serializing identity")
	}
	funcName := "invoke"
	prop, txID, err := i.createChaincodeProposalWithTxIDAndTransient(
		cb.HeaderType_ENDORSER_TRANSACTION,
		i.Chaincode.ChannelID,
		invocation,
		creator,
		i.TransientMap)
	if err != nil {
		return nil, nil, "", errors.WithMessagef(err, "error creating proposal for %s", funcName)
	}
	signedProp, err := protoutil.GetSignedProposal(prop, signer)
	if err != nil {
		return nil, nil, "", errors.WithMessagef(err, "error creating signed proposal for %s", funcName)
	}

	return signedProp, prop, txID, nil
}

// createChaincodeProposalWithTxIDAndTransient creates a proposal from given
// input. It returns the proposal and the transaction id associated with the
// proposal
func (i *Invoke) createChaincodeProposalWithTxIDAndTransient(typ cb.HeaderType, channelID string, cis *pb.ChaincodeInvocationSpec, creator []byte, transientMap map[string][]byte) (*pb.Proposal, string, error) {
	var nonce []byte
	var txID string

	if len(i.TxID.Creator) == 0 {
		i.TxID.Creator = creator
	}
	if len(i.TxID.Nonce) == 0 {
		logger.Debugf("generate nonce and tx-id for [%s,%s]", view.Identity(i.TxID.Creator), logging.Base64(nonce))
		txID = transaction.ComputeTxID(&i.TxID)
		nonce = i.TxID.Nonce
	} else {
		nonce = i.TxID.Nonce
		txID = transaction.ComputeTxID(&i.TxID)
		logger.Debugf("no need to generate nonce and tx-id [%s,%s]", logging.Base64(nonce), txID)
	}

	logger.Debugf("create chaincode proposal with tx id [%s], nonce [%s]", txID, logging.Base64(nonce))

	return protoutil.CreateChaincodeProposalWithTxIDNonceAndTransient(txID, typ, channelID, cis, nonce, creator, transientMap)
}

// endorser is a peer a proposal is sent to. mspID groups the peers whose answers
// can stand in for each other: the peer's MSP for a discovered peer, empty for a
// peer named by its connection.
type endorser struct {
	client peerclient.PeerClient
	mspID  string
	// identity is the identity of a discovered peer, empty for a peer of a connection config.
	identity view.Identity
}

// peerEndorsers returns an endorser for each of peers, reusing the one of known with the same
// identity and opening a peer client for the others. It returns the endorsers built before
// the first failure with the error, so that the caller closes their clients.
func (i *Invoke) peerEndorsers(peers []driver.DiscoveredPeer, known []endorser) ([]endorser, error) {
	var endorsers []endorser
	for _, peer := range peers {
		if k := slices.IndexFunc(known, func(e endorser) bool { return e.identity.Equal(peer.Identity) }); k >= 0 {
			endorsers = append(endorsers, known[k])
			continue
		}
		// A discovered peer's own TLS roots augment the network's configured pool; the file
		// cannot remove what discovery supplies, and discovery cannot remove the bootstrap
		// anchor.
		peerTLS := i.Chaincode.ConfigService.NetworkClientTLS()
		peerTLS.ServerRootCAs = append(slices.Clone(peerTLS.ServerRootCAs), peer.TLSRootCerts...)
		peerClient, err := i.Chaincode.Services.PeerClient(grpcconn.ConnectionConfig{
			Address: peer.Endpoint,
			TLS:     peerTLS,
		})
		if err != nil {
			return endorsers, errors.WithMessagef(err, "error getting endorser client for %s", peer.Endpoint)
		}
		endorsers = append(endorsers, endorser{client: peerClient, mspID: peer.MSPID, identity: peer.Identity})
	}
	return endorsers, nil
}

// maxEndorserReplacements bounds how many times an endorsement asks discovery for another
// layout after endorsers failed.
const maxEndorserReplacements = 3

// endorseReplacing sends signedProposal to the endorsers in opened, the peers of a layout d
// picked, and returns the response of each. An endorser that cannot be dialled or fails to
// process the proposal is excluded from d, which picks another layout without it, and the
// proposal goes only to the peers of that layout that have not answered yet. The responses are
// those of every peer of the last layout, so they satisfy the endorsement policy as each layout
// does. A peer that answers, with an error status too, is not replaced. It fails with the
// endorsers' failures, joined with the reason it stopped: ctx ended, d found no layout without
// the failed peers, or maxEndorserReplacements replacements failed too. The clients of the
// replacements are appended to opened, for the caller to close.
func (i *Invoke) endorseReplacing(ctx context.Context, d *Discovery, signedProposal *pb.SignedProposal, opened *[]endorser) ([]*pb.ProposalResponse, error) {
	endorsers := slices.Clone(*opened)
	answered := map[string]*pb.ProposalResponse{}
	var failures []error
	for round := 0; ; round++ {
		var pending []endorser
		for _, e := range endorsers {
			if _, ok := answered[string(e.identity)]; !ok {
				pending = append(pending, e)
			}
		}
		responses, errs := sendProposal(ctx, pending, signedProposal)
		var failed []view.Identity
		for k, e := range pending {
			if errs[k] != nil {
				failed = append(failed, e.identity)
				failures = append(failures, errs[k])
				continue
			}
			answered[string(e.identity)] = responses[k]
		}
		if len(failed) == 0 {
			result := make([]*pb.ProposalResponse, len(endorsers))
			for k, e := range endorsers {
				result[k] = answered[string(e.identity)]
			}
			return result, nil
		}
		// Once ctx ends every send fails with it, so a replacement would exclude healthy peers.
		if err := ctx.Err(); err != nil {
			return nil, errors.Join(append(failures, errors.Wrap(err, "stopped replacing endorsers"))...)
		}
		if round == maxEndorserReplacements {
			return nil, errors.Join(append(failures, errors.Errorf("gave up after replacing failed endorsers %d times", maxEndorserReplacements))...)
		}

		d.excluded = append(d.excluded, failed...)
		peers, err := d.GetEndorsers(ctx)
		if err != nil {
			return nil, errors.Join(append(failures, errors.WithMessage(err, "no endorsers to replace the failed ones"))...)
		}
		replacement, err := i.peerEndorsers(peers, *opened)
		for _, e := range replacement {
			if !slices.ContainsFunc(*opened, func(o endorser) bool { return o.identity.Equal(e.identity) }) {
				*opened = append(*opened, e)
			}
		}
		if err != nil {
			return nil, errors.Join(append(failures, err)...)
		}
		logger.Warnf("replacing endorsers that failed: %v", errors.Join(failures...))
		endorsers = replacement
	}
}

// collectResponses sends the signed proposal to every endorser and returns the
// responses in the order of endorsers. An endorser that returns no response, because
// it cannot be dialled or its call fails, fails the call, unless skipUnreachable is
// set and another endorser with the same mspID answered; skipped endorsers are logged.
// The error joins the failures of every endorser that was not skipped.
//
// It waits for every endorser, since a query compares all answers. A peer that
// refuses the connection fails fast; an address that never answers, or a failing TLS
// handshake, costs the client connection timeout, and a peer that dies behind an open
// connection holds the call until keepalive notices or ctx ends.
func collectResponses(ctx context.Context, endorsers []endorser, signedProposal *pb.SignedProposal, skipUnreachable bool) ([]*pb.ProposalResponse, error) {
	responses, errs := sendProposal(ctx, endorsers, signedProposal)

	answered := map[string]bool{}
	for k, e := range endorsers {
		if errs[k] == nil {
			answered[e.mspID] = true
		}
	}
	var kept []*pb.ProposalResponse
	var failed, skipped []error
	for k, e := range endorsers {
		switch {
		case errs[k] == nil:
			kept = append(kept, responses[k])
		case skipUnreachable && answered[e.mspID]:
			skipped = append(skipped, errs[k])
		default:
			failed = append(failed, errs[k])
		}
	}
	if len(failed) > 0 {
		return nil, errors.Join(failed...)
	}
	if len(skipped) > 0 {
		logger.Warnf("query proceeds without unreachable peers: %v", errors.Join(skipped...))
	}
	return kept, nil
}

// sendProposal sends signedProposal to every endorser at once and returns, in the order of
// endorsers, the response of each or the error that kept it from answering.
func sendProposal(ctx context.Context, endorsers []endorser, signedProposal *pb.SignedProposal) ([]*pb.ProposalResponse, []error) {
	responses := make([]*pb.ProposalResponse, len(endorsers))
	errs := make([]error, len(endorsers))
	var wg sync.WaitGroup
	for k, e := range endorsers {
		wg.Go(func() {
			client, err := e.client.EndorserClient(ctx)
			if err != nil {
				errs[k] = errors.WithMessagef(err, "error getting endorser client for %s", e.client.Address())
				return
			}
			responses[k], err = client.ProcessProposal(ctx, signedProposal)
			if err != nil {
				errs[k] = errors.WithMessagef(err, "error processing proposal on %s", e.client.Address())
			}
		})
	}
	wg.Wait()
	return responses, errs
}

// getChaincodeSpec get chaincode spec
func (i *Invoke) getChaincodeSpec() (*pb.ChaincodeSpec, error) {
	// prepare args
	args, err := i.prepareArgs()
	if err != nil {
		return nil, err
	}

	// Build the spec
	input := &pb.ChaincodeInput{
		Args:        args,
		Decorations: nil,
		IsInit:      false,
	}
	chaincodeLang := "golang"
	chaincodeLang = strings.ToUpper(chaincodeLang)
	spec := &pb.ChaincodeSpec{
		Type:        pb.ChaincodeSpec_Type(pb.ChaincodeSpec_Type_value[chaincodeLang]),
		ChaincodeId: &pb.ChaincodeID{Name: i.ChaincodeName, Version: i.ChaincodeVersion},
		Input:       input,
	}
	return spec, nil
}

func (i *Invoke) prepareArgs() ([][]byte, error) {
	var args [][]byte
	args = append(args, []byte(i.Function))
	for _, arg := range i.Args {
		b, err := i.toBytes(arg)
		if err != nil {
			return nil, err
		}
		args = append(args, b)
	}
	return args, nil
}

func (*Invoke) toBytes(arg any) ([]byte, error) {
	switch v := arg.(type) {
	case []byte:
		return v, nil
	case string:
		return []byte(v), nil
	case int:
		return []byte(strconv.Itoa(v)), nil
	case int64:
		return []byte(strconv.FormatInt(v, 10)), nil
	case uint64:
		return []byte(strconv.FormatUint(v, 10)), nil
	default:
		return nil, errors.Errorf("arg type [%T] not recognized", v)
	}
}

func (i *Invoke) broadcast(ctx context.Context, txID string, env *cb.Envelope) error {
	if err := i.Chaincode.Broadcaster.Broadcast(ctx, env); err != nil {
		return err
	}
	return i.Chaincode.Finality.IsFinal(ctx, txID)
}
