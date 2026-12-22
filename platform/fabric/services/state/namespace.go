/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"slices"

	"github.com/hyperledger-labs/fabric-smart-client/internal/uuid"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/endorser"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

var logger = logging.MustGetLogger()

type metaHandler interface {
	StoreMeta(ctx context.Context, ns *Namespace, s any, namespace, key string, options *addOutputOptions) error
}

// header is the JSON first parameter of a state transaction, its list of commands.
type header struct {
	Commands []*Command
}

// Command models an operation that involve given business parties
type Command struct {
	// Name of the commands
	Name string
	// IDs contains the identities that the command involves. Its JSON key is
	// Ids, the key of the transactions already written.
	IDs Identities `json:"Ids"`
}

// Namespace is the namespace of a state-based [Transaction]: the commands it
// carries and the states it reads, writes and deletes. Use it through the
// Transaction that embeds it; the zero value is not usable.
type Namespace struct {
	tx              *endorser.Transaction
	metaHandlers    []metaHandler
	certifiedInputs map[string][]byte
}

func newNamespace(tx *endorser.Transaction) *Namespace {
	return &Namespace{
		tx: tx,
		metaHandlers: []metaHandler{
			&sbeMetaHandler{},
			&contractMetaHandler{},
		},
		certifiedInputs: map[string][]byte{},
	}
}

// Present reports whether the transaction's read-write set has this namespace. It returns
// false if the read-write set cannot be obtained.
func (n *Namespace) Present(ctx context.Context) bool {
	rwSet, err := n.tx.RWSet(ctx)
	if err != nil {
		return false
	}

	ns := n.namespace()
	return slices.Contains(rwSet.Namespaces(), ns)
}

// SetNamespace sets the name of this namespace. It replaces the transaction's proposal and
// clears its parameters, so the commands added with AddCommand before it are lost.
func (n *Namespace) SetNamespace(ns string) {
	n.tx.SetProposal(driver.ProposalSpec{Chaincode: ns, Function: "_state"})
}

// AddCommand appends a new Command to this namespace
func (n *Namespace) AddCommand(command string, ids ...view.Identity) error {
	tx := &header{}
	params := n.tx.Parameters()
	flag := false
	if len(params) == 0 {
		tx = &header{
			Commands: []*Command{},
		}
		flag = true
	} else {
		err := json.Unmarshal(params[0], tx)
		if err != nil {
			return errors.Wrap(err, "failed unmarshalling tx entry")
		}
	}
	tx.Commands = append(tx.Commands, &Command{
		Name: command,
		IDs:  ids,
	})
	raw, err := json.Marshal(tx)
	if err != nil {
		return errors.Wrap(err, "failed marshalling tx entry")
	}
	if flag {
		n.tx.AppendParameter(raw)
	} else {
		if err := n.tx.SetParameterAt(0, raw); err != nil {
			return errors.Wrap(err, "failed setting tx entry")
		}
	}
	return nil
}

// AddInputByLinearID add a reference to the state with the passed id.
// In addition, the function populates the passed state with the content of state associated to the passed id and
// stored in the vault. For a state written with [WithHashHiding], the preimage
// comes from the vault too, and it is used only if it hashes to the digest.
// Options can be passed to change the behaviour of the function.
func (n *Namespace) AddInputByLinearID(ctx context.Context, id string, state any, opts ...AddInputOption) error {
	rwSet, err := n.tx.RWSet(ctx)
	if err != nil {
		return errors.Wrap(err, "failed getting rw set")
	}

	// retrieve the state from the local vault,
	// if the state is not present, it needs to be loaded from other sources, potentially.
	// For example, if the namespace has an associated chaincode, query the chaincode to retrieve the state
	// FromStorage on every platform: a value the transaction itself writes at id
	// is not the input.
	raw, err := rwSet.GetState(ctx, n.namespace(), id, driver.FromStorage)
	if err != nil {
		return errors.Wrapf(err, "failed getting state [%s, %s]", n.namespace(), id)
	}

	// The state comes from the vault, so does its mapping: the transaction's
	// write slot may hold the mapping of a value it writes at id.
	mapping, err := n.storedMapping(ctx, n.namespace(), id, driver.FromStorage)
	if err != nil {
		return errors.Wrapf(err, "failed getting mapping [%s, %s]", n.namespace(), id)
	}

	raw, err = rootPreimage(raw, mapping)
	if err != nil {
		return errors.Wrapf(err, "failed recovering state [%s]", n.namespace())
	}

	logger.Debugf("AddInputByLinearID [%s,%s] [%s]", n.namespace(), id, logging.SHA256Base64(raw))
	err = unmarshalState(raw, state)
	if err != nil {
		return errors.Wrapf(err, "failed unmarshalling state [%s, %s] [%s]", n.namespace(), id, logging.SHA256Base64(raw))
	}

	err = n.unmarshalTags(rwSet, state, mapping)
	if err != nil {
		return errors.Wrapf(err, "failed unmarshalling tags [%s, %s]", n.namespace(), id)
	}

	// parse opts
	addInputOptions := &addInputOptions{}
	for _, opt := range opts {
		if err := opt(addInputOptions); err != nil {
			return errors.Wrapf(err, "failed parsing opts [%s, %s] [%s]", n.namespace(), id, logging.SHA256Base64(raw))
		}
	}
	if addInputOptions.certification {
		if err := n.certifyInput(ctx, id); err != nil {
			return errors.Wrapf(err, "failed certifying input [%s, %s] [%s]", n.namespace(), id, logging.SHA256Base64(raw))
		}
	}

	// add state info, even if the mapping is empty: an input slot tells
	// getInputMapping not to look in the write slot
	if err := n.setMapping(inputMappingType, n.namespace(), id, mapping); err != nil {
		return errors.Wrap(err, "failed setting meta mapping")
	}
	return nil
}

// AddOutput adds the passed state following the passed options.
// This corresponds to a write entry in the RWSet. The state, passed by value or behind
// any number of pointers, is encoded with Bytes if a pointer to its value is
// [Serializable], and as JSON otherwise. For a state with fields tagged state:"hash",
// Bytes runs on a copy made through JSON, which keeps only the exported fields and
// holds the hashes of the hashed ones. AddOutput returns an error if a struct nested in
// the state, such as an embedded struct, has a field tagged state:"hash": only the
// state's own exported fields can be hashed.
func (n *Namespace) AddOutput(ctx context.Context, st any, opts ...AddOutputOption) error {
	var err error
	rwSet, err := n.tx.RWSet(ctx)
	if err != nil {
		return errors.Wrap(err, "failed getting rw set")
	}

	// Get ID
	id, err := n.getStateID(st)
	if err != nil {
		return err
	}

	// parse opts
	options := &addOutputOptions{}
	for _, opt := range opts {
		if err := opt(options); err != nil {
			return errors.Wrapf(err, "failed parsing opts [%s, %s]", n.namespace(), id)
		}
	}

	encoded, mapping, err := n.marshalTags(rwSet, st)
	if err != nil {
		return errors.Wrap(err, "failed parsing tags")
	}

	// Encode
	raw, err := marshalState(encoded)
	if err != nil {
		return err
	}
	logger.Debugf("AddOutput [%s,%s][%t] [%s]", n.namespace(), id, options.hashHiding, logging.SHA256Base64(raw))

	switch {
	case options.hashHiding:
		hash := sha256.New()
		hash.Write(raw)
		rawHashed := hash.Sum(nil)

		// store preimage in mapping
		if len(mapping) == 0 {
			mapping = map[string][]byte{}
		}
		mapping["_root_"] = raw

		// store hash
		err = rwSet.SetState(ctx, n.namespace(), id, rawHashed)
		if err != nil {
			return err
		}
	default:
		err = rwSet.SetState(ctx, n.namespace(), id, raw)
		if err != nil {
			return err
		}
	}

	// Store mapping
	if err := n.setFieldMapping(n.namespace(), id, mapping); err != nil {
		return errors.Wrap(err, "failed setting meta mapping")
	}

	// set meta
	if err = n.setMeta(ctx, st, n.namespace(), id, options); err != nil {
		return errors.Wrap(err, "failed setting metadata")
	}

	return nil
}

// GetOutputAt populates the passed state with the content of the output in the passed position.
// For an output written with [WithHashHiding], it returns an error if the preimage in the
// transaction's transient data does not hash to the digest the transaction writes.
//
// Positions follow the order of the transaction's read-write set. Only the node
// that built the transaction sees the order in which the states were added; a
// node that receives it rebuilds the read-write set from its wire form, which
// orders the keys its own way. Use GetOutputByID to find a given state.
func (n *Namespace) GetOutputAt(ctx context.Context, index int, state any) error {
	rwSet, err := n.tx.RWSet(ctx)
	if err != nil {
		return errors.Wrap(err, "failed getting rw set")
	}
	k, raw, err := rwSet.GetWriteAt(n.namespace(), index)
	if err != nil {
		return errors.Wrapf(err, "failed getting state [%s, %d]", n.namespace(), index)
	}

	mapping, err := n.getOutputMapping(ctx, n.namespace(), k)
	if err != nil {
		return errors.Wrapf(err, "failed getting mapping [%s, %d] [%s]", n.namespace(), index, logging.SHA256Base64(raw))
	}

	raw, err = rootPreimage(raw, mapping)
	if err != nil {
		return errors.Wrapf(err, "failed recovering state [%s]", n.namespace())
	}

	logger.Debugf("GetOutputAt [%s,%d] [%s]", n.namespace(), index, logging.SHA256Base64(raw))
	err = unmarshalState(raw, state)
	if err != nil {
		return errors.Wrapf(err, "failed unmarshalling state [%s, %d] [%s]", n.namespace(), index, logging.SHA256Base64(raw))
	}

	err = n.unmarshalTags(rwSet, state, mapping)
	if err != nil {
		return errors.Wrapf(err, "failed unmarshalling tags [%s, %d] [%s]", n.namespace(), index, logging.SHA256Base64(raw))
	}

	return nil
}

// GetInputAt populates the passed state with the content of the input in the passed position.
// The content of the input is loaded from the vault. For a state written with [WithHashHiding],
// the vault holds a digest and the preimage comes from the transaction's transient data or,
// if that has none for the key, from the metadata this node holds for it; GetInputAt returns
// an error if the preimage does not hash to the digest.
//
// Positions follow the order of the transaction's read-write set. Only the node
// that built the transaction sees the order in which the states were added; a
// node that receives it rebuilds the read-write set from its wire form, which
// orders the keys its own way. Use GetInputByID to find a given state.
func (n *Namespace) GetInputAt(ctx context.Context, index int, state any) error {
	rwSet, err := n.tx.RWSet(ctx)
	if err != nil {
		return errors.Wrap(err, "failed getting rw set")
	}

	flag := true
	k, raw, err := rwSet.GetReadAt(ctx, n.namespace(), index)
	if err != nil {
		// check if the state is certified
		k2, err2 := rwSet.GetReadKeyAt(n.namespace(), index)
		if err2 != nil {
			return errors.Wrapf(errors.Join(err, err2), "failed getting state [%s, %d]", n.namespace(), index)
		}

		v, ok := n.certifiedInputs[k2]
		if !ok {
			return errors.Wrapf(err, "failed getting state [%s, %d]", n.namespace(), index)
		}
		k = k2
		raw = v
		// A certified input skips the vault lookup: a hash-hidden one decodes only if
		// the transient input slot, which AddInputByLinearID fills, carries its mapping.
		flag = false
	}

	mapping, err := n.getInputMapping(ctx, n.namespace(), k, flag)
	if err != nil {
		return errors.Wrapf(err, "failed getting mapping [%s, %d] [%s]", n.namespace(), index, logging.SHA256Base64(raw))
	}

	raw, err = rootPreimage(raw, mapping)
	if err != nil {
		return errors.Wrapf(err, "failed recovering state [%s]", n.namespace())
	}

	logger.Debugf("GetInputAt [%s,%d] [%s]", n.namespace(), index, logging.SHA256Base64(raw))
	err = unmarshalState(raw, state)
	if err != nil {
		return errors.Wrapf(err, "failed unmarshalling state [%s, %d] [%s]", n.namespace(), index, logging.SHA256Base64(raw))
	}

	err = n.unmarshalTags(rwSet, state, mapping)
	if err != nil {
		return errors.Wrapf(err, "failed unmarshalling tags [%s, %d] [%s]", n.namespace(), index, logging.SHA256Base64(raw))
	}

	return nil
}

// GetInputByID populates the passed state with the content of the input under
// the key id, decoded like GetInputAt. Unlike a position, the key names the same
// state on every node. It returns an error if the transaction
// does not read id.
func (n *Namespace) GetInputByID(ctx context.Context, id string, state any) error {
	inputs, err := n.Inputs(ctx)
	if err != nil {
		return err
	}
	for _, in := range inputs.inputs {
		if in.key == ID(id) {
			return in.State(ctx, state)
		}
	}
	return errors.Errorf("transaction does not read [%s:%s]", n.namespace(), id)
}

// GetOutputByID populates the passed state with the content the transaction
// writes under the key id. Unlike a position, the key names the same state on
// every node. It returns an error if the transaction does not write id or
// deletes it.
func (n *Namespace) GetOutputByID(ctx context.Context, id string, state any) error {
	outputs, err := n.Outputs(ctx)
	if err != nil {
		return err
	}
	for _, out := range outputs.outputs {
		if out.key != ID(id) {
			continue
		}
		if out.delete {
			return errors.Errorf("transaction deletes [%s:%s]", n.namespace(), id)
		}
		return out.State(ctx, state)
	}
	return errors.Errorf("transaction does not write [%s:%s]", n.namespace(), id)
}

// Delete adds to the transaction a write that deletes state, whose key is derived as
// [Namespace.AddOutput] derives it. The state must carry its key, as an AutoLinearState
// or a LinearState with its ID set does; for any other state the derived key is new and
// random (a LinearState without an ID is given it), so nothing stored is deleted. It
// returns an error if the read-write set cannot be obtained, the key cannot be derived,
// or the write fails.
func (n *Namespace) Delete(ctx context.Context, state any) error {
	var err error
	rwSet, err := n.tx.RWSet(ctx)
	if err != nil {
		return errors.Wrap(err, "failed getting rw set")
	}

	// Get ID
	id, err := n.getStateID(state)
	if err != nil {
		return err
	}

	// Delete
	logger.Debugf("Delete [%s,%s]", n.namespace(), id)
	err = rwSet.SetState(ctx, n.namespace(), id, nil)
	if err != nil {
		return err
	}
	return nil
}

// NumInputs returns the number of inputs (or reads in the RWSet) contained in this namespace.
// It returns an error if the transaction's RWSet cannot be obtained.
func (n *Namespace) NumInputs(ctx context.Context) (int, error) {
	rwSet, err := n.tx.RWSet(ctx)
	if err != nil {
		return 0, errors.Wrap(err, "failed getting rw set")
	}

	return rwSet.NumReads(n.namespace()), nil
}

// NumOutputs returns the number of outputs (or writes in the RWSet) contained in this namespace.
// It returns an error if the transaction's RWSet cannot be obtained.
func (n *Namespace) NumOutputs(ctx context.Context) (int, error) {
	rwSet, err := n.tx.RWSet(ctx)
	if err != nil {
		return 0, errors.Wrap(err, "failed getting rw set")
	}

	return rwSet.NumWrites(n.namespace()), nil
}

// Commands returns a stream containing the commands in this namespace.
// The commands are decoded from the header stored in the transaction's first
// parameter; it returns an error if that parameter is not a valid JSON header.
func (n *Namespace) Commands() (*CommandStream, error) {
	params := n.tx.Parameters()
	if len(params) == 0 {
		return &CommandStream{
			namespace: n,
			commands:  nil,
		}, nil
	}

	tx := &header{}
	if err := json.Unmarshal(params[0], tx); err != nil {
		return nil, errors.Wrap(err, "failed unmarshalling header entry")
	}
	return &CommandStream{
		namespace: n,
		commands:  tx.Commands,
	}, nil
}

// Outputs returns a stream containing the outputs in this namespace, in the
// order of GetOutputAt.
// It returns an error if the transaction's RWSet cannot be obtained or one of
// its writes cannot be read.
func (n *Namespace) Outputs(ctx context.Context) (*OutputStream, error) {
	rwSet, err := n.tx.RWSet(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "failed getting rw set")
	}

	var outputs []*Output
	for i := 0; i < rwSet.NumWrites(n.namespace()); i++ {
		k, v, err := rwSet.GetWriteAt(n.namespace(), i)
		if err != nil {
			return nil, errors.Wrapf(err, "failed getting [%d] write", i)
		}
		outputs = append(outputs, &Output{
			namespace: n,
			key:       ID(k),
			index:     i,
			delete:    len(v) == 0,
		})
	}

	return &OutputStream{namespace: n, outputs: outputs}, nil
}

// Inputs returns a stream containing the inputs in this namespace, in the
// order of GetInputAt.
// It returns an error if the transaction's RWSet cannot be obtained or one of
// its read keys cannot be read.
func (n *Namespace) Inputs(ctx context.Context) (*InputStream, error) {
	rwSet, err := n.tx.RWSet(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "failed getting rw set")
	}

	var inputs []*Input
	for i := 0; i < rwSet.NumReads(n.namespace()); i++ {
		k, err := rwSet.GetReadKeyAt(n.namespace(), i)
		if err != nil {
			return nil, errors.Wrapf(err, "failed getting [%d] read key", i)
		}
		inputs = append(inputs, &Input{
			namespace: n,
			index:     i,
			key:       ID(k),
		})
	}
	return &InputStream{n, inputs}, nil
}

// RWSet returns the read-write set of the transaction this namespace belongs to.
func (n *Namespace) RWSet(ctx context.Context) (*fabric.RWSet, error) {
	return n.tx.RWSet(ctx)
}

// GetService returns the service matching v from the transaction's service
// provider, as [view.ServiceProvider.GetService] describes.
func (n *Namespace) GetService(v any) (any, error) {
	return n.tx.GetService(v)
}

func (n *Namespace) getStateID(s any) (string, error) {
	// The state value can hold business data. The type is enough to see which branch runs.
	logger.Debugf("getStateID [%T]", s)
	defer logger.Debugf("getStateID...done")
	var key string
	var err error
	switch d := s.(type) {
	case AutoLinearState:
		logger.Debugf("AutoLinearState...")
		key, err = d.GetLinearID()
		if err != nil {
			return "", err
		}
	case LinearState:
		logger.Debugf("LinearState...")
		key = uuid.New()
		key = d.SetLinearID(key)
	case EmbeddingState:
		logger.Debugf("EmbeddingState...")
		return n.getStateID(d.GetState())
	default:
		logger.Debugf("default...")
		key = base64.StdEncoding.EncodeToString(uuid.NewBytes())
	}
	return key, nil
}

func (n *Namespace) setMeta(ctx context.Context, s any, namespace, key string, options *addOutputOptions) error {
	for _, handler := range n.metaHandlers {
		if err := handler.StoreMeta(ctx, n, s, namespace, key, options); err != nil {
			return errors.Wrapf(err, "failed storing meta for [%s:%s]", namespace, key)
		}
	}
	return nil
}

func (n *Namespace) namespace() string {
	chaincode, _ := n.tx.Chaincode()
	return chaincode
}

// rootPreimage returns the encoding of a state to decode. stored is the value
// the state has on the ledger, for an input, or in the transaction, for an
// output. If mapping carries a "_root_" preimage, as for a state written with
// WithHashHiding, the preimage is returned, but only if it hashes to stored:
// the mapping comes from the transaction's transient data, which the sender of
// a received transaction controls.
func rootPreimage(stored []byte, mapping map[string][]byte) ([]byte, error) {
	root := mapping["_root_"]
	if len(root) == 0 {
		return stored, nil
	}
	digest := sha256.Sum256(root)
	if !bytes.Equal(digest[:], stored) {
		return nil, errors.New("the preimage in the transaction does not match the stored state")
	}
	return root, nil
}
