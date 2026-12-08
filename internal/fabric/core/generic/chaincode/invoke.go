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

	"github.com/hyperledger/fabric-protos-go-apiv2/common"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/services"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/transaction"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/protoutil"
	"github.com/hyperledger-labs/fabric-smart-client/internal/utils"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpc"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

type Invoke struct {
	Chaincode                      *Chaincode
	TxID                           driver.TxIDComponents
	SignerIdentity                 view.Identity
	ChaincodePath                  string
	ChaincodeName                  string
	ChaincodeVersion               string
	TransientMap                   map[string][]byte
	EndorsersMSPIDs                []string
	ImplicitCollectionMSPIDs       []string
	EndorsersFromMyOrg             bool
	EndorsersByConnConfig          []*grpc.ConnectionConfig
	DiscoveredEndorsersByEndpoints []string
	Function                       string
	Args                           []any
	MatchEndorsementPolicy         bool
	NumRetries                     int
	RetrySleep                     time.Duration
	Ctx                            context.Context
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

func (i *Invoke) Endorse() (driver.Envelope, error) {
	for j := 0; j < i.NumRetries; j++ {
		res, err := i.doEndorse()
		if err != nil {
			if j+1 >= i.NumRetries {
				return nil, err
			}
			if werr := i.waitToRetry(); werr != nil {
				return nil, errors.Join(werr, err)
			}
			continue
		}
		return res, nil
	}
	return nil, errors.New("failed to perform endorse")
}

func (i *Invoke) doEndorse() (driver.Envelope, error) {
	_, prop, responses, signer, err := i.prepare(false)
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

func (i *Invoke) Query() ([]byte, error) {
	for j := 0; j < i.NumRetries; j++ {
		res, err := i.doQuery()
		if err != nil {
			if j+1 >= i.NumRetries {
				return nil, err
			}
			if werr := i.waitToRetry(); werr != nil {
				return nil, errors.Join(werr, err)
			}
			continue
		}
		return res, nil
	}
	return nil, errors.New("failed to perform query")
}

func (i *Invoke) doQuery() ([]byte, error) {
	_, _, responses, _, err := i.prepare(!i.MatchEndorsementPolicy)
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

func (i *Invoke) Submit() (string, []byte, error) {
	for j := 0; j < i.NumRetries; j++ {
		txID, res, err := i.doSubmit()
		if err != nil {
			if j+1 >= i.NumRetries {
				return "", nil, err
			}
			if werr := i.waitToRetry(); werr != nil {
				return "", nil, errors.Join(werr, err)
			}
			continue
		}
		return txID, res, nil
	}
	return "", nil, errors.New("failed to perform submit")
}

func (i *Invoke) doSubmit() (string, []byte, error) {
	txID, prop, responses, signer, err := i.prepare(false)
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
	err = i.broadcast(txID, env)
	if err != nil {
		return "", nil, err
	}

	return txID, proposalResp.GetResponse().GetPayload(), nil
}

// waitToRetry waits RetrySleep before the next attempt of Endorse, Query or Submit. It
// returns early, with an error wrapping the context's error, when the invocation's
// context ends first.
func (i *Invoke) waitToRetry() error {
	if err := utils.Sleep(i.invocationContext(), i.RetrySleep); err != nil {
		return errors.Wrap(err, "stopped retrying chaincode invocation")
	}
	return nil
}

// invocationContext returns the context set with WithContext, or
// context.Background if none was set.
func (i *Invoke) invocationContext() context.Context {
	if i.Ctx == nil {
		return context.Background()
	}
	return i.Ctx
}

func (i *Invoke) WithContext(ctx context.Context) driver.ChaincodeInvocation {
	i.Ctx = ctx
	return i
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

// WithDiscoveredEndorsersByEndpoints sets the endpoints to be used to filter the result of
// discovery. Discovery is used to identify the chaincode's endorsers, if not set otherwise.
func (i *Invoke) WithDiscoveredEndorsersByEndpoints(endpoints ...string) driver.ChaincodeInvocation {
	i.DiscoveredEndorsersByEndpoints = endpoints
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

func (i *Invoke) WithEndorsersByConnConfig(ccs ...*grpc.ConnectionConfig) driver.ChaincodeInvocation {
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

func (i *Invoke) prepare(query bool) (string, *pb.Proposal, []*pb.ProposalResponse, driver.SigningIdentity, error) {
	var peerClients []services.PeerClient
	defer func() {
		for _, pCli := range peerClients {
			pCli.Close()
		}
	}()

	if i.SignerIdentity.IsNone() {
		return "", nil, nil, nil, errors.New("no invoker specified")
	}
	if len(i.ChaincodeName) == 0 {
		return "", nil, nil, nil, errors.New("no chaincode specified")
	}

	// load endorser clients
	var endorserClients []pb.EndorserClient
	var discoveredPeers []driver.DiscoveredPeer
	switch {
	case len(i.EndorsersByConnConfig) != 0:
		// get a peer client for each connection config
		for _, config := range i.EndorsersByConnConfig {
			peerClient, err := i.Chaincode.Services.NewPeerClient(*config)
			if err != nil {
				return "", nil, nil, nil, err
			}
			peerClients = append(peerClients, peerClient)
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
		discovery := NewDiscovery(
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
		peers, err := discovery.Call(i.invocationContext())
		if err != nil {
			return "", nil, nil, nil, err
		}
		if len(i.DiscoveredEndorsersByEndpoints) != 0 {
			for _, peer := range peers {
				if slices.Contains(i.DiscoveredEndorsersByEndpoints, peer.Endpoint) {
					// append
					discoveredPeers = append(discoveredPeers, peer)
				}
			}
		} else {
			discoveredPeers = peers
		}
	}

	// get a peer client for all discovered peers
	for _, peer := range discoveredPeers {
		// A discovered peer's own TLS roots augment the network's configured pool; the file
		// cannot remove what discovery supplies, and discovery cannot remove the bootstrap
		// anchor.
		peerTLS := i.Chaincode.ConfigService.NetworkClientTLS()
		peerTLS.ServerRootCAs = append(slices.Clone(peerTLS.ServerRootCAs), peer.TLSRootCerts...)
		peerClient, err := i.Chaincode.Services.NewPeerClient(grpc.ConnectionConfig{
			Address: peer.Endpoint,
			TLS:     peerTLS,
		})
		if err != nil {
			return "", nil, nil, nil, errors.WithMessagef(err, "error getting endorser client for %s", peer.Endpoint)
		}
		peerClients = append(peerClients, peerClient)
	}

	// get endorser clients
	for _, client := range peerClients {
		endorserClient, err := client.EndorserClient(i.invocationContext())
		if err != nil {
			return "", nil, nil, nil, errors.WithMessagef(err, "error getting endorser client for %s", client.Address())
		}
		endorserClients = append(endorserClients, endorserClient)
	}
	if len(endorserClients) == 0 {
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
	responses, err := i.collectResponses(endorserClients, signedProp)
	if err != nil {
		return "", nil, nil, nil, errors.Wrap(err, "failed collecting proposal responses")
	}

	if len(responses) == 0 {
		// this should only happen if some new code has introduced a bug
		return "", nil, nil, nil, errors.New("no proposal responses received - this might indicate a bug")
	}

	return txID, prop, responses, signer, nil
}

func (i *Invoke) prepareProposal(signer SerializableSigner) (*pb.SignedProposal, *pb.Proposal, string, error) {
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
		common.HeaderType_ENDORSER_TRANSACTION,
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
func (i *Invoke) createChaincodeProposalWithTxIDAndTransient(typ common.HeaderType, channelID string, cis *pb.ChaincodeInvocationSpec, creator []byte, transientMap map[string][]byte) (*pb.Proposal, string, error) {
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

// collectResponses sends a signed proposal to a set of peers, and gathers all the responses.
func (i *Invoke) collectResponses(endorserClients []pb.EndorserClient, signedProposal *pb.SignedProposal) ([]*pb.ProposalResponse, error) {
	responsesCh := make(chan *pb.ProposalResponse, len(endorserClients))
	errorCh := make(chan error, len(endorserClients))
	wg := sync.WaitGroup{}
	for _, endorser := range endorserClients {
		wg.Add(1)
		go func(endorser pb.EndorserClient) {
			defer wg.Done()
			proposalResp, err := endorser.ProcessProposal(i.invocationContext(), signedProposal)
			if err != nil {
				errorCh <- err
				return
			}
			responsesCh <- proposalResp
		}(endorser)
	}
	wg.Wait()
	close(responsesCh)
	close(errorCh)
	for err := range errorCh {
		return nil, err
	}
	var responses []*pb.ProposalResponse
	for response := range responsesCh {
		responses = append(responses, response)
	}
	return responses, nil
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
		ChaincodeId: &pb.ChaincodeID{Path: i.ChaincodePath, Name: i.ChaincodeName, Version: i.ChaincodeVersion},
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

func (i *Invoke) broadcast(txID string, env *common.Envelope) error {
	ctx := i.invocationContext()
	if err := i.Chaincode.Broadcaster.Broadcast(ctx, env); err != nil {
		return err
	}
	return i.Chaincode.Finality.IsFinal(ctx, txID)
}
