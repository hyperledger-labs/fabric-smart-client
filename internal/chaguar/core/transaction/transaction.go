/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package transaction

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"

	"github.com/Chaguar/common/api/applicationpb"
	"github.com/Chaguar/common/api/msppb"
	"github.com/Chaguar/common/protoutil"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"github.com/hyperledger/fabric-protos-go-apiv2/msp"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"go.opentelemetry.io/otel/trace"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/transaction"
	"github.com/hyperledger-labs/fabric-smart-client/internal/utils/proto"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

var logger = logging.MustGetLogger()

type Transaction struct {
	fns         driver.FabricNetworkService
	rwSetHandle driver.RWSet

	// TODO: remove channel and use fns(Channel)
	channel driver.Channel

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

	// RWSet is cleared by dedupRWSet when it duplicates the first proposal response's
	// payload, so it is frequently nil on the wire.
	RWSet      []byte
	TTransient driver.TransientMap

	TProposal          *pb.Proposal
	TSignedProposal    *pb.SignedProposal
	TProposalResponses []*pb.ProposalResponse

	// Key identifies the channel of the transaction to the node that receives its
	// bytes. Bytes and BytesNoTransient set it; SetFromBytes does not restore it.
	Key *driver.ChannelKey `json:",omitempty"`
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
	params := make([]string, len(t.Parameters()))
	for i, p := range t.Parameters() {
		params[i] = string(p)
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
	// note that we currently support a single-endorser policy until committer-x introduces msp-based endorsement policies
	if len(t.TProposalResponses) < 1 {
		return nil, errors.New("transaction has no proposal responses")
	}
	return t.TProposalResponses[0].Payload, nil
}

// From copies the exported fields of tx, which must be a *Transaction, into t, except Key,
// and parses tx's signed proposal if it has one. t keeps the rest of its state: its context,
// network service, bound channel and read-write set handle, so the vault and metadata calls
// it makes afterwards run under the context t was created with and on t's channel even when
// the copied channel name differs.
func (t *Transaction) From(tx driver.Transaction) (err error) {
	payload, ok := tx.(*Transaction)
	if !ok {
		return errors.Errorf("wrong transaction type [%T]", tx)
	}

	t.TCreator = payload.TCreator
	t.TNonce = payload.TNonce
	t.TTxID = payload.TTxID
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
// fails if a proposal response names a different transaction ID, or if the transaction carries
// proposal responses without a signed proposal. A Fabric-x proposal response carries no proposal
// hash, so the txID is its only binding to the signed proposal. SetFromBytes does not validate
// data received from a peer; use endorser.ValidateReceived.
func (t *Transaction) SetFromBytes(raw []byte) error {
	// The transaction stays bound to the local network it was created on; the
	// network name in raw is the sender's and means nothing on this node.
	network := t.TNetwork
	if err := json.Unmarshal(raw, t); err != nil {
		return errors.Wrap(err, "json unmarshal from bytes")
	}
	t.TNetwork = network
	t.Key = nil

	if t.TSignedProposal == nil && len(t.TProposalResponses) > 0 {
		return errors.New("proposal responses without a signed proposal")
	}
	if t.TSignedProposal != nil {
		up, err := transaction.UnpackSignedProposal(t.TSignedProposal)
		if err != nil {
			return errors.Wrap(err, "unpacking proposal")
		}
		for _, r := range t.TProposalResponses {
			if string(r.GetResponse().GetPayload()) != up.TxID() {
				return errors.Errorf("proposal response does not endorse transaction [%s]", up.TxID())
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
			return errors.Wrap(err, "new signed proposal")
		}
	}

	// Set the channel
	ch, err := t.fns.Channel(t.Channel())
	if err != nil {
		return errors.Wrapf(err, "get channel [%s]", t.Channel())
	}
	t.channel = ch

	return nil
}

// SetFromEnvelopeBytes populates the transaction from a marshaled Fabric endorser
// transaction envelope (HeaderType_ENDORSER_TRANSACTION). It returns an error for any
// other header type, including the HeaderType_MESSAGE envelopes produced by Envelope. It fails
// if the endorsements do not sign the envelope's proposal, so the function and arguments read
// from the envelope are covered by its endorsements, and if the envelope's chaincode input
// names no function.
func (t *Transaction) SetFromEnvelopeBytes(raw []byte) error {
	upe, _, err := transaction.UnpackEnvelopeFromBytes(raw)
	if err != nil {
		return errors.Wrap(err, "unpack envelope from bytes")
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
	ch, err := t.fns.Channel(t.Channel())
	if err != nil {
		return errors.Wrapf(err, "get channel [%s]", t.Channel())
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
	span := trace.SpanFromContext(ctx)
	span.AddEvent("start_set_rwset")
	defer span.AddEvent("end_set_rwset")
	logger.Debugf("SetRWSet for transaction [%s]", t.ID())
	switch {
	case len(t.TProposalResponses) != 0:
		logger.Debugf("populate rws from proposal response")
		results, err := t.Results()
		if err != nil {
			return errors.Wrap(err, "get rws from proposal response")
		}
		t.rwSetHandle, err = t.channel.Vault().NewRWSetFromBytes(ctx, t.ID(), results)
		if err != nil {
			return errors.Wrap(err, "populate rws from proposal response")
		}
	case len(t.RWSet) != 0:
		logger.Debugf("populate rws from rwset")
		var err error
		t.rwSetHandle, err = t.channel.Vault().NewRWSetFromBytes(ctx, t.ID(), t.RWSet)
		if err != nil {
			return errors.Wrap(err, "populate rws from existing rws")
		}
	default:
		logger.Debugf("populate rws from scratch")
		var err error
		t.rwSetHandle, err = t.channel.Vault().NewRWSet(ctx, t.ID())
		if err != nil {
			return errors.Wrap(err, "create fresh rws")
		}
	}
	return nil
}

func (t *Transaction) RWS() driver.RWSet {
	return t.rwSetHandle
}

func (t *Transaction) Done() error {
	logger.Debugf("transaction [%s] done [%v]", t.ID(), t.rwSetHandle)
	if t.rwSetHandle != nil {
		// There is a simulation in progress:
		// 1. terminate it
		// 2. append it to the payload
		logger.Debugf("Call rwset done ...")
		t.rwSetHandle.Done()
		var err error
		t.RWSet, err = t.rwSetHandle.Bytes()
		if err != nil {
			return errors.Wrap(err, "marshalling rws")
		}
		logger.Debugf("terminated simulation with [%s][len:%d]", t.rwSetHandle.Namespaces(), len(t.RWSet))
	}

	t.dedupRWSet()

	return nil
}

func (t *Transaction) dedupRWSet() {
	// If the exact same serialized RWSet bytes are already included in the first
	// proposal response (Payload), drop the redundant field. The receiving side will
	// use the proposal response's Payload to reconstruct it if t.RWSet is missing.
	if len(t.TProposalResponses) > 0 && bytes.Equal(t.TProposalResponses[0].Payload, t.RWSet) {
		t.RWSet = nil
	}
}

func (t *Transaction) Close() {
	logger.Debugf("closing transaction [txID=%s] [rwset set=%v]", t.ID(), t.rwSetHandle != nil)
	if t.rwSetHandle != nil {
		t.rwSetHandle.Done()
		t.rwSetHandle = nil
	}
}

// Raw serializes the transaction to JSON.
//
// It mutates the receiver twice. If the transaction has an open RWSet, it is marshalled
// into the RWSet field; then, if those bytes duplicate the first proposal response's
// payload, the field is cleared again. A caller that inspects t.RWSet afterwards will
// therefore find it nil whenever the transaction already carries a proposal response —
// read the payload instead, which is what the receiving side reconstructs from.
func (t *Transaction) Raw() ([]byte, error) {
	if t.rwSetHandle != nil {
		var err error
		t.RWSet, err = t.rwSetHandle.Bytes()
		if err != nil {
			return nil, errors.Wrap(err, "marshalling rws")
		}
	}
	t.dedupRWSet()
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
	// Set the key on a copy: Raw and From marshal or copy t, and must not carry it.
	out := *t
	out.Key = transaction.ChannelKeyOf(t)
	return json.Marshal(&out)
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
	temp.Key = transaction.ChannelKeyOf(t)
	return json.Marshal(temp)
}

func (t *Transaction) Endorse(ctx context.Context) error {
	return t.EndorseWithIdentity(ctx, t.Creator())
}

func (t *Transaction) EndorseWithIdentity(ctx context.Context, identity view.Identity) error {
	logger.Debugf("endorse transaction [tx=ID%s] with identity [%s]", t.ID(), identity.String())

	// Check for nil fns to avoid panic
	if t.fns == nil {
		return errors.New("fabric network service not initialized")
	}

	// Check for nil SignerService to avoid panic
	if t.fns.SignerService() == nil {
		return errors.New("signer service not initialized")
	}

	// prepare signer
	s, err := t.fns.SignerService().GetSigner(identity)
	if err != nil {
		return errors.Wrap(err, "get signer identity")
	}
	signer := &signerWrapper{creator: identity, signer: s}

	return t.EndorseWithSigner(ctx, identity, signer)
}

func (t *Transaction) EndorseWithSigner(ctx context.Context, identity view.Identity, s driver.Signer) error {
	// prepare signer
	signer := &signerWrapper{creator: identity, signer: s}

	// is there a proposal already signed?
	if t.SignedProposal() == nil {
		// Endorse it
		if err := t.generateProposal(signer); err != nil {
			return errors.Wrap(err, "generate signed proposal")
		}
	}

	// is there already a response or a simulation is in progress?
	if len(t.TProposalResponses) != 0 || len(t.RWSet) != 0 || t.RWS() != nil {
		logger.Debugf("endorse transaction [txID=%s]", t.ID())
		defer t.Close()

		var err error
		t.proposalResponse, err = t.getProposalResponse(ctx, signer)
		if err != nil {
			return errors.Wrap(err, "getting proposal response")
		}
		err = t.recordProposalResponse(t.proposalResponse)
		if err != nil {
			return errors.Wrap(err, "failed appending proposal response")
		}
	}

	err := t.StoreTransient(ctx)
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
	s, err := t.fns.SignerService().GetSigner(identity)
	if err != nil {
		return errors.Wrap(err, "get signer")
	}
	signer := &signerWrapper{creator: identity, signer: s}

	defer t.Close()
	if err = t.generateProposal(signer); err != nil {
		return errors.Wrap(err, "generate signed proposal")
	}

	return nil
}

func (t *Transaction) EndorseProposalResponse(ctx context.Context) error {
	return t.EndorseProposalResponseWithIdentity(ctx, t.Creator())
}

func (t *Transaction) EndorseProposalResponseWithIdentity(ctx context.Context, identity view.Identity) error {
	logger.Debugf("endorse with [%s]", identity)
	// prepare signer
	s, err := t.fns.SignerService().GetSigner(identity)
	if err != nil {
		return errors.Wrap(err, "get signer")
	}
	signer := &signerWrapper{creator: identity, signer: s}

	defer t.Close()
	t.proposalResponse, err = t.getProposalResponse(ctx, signer)
	if err != nil {
		return errors.Wrap(err, "generate signed proposal response")
	}
	return t.recordProposalResponse(t.proposalResponse)
}

func (t *Transaction) AppendProposalResponse(response driver.ProposalResponse) error {
	resp, ok := response.(*ProposalResponse)
	if !ok {
		return errors.Errorf("wrong proposal response type: %T", response)
	}

	return t.recordProposalResponse(resp.PR())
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
		return errors.Wrap(err, "get verifier from channel membership")
	}
	return verifier.Verify(sp.ProposalBytes(), sp.Signature())
}

func (t *Transaction) StoreTransient(ctx context.Context) error {
	logger.Debugf("Storing transient for [%s]", t.ID())
	if err := t.channel.MetadataService().StoreTransient(ctx, t.ID(), t.TTransient); err != nil {
		return err
	}
	return t.persistFieldMappings(ctx)
}

// persistFieldMappings scans the transient for hash-hiding field-mapping entries and stores
// each preimage under (ns, key, sha256(committed write value)) so a later reader can resolve
// it from the committed value alone. This runs synchronously on the endorsement path (via
// StoreTransient), before the node awaits finality, on both the assembling party and every
// endorser. Best-effort per key: a key with no local write is skipped (its mapping is simply
// not persisted); a preimage stored for a tx that later aborts is harmless because the read
// path re-queries the committed value and re-hashes, and digest-keying makes it unreachable.
func (t *Transaction) persistFieldMappings(ctx context.Context) error {
	if t.rwSetHandle == nil {
		return nil
	}
	for tkey, blob := range t.TTransient {
		objectType, attrs, err := fabric.SplitCompositeKey(tkey)
		if err != nil || objectType != "field_mapping" || len(attrs) < 2 {
			continue
		}
		ns := attrs[0]
		key, err := fabric.CreateCompositeKey(attrs[1], attrs[2:])
		if err != nil {
			continue
		}
		writeVal, err := t.rwSetHandle.GetState(ctx, ns, key, driver.FromIntermediate)
		if err != nil || len(writeVal) == 0 {
			logger.Warnf("no write value for field-mapping [%s:%s]; skipping persist", ns, key)
			continue
		}
		digest := sha256.Sum256(writeVal)
		if err := t.channel.MetadataService().PutFieldMapping(
			ctx, ns, key, digest[:], driver.TransientMap{tkey: blob}); err != nil {
			return errors.Wrapf(err, "failed persisting field mapping for [%s:%s]", ns, key)
		}
	}
	return nil
}

func (t *Transaction) ProposalResponses() ([]driver.ProposalResponse, error) {
	res := make([]driver.ProposalResponse, len(t.TProposalResponses))
	for i, resp := range t.TProposalResponses {
		r, err := NewProposalResponseFromResponse(resp)
		if err != nil {
			return nil, errors.Wrapf(err, "creating proposal response from transaction [txID=%s]", t.ID())
		}
		res[i] = r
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
	env, err := t.createSCEnvelope()
	if err != nil {
		return nil, errors.Wrap(err, "could not assemble transaction")
	}

	return NewEnvelope(t.TTxID, t.Nonce(), t.TCreator.Bytes(), nil, env), nil
}

func (t *Transaction) generateProposal(signer SerializableSigner) error {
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
		cb.HeaderType_ENDORSER_TRANSACTION,
		t.TChannel, invocation,
		t.TNonce,
		t.TCreator,
		nil)
	if err != nil {
		return errors.Errorf("error creating proposal for %s", funcName)
	}

	t.TProposal = proposal
	t.TSignedProposal, err = protoutil.GetSignedProposal(proposal, signer)
	if err != nil {
		return errors.Errorf("error creating underlying signed proposal for %s", funcName)
	}

	t.signedProposal, err = newSignedProposal(t.TSignedProposal)
	if err != nil {
		return err
	}

	logger.Debugf("signed proposal hash set [%x]", t.signedProposal.ProposalHash())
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
	txID := t.ID()
	signedProposal := t.SignedProposal()
	if signedProposal == nil {
		return nil, errors.Errorf("getting signed proposal [txID=%s]", txID)
	}

	logger.Debugf("prepare rws for proposal response [txID=%s]", txID)
	rwset, err := t.GetRWSet(ctx)
	if err != nil {
		return nil, errors.Wrapf(err, "getting rwset for [txID=%s]", txID)
	}

	rawTx, err := rwset.Bytes()
	if err != nil {
		return nil, errors.Wrapf(err, "serializing rws for [txID=%s]", txID)
	}

	var tx applicationpb.Tx
	if err := proto.Unmarshal(rawTx, &tx); err != nil {
		return nil, errors.Wrapf(err, "unmarshalling tx [txID=%s]", txID)
	}

	if logger.IsEnabledFor(logging.DebugLevel) {
		jsonTx, _ := json.Marshal(&tx)
		logger.Debugf("endorse tx [%s]", string(jsonTx))
	}

	// check that there are no endorsements yet
	if tx.Endorsements != nil {
		return nil, errors.New("transaction proposal already contains endorsements")
	}
	tx.Endorsements = make([]*applicationpb.Endorsements, len(tx.GetNamespaces()))

	// serialize the signing identity
	creator, err := signer.Serialize()
	if err != nil {
		return nil, errors.Wrap(err, "getting the signer's identity")
	}

	// convert serialized identity to the msppb.Identity expected by Fabric-X
	signerIdentity, err := toEndorserIdentityWithCertID(creator)
	if err != nil {
		return nil, errors.Wrap(err, "converting signer identity to msp identity")
	}

	// create an endorsement for each namespace
	for idx, ns := range tx.GetNamespaces() {
		// TODO we need to check if the signer is an endorser for the given namespace;
		// if not we should skip that ns.

		digest, err := tx.Namespaces[idx].ASN1Marshal(txID, nil)
		if err != nil {
			return nil, errors.Wrapf(err, "failed asn1 marshal for [txID=%s] [ns=%s]", txID, ns.GetNsId())
		}

		sig, err := signer.Sign(digest)
		if err != nil {
			return nil, errors.Wrapf(err, "signing transaction [txID=%s] [ns=%s]", txID, ns.GetNsId())
		}

		// store signature together with the signer's identity
		eid := &applicationpb.EndorsementWithIdentity{
			Identity:    signerIdentity,
			Endorsement: sig,
		}

		tx.Endorsements[idx] = &applicationpb.Endorsements{
			EndorsementsWithIdentity: []*applicationpb.EndorsementWithIdentity{eid},
		}
	}

	serializedEndorsements, err := marshalEndorsementsForProposalResponse(tx.GetEndorsements())
	if err != nil {
		return nil, errors.Wrap(err, "marshal endorsements for proposal response")
	}

	return &pb.ProposalResponse{
		Version: 1,
		// keep legacy Endorser populated too for backward compatibility / dedupe
		Endorsement: &pb.Endorsement{Signature: serializedEndorsements, Endorser: creator},
		Payload:     rawTx,
		Response: &pb.Response{
			Status: 200,
			// we include the txID as additional metadata to the proposal response
			Payload: []byte(txID),
		},
	}, nil
}

// toMSPSignerIdentityWithCertificateID is the serializing counterpart of
// toEndorserIdentityWithCertID. It differs in two ways:
//   - It returns the proto-marshaled bytes of the resulting msppb.Identity
//     rather than a pointer, making it suitable for direct use in a
//     SignatureHeader.Creator field.
//   - When the identity's MSP is an Idemix MSP (as determined by idemixMSP),
//     the original identity bytes are returned unchanged, because Idemix
//     identities carry no X.509 certificate to hash. If idemixMSP cannot
//     answer, the error is propagated rather than defaulting to the X.509
//     encoding.
func toMSPSignerIdentityWithCertificateID(identity view.Identity, idemixMSP func(mspID string) (bool, error)) ([]byte, error) {
	sID := &msp.SerializedIdentity{}
	if err := proto.Unmarshal(identity, sID); err != nil {
		return nil, errors.Wrap(err, "unmarshal serialized identity")
	}
	// Fail rather than guess: an unknown answer here would silently select the
	// X.509 encoding below for what may be an Idemix identity.
	isIdemix, err := idemixMSP(sID.GetMspid())
	if err != nil {
		return nil, errors.Wrapf(err, "determining whether MSP [%s] is idemix", sID.GetMspid())
	}
	if isIdemix {
		logger.Debugf("identity [%s] is an idemix identity, return it. [%s]", identity, sID.GetMspid())
		return identity, nil
	}

	id, err := pemToMSPIdentity(sID.GetMspid(), sID.GetIdBytes())
	if err != nil {
		return nil, errors.Wrap(err, "converting signer identity to msp identity")
	}
	return proto.Marshal(id)
}

// toEndorserIdentityWithCertID converts a serialized MSP identity to an
// msppb.Identity that uses a SHA-256 hash of the DER-encoded certificate as the
// creator. This matches the cached-identity format expected by Fabric-X committers,
// which look up the identity by cert hash rather than the full certificate bytes.
// The hash must be consistent with the IdentityIdentifierHashFunction configured
// in the committer's MSP (default: SHA-256 of cert.Raw).
func toEndorserIdentityWithCertID(identity view.Identity) (*msppb.Identity, error) {
	sID := &msp.SerializedIdentity{}
	if err := proto.Unmarshal(identity, sID); err != nil {
		return nil, errors.Wrap(err, "unmarshal serialized identity")
	}

	return pemToMSPIdentity(sID.GetMspid(), sID.GetIdBytes())
}

// pemToMSPIdentity decodes a PEM-encoded X.509 certificate and constructs an
// msppb.Identity that identifies the signer by a SHA-256 hash of the
// DER-encoded certificate bytes (hex-encoded). The returned Identity uses the
// cached-identity (certificate-ID) format expected by Fabric-X committers and
// contains no raw certificate bytes, keeping the SignatureHeader compact.
//
// id is the MSP identifier string (e.g. "Org1MSP").
// raw must be a PEM block whose Bytes field contains the DER-encoded cert.
func pemToMSPIdentity(id string, raw []byte) (*msppb.Identity, error) {
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errors.New("failed to decode PEM certificate")
	}
	digest := sha256.Sum256(block.Bytes)
	certID := hex.EncodeToString(digest[:])
	return msppb.NewIdentityWithIDOfCert(id, certID), nil
}
