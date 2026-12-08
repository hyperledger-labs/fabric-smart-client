/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package transaction

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"

	pcommon "github.com/hyperledger/fabric-protos-go-apiv2/common"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/fabricutils"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/protoutil"
	"github.com/hyperledger-labs/fabric-smart-client/internal/utils/proto"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

type Proposal struct {
	p *pb.Proposal
}

func (p *Proposal) Header() []byte {
	return p.p.Header
}

func (p *Proposal) Payload() []byte {
	return p.p.Payload
}

type SignedProposal struct {
	s  *pb.SignedProposal
	up *UnpackedProposal
}

func newSignedProposal(s *pb.SignedProposal) (*SignedProposal, error) {
	logger.Debugf("new signed proposal with...")
	up, err := UnpackSignedProposal(s)
	if err != nil {
		return nil, err
	}
	logger.Debugf("new signed proposal with [%v]", up.ProposalHash)
	return &SignedProposal{
		s:  s,
		up: up,
	}, nil
}

func (p *SignedProposal) ProposalBytes() []byte {
	return p.s.ProposalBytes
}

func (p *SignedProposal) Signature() []byte {
	return p.s.Signature
}

func (p *SignedProposal) ProposalHash() []byte {
	return p.up.ProposalHash
}

func (p *SignedProposal) ChaincodeName() string {
	return p.up.ChaincodeName
}

func (p *SignedProposal) ChaincodeVersion() string {
	return p.up.ChaincodeVersion
}

func (p *SignedProposal) Internal() any {
	return p.s
}

type Transaction struct {
	channelProvider  ChannelProvider
	sigService       driver.SignerService
	rwSetHandle      driver.RWSet
	channel          driver.Channel
	signedProposal   *SignedProposal
	proposalResponse *pb.ProposalResponse

	TCreator view.Identity
	TNonce   []byte
	TTxID    string

	TNetwork          string
	TChannel          string
	TChaincode        string
	TChaincodeVersion string
	TFunction         string
	TParameters       [][]byte

	RWSet      []byte
	TTransient driver.TransientMap

	TProposal          *pb.Proposal
	TSignedProposal    *pb.SignedProposal
	TProposalResponses []*pb.ProposalResponse
}

func (t *Transaction) Creator() view.Identity {
	return t.TCreator
}

func (t *Transaction) Nonce() []byte {
	return t.TNonce
}

func (t *Transaction) ID() string {
	return t.TTxID
}

func (t *Transaction) Network() string {
	return t.TNetwork
}

func (t *Transaction) Channel() string {
	return t.TChannel
}

// ChannelKey returns the key of the channel the transaction is bound to, or nil if
// it is bound to none. It reads the key under ctx; see driver.Channel.ChannelKey.
func (t *Transaction) ChannelKey(ctx context.Context) (*driver.ChannelKey, error) {
	if t.channel == nil {
		return nil, nil
	}
	return t.channel.ChannelKey(ctx)
}

func (t *Transaction) Function() string {
	return t.TFunction
}

func (t *Transaction) Parameters() [][]byte {
	return t.TParameters
}

func (t *Transaction) FunctionAndParameters() (string, []string) {
	var params []string
	for _, parameter := range t.Parameters() {
		params = append(params, string(parameter))
	}

	return t.Function(), params
}

func (t *Transaction) Chaincode() string {
	return t.TChaincode
}

func (t *Transaction) ChaincodeVersion() string {
	return t.TChaincodeVersion
}

func (t *Transaction) Results() ([]byte, error) {
	if len(t.TProposalResponses) == 0 {
		return nil, errors.New("no proposal responses available")
	}
	upr, err := UnpackProposalResponse(t.TProposalResponses[0])
	if err != nil {
		return nil, err
	}
	return upr.Results(), nil
}

func (t *Transaction) From(tx driver.Transaction) (err error) {
	payload, ok := tx.(*Transaction)
	if !ok {
		return errors.Errorf("unexpected transaction type [%T]", tx)
	}

	t.TCreator = payload.TCreator
	t.TNonce = payload.TNonce
	t.TTxID = payload.TTxID
	t.TCreator = payload.TCreator
	t.TNetwork = payload.TNetwork
	t.TChannel = payload.TChannel
	t.TChaincode = payload.TChaincode
	t.TChaincodeVersion = payload.TChaincodeVersion
	t.TFunction = payload.TFunction
	t.TParameters = payload.TParameters
	t.RWSet = payload.RWSet
	t.TProposal = payload.TProposal
	t.TSignedProposal = payload.TSignedProposal
	if payload.TSignedProposal != nil {
		t.signedProposal, err = newSignedProposal(payload.TSignedProposal)
		if err != nil {
			return err
		}
	}
	t.TProposalResponses = payload.TProposalResponses
	t.TTransient = payload.TTransient
	return err
}

// SetFromBytes populates the transaction from its JSON encoding. When the transaction carries
// a signed proposal, txID, nonce, creator, function and arguments are read from it. SetFromBytes
// fails if a proposal response endorses a different proposal, or if the transaction carries
// proposal responses without a signed proposal, so the endorsements cover what the transaction
// declares. It does not validate data received from a peer; use endorser.ValidateReceived.
func (t *Transaction) SetFromBytes(raw []byte) error {
	// The transaction stays bound to the local network it was created on; the
	// network name in raw is the sender's and means nothing on this node.
	network := t.TNetwork
	err := json.Unmarshal(raw, t)
	if err != nil {
		return errors.Wrapf(err, "SetFromBytes: failed unmarshalling payload [%s]", logging.SHA256Base64(raw))
	}
	t.TNetwork = network
	logger.Debugf("set transient [%s]", logging.Keys(t.TTransient))

	if t.TSignedProposal == nil && len(t.TProposalResponses) > 0 {
		return errors.New("SetFromBytes: proposal responses without a signed proposal")
	}
	if t.TSignedProposal != nil {
		up, err := UnpackSignedProposal(t.TSignedProposal)
		if err != nil {
			return errors.Wrapf(err, "SetFromBytes: failed unpacking proposal [%s]", logging.SHA256Base64(raw))
		}
		for _, r := range t.TProposalResponses {
			prp, err := protoutil.UnmarshalProposalResponsePayload(r.GetPayload())
			if err != nil {
				return errors.Wrap(err, "SetFromBytes: failed unpacking proposal response")
			}
			if !bytes.Equal(prp.ProposalHash, up.ProposalHash) {
				return errors.New("SetFromBytes: proposal response does not endorse the signed proposal")
			}
		}
		t.TTxID = up.TxID()
		t.TNonce = up.Nonce()
		t.TChaincode = up.ChaincodeName
		t.TChaincodeVersion = up.ChaincodeVersion
		t.TFunction = string(up.Input.Args[0])
		t.TParameters = [][]byte{}
		for i := 1; i < len(up.Input.Args); i++ {
			t.TParameters = append(t.TParameters, up.Input.Args[i])
		}
		t.TChannel = up.ChannelHeader.ChannelId
		t.TProposal = up.Proposal
		t.TCreator = up.SignatureHeader.Creator
		t.signedProposal, err = newSignedProposal(t.TSignedProposal)
		if err != nil {
			return err
		}
	}

	// Set the channel
	ch, err := t.channelProvider.Channel(t.Channel())
	if err != nil {
		return err
	}
	t.channel = ch

	return nil
}

// SetFromEnvelopeBytes populates the transaction from a marshalled endorser transaction envelope.
// It fails if the endorsements do not sign the envelope's proposal, so the function and
// arguments read from the envelope are covered by its endorsements, and if the envelope's
// chaincode input names no function.
func (t *Transaction) SetFromEnvelopeBytes(raw []byte) error {
	upe, _, err := UnpackEnvelopeFromBytes(raw)
	if err != nil {
		return err
	}
	if len(upe.Input.Args) == 0 {
		return errors.New("chaincode input has no arguments")
	}
	if !bytes.Equal(upe.ProposalHash, upe.EndorsedProposalHash) {
		return errors.New("envelope proposal hash does not match the endorsed proposal hash")
	}

	t.TTxID = upe.TxID
	t.TNonce = upe.Nonce
	t.TChannel = upe.Ch
	t.TChaincode = upe.ChaincodeName
	t.TChaincodeVersion = upe.ChaincodeVersion
	t.TFunction = string(upe.Input.Args[0])
	t.TParameters = [][]byte{}
	for i := 1; i < len(upe.Input.Args); i++ {
		t.TParameters = append(t.TParameters, upe.Input.Args[i])
	}
	t.TChannel = upe.ChannelHeader.ChannelId
	if len(t.TCreator) == 0 {
		t.TCreator = upe.SignatureHeader.Creator
	}
	t.TProposalResponses = upe.ProposalResponses

	// Set the channel
	ch, err := t.channelProvider.Channel(t.Channel())
	if err != nil {
		return err
	}
	t.channel = ch

	return nil
}

func (t *Transaction) Proposal() driver.Proposal {
	return &Proposal{
		p: t.TProposal,
	}
}

func (t *Transaction) SignedProposal() driver.SignedProposal {
	if t.signedProposal == nil {
		return nil
	}
	return t.signedProposal
}

func (t *Transaction) SetProposal(chaincode, version, function string, params ...string) {
	t.TChaincode = chaincode
	t.TChaincodeVersion = version
	t.TFunction = function

	t.TParameters = [][]byte{}
	for _, param := range params {
		t.TParameters = append(t.TParameters, []byte(param))
	}
}

func (t *Transaction) AppendParameter(p []byte) {
	t.TParameters = append(t.TParameters, p)
}

func (t *Transaction) SetParameterAt(i int, p []byte) error {
	if i >= len(t.TParameters) {
		return errors.Errorf("invalid index, got [%d]>=[%d]", i, len(t.TParameters))
	}
	t.TParameters[i] = p
	return nil
}

func (t *Transaction) Transient() driver.TransientMap {
	return t.TTransient
}

func (t *Transaction) ResetTransient() {
	t.TTransient = map[string][]byte{}
}

func (t *Transaction) SetRWSet(ctx context.Context) error {
	switch {
	case len(t.TProposalResponses) != 0:
		logger.DebugfContext(ctx, "populate rws from proposal response")
		results, err := t.Results()
		if err != nil {
			return errors.WithMessage(err, "failed to get rws from proposal response")
		}
		t.rwSetHandle, err = t.channel.Vault().NewRWSetFromBytes(ctx, t.ID(), results)
		if err != nil {
			return errors.WithMessage(err, "failed to populate rws from proposal response")
		}
	case len(t.RWSet) != 0:
		logger.DebugfContext(ctx, "populate rws from rwSetHandle")
		var err error
		t.rwSetHandle, err = t.channel.Vault().NewRWSetFromBytes(ctx, t.ID(), t.RWSet)
		if err != nil {
			return errors.WithMessage(err, "failed to populate rws from existing rws")
		}
	default:
		logger.DebugfContext(ctx, "populate rws from scratch")
		var err error
		t.rwSetHandle, err = t.channel.Vault().NewRWSet(ctx, t.ID())
		if err != nil {
			return errors.WithMessage(err, "failed to create fresh rws")
		}
	}
	logger.DebugfContext(ctx, "Done setting RWSet")
	return nil
}

func (t *Transaction) RWS() driver.RWSet {
	return t.rwSetHandle
}

func (t *Transaction) Done() error {
	if t.rwSetHandle != nil {
		// There is a simulation in progress:
		// 1. terminate it
		// 2. append it to the payload
		t.rwSetHandle.Done()
		var err error
		t.RWSet, err = t.rwSetHandle.Bytes()
		if err != nil {
			return errors.Wrap(err, "failed marshalling rws")
		}
		logger.Debugf("terminated simulation with [%s][len:%d]", logging.Eval(t.rwSetHandle.Namespaces), len(t.RWSet))
	}
	return nil
}

func (t *Transaction) Close() {
	logger.Debugf("closing transaction [%s,%v]", t.ID(), t.rwSetHandle != nil)
	if t.rwSetHandle != nil {
		t.rwSetHandle.Done()
		t.rwSetHandle = nil
	}
}

func (t *Transaction) Raw() ([]byte, error) {
	if t.rwSetHandle != nil {
		var err error
		t.RWSet, err = t.rwSetHandle.Bytes()
		if err != nil {
			return nil, err
		}
	}
	return json.Marshal(t)
}

func (t *Transaction) GetRWSet(ctx context.Context) (driver.RWSet, error) {
	if t.rwSetHandle == nil {
		err := t.SetRWSet(ctx)
		if err != nil {
			return nil, err
		}
	}
	return t.rwSetHandle, nil
}

func (t *Transaction) Bytes() ([]byte, error) {
	if err := t.Done(); err != nil {
		return nil, err
	}
	logger.Debugf("get transient [%s]", logging.Keys(t.TTransient))

	return json.Marshal(t)
}

func (t *Transaction) BytesNoTransient() ([]byte, error) {
	if err := t.Done(); err != nil {
		return nil, err
	}
	temp := &Transaction{}
	if err := temp.From(t); err != nil {
		return nil, err
	}
	temp.ResetTransient()
	return json.Marshal(temp)
}

func (t *Transaction) Endorse(ctx context.Context) error {
	return t.EndorseWithIdentity(ctx, t.Creator())
}

func (t *Transaction) EndorseWithIdentity(ctx context.Context, identity view.Identity) error {
	logger.Debugf("endorse transaction [%s] with identity [%s]", t.ID(), identity)
	// prepare signer
	s, err := t.sigService.GetSigner(identity)
	if err != nil {
		return err
	}
	signer := &signerWrapper{creator: identity, signer: s}

	// is there a proposal already signed?
	if t.SignedProposal() == nil {
		// Endorse it
		if err := t.generateProposal(signer); err != nil {
			return errors.Wrap(err, "failed setting proposal")
		}
	} else {
		logger.Debugf("signed proposal already set [%v]", t.signedProposal)
	}

	// is there already a response or a simulation is in progress?
	if len(t.TProposalResponses) != 0 || len(t.RWSet) != 0 || t.RWS() != nil {
		defer t.Close()

		t.proposalResponse, err = t.getProposalResponse(ctx, signer)
		if err != nil {
			return errors.Wrap(err, "failed getting proposal response")
		}
		err = t.recordProposalResponse(t.proposalResponse)
		if err != nil {
			return errors.Wrap(err, "failed appending proposal response")
		}
	}

	err = t.StoreTransient(ctx)
	if err != nil {
		return errors.Wrap(err, "failed storing transient")
	}

	return nil
}

func (t *Transaction) EndorseWithSigner(ctx context.Context, identity view.Identity, s driver.Signer) error {
	// prepare signer
	var err error
	signer := &signerWrapper{creator: identity, signer: s}

	// is there a proposal already signed?
	if t.SignedProposal() == nil {
		// Endorse it
		if err := t.generateProposal(signer); err != nil {
			return errors.Wrap(err, "failed setting proposal")
		}
	}

	// is there already a response or a simulation is in progress?
	if len(t.TProposalResponses) != 0 || len(t.RWSet) != 0 || t.RWS() != nil {
		defer t.Close()

		t.proposalResponse, err = t.getProposalResponse(ctx, signer)
		if err != nil {
			return errors.Wrap(err, "failed getting proposal response")
		}
		err = t.recordProposalResponse(t.proposalResponse)
		if err != nil {
			return errors.Wrap(err, "failed appending proposal response")
		}
	}

	err = t.StoreTransient(ctx)
	if err != nil {
		return errors.Wrap(err, "failed storing transient")
	}

	return nil
}

func (t *Transaction) EndorseProposal(ctx context.Context) error {
	return t.EndorseProposalWithIdentity(ctx, t.Creator())
}

func (t *Transaction) EndorseProposalWithIdentity(_ context.Context, identity view.Identity) error {
	// prepare signer
	s, err := t.sigService.GetSigner(identity)
	if err != nil {
		return err
	}
	signer := &signerWrapper{creator: identity, signer: s}

	defer t.Close()
	if err := t.generateProposal(signer); err != nil {
		return err
	}

	return nil
}

func (t *Transaction) EndorseProposalResponse(ctx context.Context) error {
	return t.EndorseProposalResponseWithIdentity(ctx, t.Creator())
}

func (t *Transaction) EndorseProposalResponseWithIdentity(ctx context.Context, identity view.Identity) error {
	// prepare signer
	s, err := t.sigService.GetSigner(identity)
	if err != nil {
		return err
	}
	signer := &signerWrapper{creator: identity, signer: s}

	defer t.Close()
	t.proposalResponse, err = t.getProposalResponse(ctx, signer)
	if err != nil {
		return err
	}
	return t.recordProposalResponse(t.proposalResponse)
}

func (t *Transaction) AppendProposalResponse(response driver.ProposalResponse) error {
	pr, ok := response.(*ProposalResponse)
	if !ok {
		return errors.Errorf("unexpected proposal response type [%T]", response)
	}
	return t.recordProposalResponse(pr.pr)
}

// ProposalHasBeenEndorsedBy verifies that party signed the transaction's signed
// proposal, using the verifier the channel membership resolves for party. It returns
// an error if the transaction carries no signed proposal.
func (t *Transaction) ProposalHasBeenEndorsedBy(party view.Identity) error {
	sp := t.SignedProposal()
	if sp == nil {
		return errors.Errorf("transaction [txID=%s] has no signed proposal", t.ID())
	}
	verifier, err := t.channel.ChannelMembership().GetVerifier(party)
	if err != nil {
		return err
	}
	return verifier.Verify(sp.ProposalBytes(), sp.Signature())
}

func (t *Transaction) StoreTransient(ctx context.Context) error {
	logger.Debugf("Storing transient for [%s]", t.ID())
	return t.channel.MetadataService().StoreTransient(ctx, t.ID(), t.TTransient)
}

func (t *Transaction) ProposalResponses() ([]driver.ProposalResponse, error) {
	var res []driver.ProposalResponse
	for _, resp := range t.TProposalResponses {
		r, err := NewProposalResponseFromResponse(resp)
		if err != nil {
			return nil, errors.Wrap(err, "failed creating proposal response")
		}
		res = append(res, r)
	}
	return res, nil
}

func (t *Transaction) ProposalResponse() ([]byte, error) {
	raw, err := proto.Marshal(t.proposalResponse)
	if err != nil {
		return nil, err
	}
	return raw, nil
}

func (t *Transaction) Envelope() (driver.Envelope, error) {
	signerID := t.Creator()
	signer, err := t.sigService.GetSigner(signerID)
	if err != nil {
		return nil, errors.Wrapf(err, "signer not found for %s while creating tx envelope for ordering", signerID.UniqueID())
	}
	proposalResponses, err := t.ProposalResponses()
	if err != nil {
		return nil, errors.WithMessage(err, "failed getting proposalResponses")
	}
	env, err := fabricutils.CreateEndorserSignedTX(&signerWrapper{signerID, signer}, t.Proposal(), proposalResponses...)
	if err != nil {
		return nil, errors.WithMessage(err, "could not assemble transaction")
	}
	return NewEnvelopeFromEnv(env)
}

func (t *Transaction) generateProposal(signer SerializableSigner) error {
	logger.Debugf("generate proposal...")
	// Build the spec
	params := append([][]byte{[]byte(t.TFunction)}, t.TParameters...)
	input := pb.ChaincodeInput{
		Args:        params,
		Decorations: nil,
		IsInit:      false,
	}
	spec := &pb.ChaincodeSpec{
		Type:        pb.ChaincodeSpec_GOLANG,
		ChaincodeId: &pb.ChaincodeID{Name: t.TChaincode, Version: t.TChaincodeVersion},
		Input:       &input,
	}
	invocation := &pb.ChaincodeInvocationSpec{ChaincodeSpec: spec}
	funcName := "invoke"
	proposal, _, err := protoutil.CreateChaincodeProposalWithTxIDNonceAndTransient(
		t.TTxID,
		pcommon.HeaderType_ENDORSER_TRANSACTION,
		t.TChannel, invocation,
		t.TNonce,
		t.TCreator,
		nil)
	if err != nil {
		return errors.WithMessagef(err, "error creating proposal for %s", funcName)
	}

	t.TProposal = proposal
	t.TSignedProposal, err = protoutil.GetSignedProposal(proposal, signer)
	if err != nil {
		return errors.WithMessagef(err, "error creating underlying signed proposal for %s", funcName)
	}
	t.signedProposal, err = newSignedProposal(t.TSignedProposal)
	if err != nil {
		return err
	}
	logger.Debugf("signed proposal set [%s]", t.signedProposal.ProposalHash())
	return nil
}

func (t *Transaction) recordProposalResponse(response *pb.ProposalResponse) error {
	for _, r := range t.TProposalResponses {
		if bytes.Equal(r.GetEndorsement().GetEndorser(), response.GetEndorsement().GetEndorser()) {
			logger.Debugf("an endorsement from [%s] found, skip it", view.Identity(r.GetEndorsement().GetEndorser()))
			return nil
		}
	}

	t.TProposalResponses = append(t.TProposalResponses, response)
	return nil
}

func (t *Transaction) getProposalResponse(ctx context.Context, signer SerializableSigner) (*pb.ProposalResponse, error) {
	rwSetHandle, err := t.GetRWSet(ctx)
	if err != nil {
		return nil, err
	}
	pubSimResBytes, err := rwSetHandle.Bytes()
	if err != nil {
		return nil, err
	}

	signedProposal := t.SignedProposal()
	if signedProposal == nil {
		return nil, errors.New("signed proposal is nil")
	}
	response := &pb.Response{
		Status:  200,
		Message: "",
		Payload: nil,
	}

	version := signedProposal.ChaincodeVersion()
	if len(version) == 0 {
		// fetch current chaincode version
		chaincode := t.channel.ChaincodeManager().Chaincode(signedProposal.ChaincodeName())
		var err error
		version, err = chaincode.Version(ctx)
		if err != nil {
			return nil, errors.WithMessage(err, "failed to get chaincode version, proposal didn't contain it")
		}
	}

	// Note, mPrpBytes is the same as prpBytes by default endorsement plugin, but others could change it.
	// serialize the signing identity
	// sign the concatenation of the proposal response and the serialized endorser identity with this endorser's key
	creator, err := signer.Serialize()
	if err != nil {
		return nil, errors.Wrap(err, "could not get the signer's identity")
	}

	prpBytes, err := protoutil.GetBytesProposalResponsePayload(
		signedProposal.ProposalHash(),
		response,
		pubSimResBytes,
		nil,
		&pb.ChaincodeID{
			Name:    signedProposal.ChaincodeName(),
			Version: version,
		},
	)
	logger.Debugf("ProposalResponse [%s][%s]->\n[%s]\n[%s] \n",
		base64.StdEncoding.EncodeToString(signedProposal.ProposalHash()),
		base64.StdEncoding.EncodeToString(pubSimResBytes),
		base64.StdEncoding.EncodeToString(prpBytes),
		base64.StdEncoding.EncodeToString(creator),
	)
	if err != nil {
		return nil, errors.WithMessage(err, "failed to create the proposal response")
	}

	signature, err := signer.Sign(append(prpBytes, creator...))
	if err != nil {
		return nil, errors.Wrap(err, "could not sign the proposal response payload")
	}
	endorsement := &pb.Endorsement{Signature: signature, Endorser: creator}

	return &pb.ProposalResponse{
		Version:     1,
		Endorsement: endorsement,
		Payload:     prpBytes,
		Response:    response,
	}, nil
}

type Signer interface {
	Sign(message []byte) ([]byte, error)
}

type SerializableSigner interface {
	Sign(message []byte) ([]byte, error)
	Serialize() ([]byte, error)
}

type signerWrapper struct {
	creator view.Identity
	signer  Signer
}

func (s *signerWrapper) Sign(message []byte) ([]byte, error) {
	return s.signer.Sign(message)
}

func (s *signerWrapper) Serialize() ([]byte, error) {
	return s.creator, nil
}

type processedTransaction struct {
	vc  int32
	ue  *UnpackedEnvelope
	env []byte
}

func NewProcessedTransactionFromEnvelopePayload(payload []byte) (*processedTransaction, int32, error) {
	ue, headerType, err := UnpackEnvelopePayload(payload)
	if err != nil {
		return nil, headerType, err
	}
	return &processedTransaction{ue: ue}, headerType, nil
}

func NewProcessedTransactionFromEnvelopeRaw(env []byte) (*processedTransaction, error) {
	ue, _, err := UnpackEnvelopeFromBytes(env)
	if err != nil {
		return nil, err
	}
	return &processedTransaction{ue: ue, env: env}, nil
}

func NewProcessedTransaction(raw []byte) (*processedTransaction, error) {
	pt := &pb.ProcessedTransaction{}
	if err := proto.Unmarshal(raw, pt); err != nil {
		return nil, errors.Wrap(err, "unmarshal failed")
	}
	ue, _, err := UnpackEnvelope(pt.TransactionEnvelope)
	if err != nil {
		return nil, err
	}
	env, err := protoutil.Marshal(pt.TransactionEnvelope)
	if err != nil {
		return nil, err
	}
	return &processedTransaction{vc: pt.ValidationCode, ue: ue, env: env}, nil
}

func (p *processedTransaction) TxID() string {
	return p.ue.TxID
}

func (p *processedTransaction) Results() []byte {
	return p.ue.Results
}

func (p *processedTransaction) IsValid() bool {
	return p.vc == int32(pb.TxValidationCode_VALID)
}

func (p *processedTransaction) Envelope() []byte {
	return p.env
}

func (p *processedTransaction) ValidationCode() int32 {
	return p.vc
}
