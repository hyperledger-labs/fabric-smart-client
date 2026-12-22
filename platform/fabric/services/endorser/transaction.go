/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package endorser

import (
	"bytes"
	"context"
	"slices"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// Transaction is a transaction that parties assemble and endorse together, on
// a Fabric or a Chaguar network. It wraps a [fabric.Transaction], which the Transaction field holds.
// Create it with [NewTransaction] or [NewTransactionFromBytes].
type Transaction struct {
	view.ServiceProvider

	// Transaction is the wrapped [fabric.Transaction].
	Transaction       *fabric.Transaction
	verifierProviders []driver.VerifierProvider
}

// ID returns the transaction ID.
func (t *Transaction) ID() string {
	return t.Transaction.ID()
}

// Network returns the name of the network the transaction belongs to.
func (t *Transaction) Network() string {
	return t.Transaction.Network()
}

// Channel returns the name of the channel the transaction belongs to.
func (t *Transaction) Channel() string {
	return t.Transaction.Channel()
}

// FunctionAndParameters returns the chaincode function and its arguments as strings.
// Both can be empty for a transaction read from an envelope, see
// driver.Transaction.Function.
func (t *Transaction) FunctionAndParameters() (string, []string) {
	var params []string
	for _, parameter := range t.Transaction.Parameters() {
		params = append(params, string(parameter))
	}

	return t.Transaction.Function(), params
}

// SetProposal sets the chaincode invocation the transaction proposes.
func (t *Transaction) SetProposal(p driver.ProposalSpec) {
	t.Transaction.SetProposal(p)
}

// Chaincode returns the name and version of the chaincode the transaction invokes. Both
// can be empty for a transaction read from an envelope, see driver.Transaction.Chaincode.
func (t *Transaction) Chaincode() (name, version string) {
	return t.Transaction.Chaincode(), t.Transaction.ChaincodeVersion()
}

// Parameters returns the arguments after the function. It can be empty, see
// driver.Transaction.Parameters.
func (t *Transaction) Parameters() [][]byte {
	return t.Transaction.Parameters()
}

// AppendParameter appends p to the arguments of the chaincode function.
func (t *Transaction) AppendParameter(p []byte) {
	t.Transaction.AppendParameter(p)
}

// SetParameterAt replaces the i-th argument of the chaincode function with p.
// It fails if there is no such argument.
func (t *Transaction) SetParameterAt(i int, p []byte) error {
	return t.Transaction.SetParameterAt(i, p)
}

// RWSet returns the read-write set of the transaction, as [fabric.Transaction.GetRWSet] does.
func (t *Transaction) RWSet(ctx context.Context) (*fabric.RWSet, error) {
	return t.Transaction.GetRWSet(ctx)
}

// Results returns the serialized read-write set of the transaction. It calls
// Done on the read-write set; on Fabric, later writes through [Transaction.RWSet]
// then fail.
func (t *Transaction) Results(ctx context.Context) ([]byte, error) {
	rwset, err := t.RWSet(ctx)
	if err != nil {
		return nil, err
	}
	defer rwset.Done()
	return rwset.Bytes()
}

// SetFromBytes sets the transaction to raw, as [driver.Transaction.SetFromBytes]
// describes. To read the output of [Transaction.Bytes] received in a session, use
// [NewTransactionFromBytes].
func (t *Transaction) SetFromBytes(raw []byte) error {
	return t.Transaction.SetFromBytes(raw)
}

// SetFromEnvelopeBytes sets the transaction to the one in raw, a serialized
// envelope, as [driver.Transaction.SetFromEnvelopeBytes] describes.
func (t *Transaction) SetFromEnvelopeBytes(raw []byte) error {
	return t.Transaction.SetFromEnvelopeBytes(raw)
}

// Bytes returns the serialized transaction, transient data included.
func (t *Transaction) Bytes() ([]byte, error) {
	return t.Transaction.Bytes()
}

// BytesNoTransient is [Transaction.Bytes] without the transient data.
func (t *Transaction) BytesNoTransient() ([]byte, error) {
	return t.Transaction.BytesNoTransient()
}

// Creator returns the identity that created the transaction.
func (t *Transaction) Creator() view.Identity {
	return t.Transaction.Creator()
}

// Endorse is EndorseWithIdentity with the transaction's creator.
func (t *Transaction) Endorse(ctx context.Context) error {
	return t.Transaction.Endorse(ctx)
}

// EndorseWithIdentity endorses the transaction with identity, as
// [fabric.Transaction.EndorseWithIdentity] does.
func (t *Transaction) EndorseWithIdentity(ctx context.Context, identity view.Identity) error {
	return t.Transaction.EndorseWithIdentity(ctx, identity)
}

// EndorseProposal signs the transaction's proposal with its creator. It
// releases the read-write set, as [fabric.Transaction.Close] does.
func (t *Transaction) EndorseProposal(ctx context.Context) error {
	return t.Transaction.EndorseProposal(ctx)
}

// EndorseProposalResponseWithIdentity adds identity's endorsement of the transaction's
// read-write set, as [fabric.Transaction.EndorseProposalResponseWithIdentity] does.
func (t *Transaction) EndorseProposalResponseWithIdentity(ctx context.Context, identity view.Identity) error {
	return t.Transaction.EndorseProposalResponseWithIdentity(ctx, identity)
}

// ProposalResponse returns the serialized proposal response this transaction
// last produced by endorsing.
func (t *Transaction) ProposalResponse() ([]byte, error) {
	return t.Transaction.ProposalResponse()
}

// AppendProposalResponse adds response unless the transaction already has one
// of the same endorser. It returns an error if response endorses another
// transaction; see [driver.Transaction.AppendProposalResponse].
func (t *Transaction) AppendProposalResponse(response *fabric.ProposalResponse) error {
	return t.Transaction.AppendProposalResponse(response)
}

// HasBeenEndorsedBy returns nil if, for each passed party, a proposal response names the party
// as endorser, carries a valid signature by it, and endorses the same payload as the first
// response, the one the transaction's results are read from. Signatures are verified with the
// transaction's verifier providers, registered with AppendVerifierProvider, and the channel
// MSP. It returns an error when no party is passed.
func (t *Transaction) HasBeenEndorsedBy(parties ...view.Identity) error {
	if len(parties) == 0 {
		return errors.New("no parties to verify endorsements against")
	}
	responses, err := t.Transaction.ProposalResponses()
	if err != nil {
		return err
	}
	providers, err := t.endorsementVerifiers()
	if err != nil {
		return err
	}

	for _, party := range parties {
		if err := endorsedBy(responses, providers, party); err != nil {
			return err
		}
	}
	return nil
}

// endorsedBy returns nil if a response satisfies HasBeenEndorsedBy for party. Otherwise the
// error tells which check the party's responses fail: none names it, one endorses another
// payload, or its signature does not verify with any provider.
func endorsedBy(responses []*fabric.ProposalResponse, providers []driver.VerifierProvider, party view.Identity) error {
	if len(providers) == 0 {
		return errors.Errorf("no verifier provider to check the endorsement of party [%s]", party)
	}
	err := errors.Errorf("no proposal response from party [%s]", party)
	for _, r := range responses {
		if !bytes.Equal(r.Endorser(), party) {
			continue
		}
		if !bytes.Equal(r.Payload(), responses[0].Payload()) {
			err = errors.Errorf("proposal response of party [%s] endorses a different payload", party)
			continue
		}
		var errs []error
		for _, p := range providers {
			verr := r.VerifyEndorsement(p)
			if verr == nil {
				return nil
			}
			errs = append(errs, verr)
		}
		err = errors.Wrapf(errors.Join(errs...), "signature of party [%s] does not verify", party)
	}
	return err
}

// GetSignatureOf returns the endorser signature material of the first proposal response
// party endorsed, as [driver.ProposalResponse.EndorserSignature] describes, or nil, with a
// nil error, if party endorsed none.
func (t *Transaction) GetSignatureOf(party view.Identity) ([]byte, error) {
	responses, err := t.Transaction.ProposalResponses()
	if err != nil {
		return nil, err
	}
	for _, response := range responses {
		if bytes.Equal(response.Endorser(), party) {
			return response.EndorserSignature(), nil
		}
	}
	return nil, nil
}

// Namespaces returns the list of namespaces this transaction contains.
// It returns an error if the transaction's RWSet cannot be obtained.
func (t *Transaction) Namespaces(ctx context.Context) (Namespaces, error) {
	rwSet, err := t.RWSet(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "failed getting rw set")
	}

	return rwSet.Namespaces(), nil
}

// Close releases the transaction's read-write set, if it has one.
func (t *Transaction) Close() {
	t.Transaction.Close()
}

// SetTransient sets key to raw in the transaction's transient data.
func (t *Transaction) SetTransient(key string, raw []byte) error {
	transient := t.Transaction.Transient()
	return transient.Set(key, raw)
}

// GetTransient returns the transient data under key, or nil if there is none.
func (t *Transaction) GetTransient(key string) []byte {
	transient := t.Transaction.Transient()
	return transient.Get(key)
}

// SetTransientState sets key to the JSON encoding of state in the
// transaction's transient data.
func (t *Transaction) SetTransientState(key string, state any) error {
	transient := t.Transaction.Transient()
	return transient.SetState(key, state)
}

// GetTransientState decodes the JSON under key in the transaction's transient
// data into state. It fails if key is missing or empty.
func (t *Transaction) GetTransientState(key string, state any) error {
	transient := t.Transaction.Transient()
	return transient.GetState(key, state)
}

// ExistsTransientState reports whether the transaction's transient data has
// key.
func (t *Transaction) ExistsTransientState(key string) bool {
	transient := t.Transaction.Transient()
	return transient.Exists(key)
}

// FabricNetworkService returns the network service of the transaction's
// network.
func (t *Transaction) FabricNetworkService() *fabric.NetworkService {
	return t.Transaction.FabricNetworkService()
}

// endorsementVerifiers returns the providers that verify the transaction's endorsements:
// those added with AppendVerifierProvider, then the channel MSP.
func (t *Transaction) endorsementVerifiers() ([]driver.VerifierProvider, error) {
	ch, err := t.FabricNetworkService().Channel(t.Channel())
	if err != nil {
		return nil, errors.Wrapf(err, "failed getting channel [%s:%s]", t.Network(), t.Channel())
	}
	return append(slices.Clone(t.verifierProviders), ch.MSPManager()), nil
}

// AppendVerifierProvider adds vp to the providers that verify the transaction's
// endorsements, in [Transaction.HasBeenEndorsedBy] and when endorsements are collected.
func (t *Transaction) AppendVerifierProvider(vp driver.VerifierProvider) {
	t.verifierProviders = append(t.verifierProviders, vp)
}

// Envelope returns the envelope that submits the transaction with its
// endorsements.
func (t *Transaction) Envelope() (*fabric.Envelope, error) {
	return t.Transaction.Envelope()
}

// ProposalResponses returns the transaction's proposal responses, each
// serialized.
func (t *Transaction) ProposalResponses() ([][]byte, error) {
	prs, err := t.Transaction.ProposalResponses()
	if err != nil {
		return nil, err
	}
	res := [][]byte{}
	for _, pr := range prs {
		prRaw, err := pr.Bytes()
		if err != nil {
			return nil, err
		}
		res = append(res, prRaw)
	}
	return res, nil
}

// SignedProposal returns the transaction's signed proposal; see
// [fabric.SignedProposal] for a transaction that has none yet.
func (t *Transaction) SignedProposal() *fabric.SignedProposal {
	return t.Transaction.SignedProposal()
}
