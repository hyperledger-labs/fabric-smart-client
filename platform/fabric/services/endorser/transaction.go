/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package endorser

import (
	"bytes"
	"context"
	"crypto/sha256"
	"slices"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

type Transaction struct {
	view.ServiceProvider

	Transaction       *fabric.Transaction
	verifierProviders []driver.VerifierProvider
}

func (t *Transaction) ID() string {
	return t.Transaction.ID()
}

func (t *Transaction) Network() string {
	return t.Transaction.Network()
}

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

func (t *Transaction) AppendParameter(p []byte) {
	t.Transaction.AppendParameter(p)
}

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

func (t *Transaction) Hash() ([]byte, error) {
	raw, err := t.Bytes()
	if err != nil {
		return nil, err
	}
	h := sha256.Sum256(raw)
	return h[:], nil
}

func (t *Transaction) SetFromBytes(raw []byte) error {
	return t.Transaction.SetFromBytes(raw)
}

func (t *Transaction) SetFromEnvelopeBytes(raw []byte) error {
	return t.Transaction.SetFromEnvelopeBytes(raw)
}

func (t *Transaction) Bytes() ([]byte, error) {
	return t.Transaction.Bytes()
}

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

func (t *Transaction) ProposalResponse() ([]byte, error) {
	return t.Transaction.ProposalResponse()
}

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
	ch, err := t.FabricNetworkService().Channel(t.Channel())
	if err != nil {
		return errors.Wrapf(err, "failed getting channel [%s:%s]", t.Network(), t.Channel())
	}
	providers := append(slices.Clone(t.verifierProviders), ch.MSPManager())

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

// GetSignatureOf returns the endorser signature of the first proposal response party endorsed,
// or nil, with a nil error, if party endorsed none.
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

func (t *Transaction) Close() {
	t.Transaction.Close()
}

func (t *Transaction) SetTransient(key string, raw []byte) error {
	transient := t.Transaction.Transient()
	return transient.Set(key, raw)
}

func (t *Transaction) GetTransient(key string) []byte {
	transient := t.Transaction.Transient()
	return transient.Get(key)
}

func (t *Transaction) SetTransientState(key string, state any) error {
	transient := t.Transaction.Transient()
	return transient.SetState(key, state)
}

func (t *Transaction) GetTransientState(key string, state any) error {
	transient := t.Transaction.Transient()
	return transient.GetState(key, state)
}

func (t *Transaction) ExistsTransientState(key string) bool {
	transient := t.Transaction.Transient()
	return transient.Exists(key)
}

func (t *Transaction) FabricNetworkService() *fabric.NetworkService {
	return t.Transaction.FabricNetworkService()
}

func (t *Transaction) AppendVerifierProvider(vp driver.VerifierProvider) {
	t.verifierProviders = append(t.verifierProviders, vp)
}

func (t *Transaction) Envelope() (*fabric.Envelope, error) {
	return t.Transaction.Envelope()
}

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

func (t *Transaction) SignedProposal() *fabric.SignedProposal {
	return t.Transaction.SignedProposal()
}
