/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import (
	"context"
	"slices"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
)

// InputHasIDPrefixFilter returns a filter that selects the inputs whose ID has
// prefix, as [ID.HasPrefix] decides.
func InputHasIDPrefixFilter(prefix string) func(i *Input) bool {
	return func(i *Input) bool {
		return i.key.HasPrefix(prefix)
	}
}

// ID is the key of a state.
type ID string

// HasPrefix reports whether i is a composite key whose object type is prefix
// and that has at least one attribute.
func (i ID) HasPrefix(prefix string) bool {
	p, attrs, err := fabric.SplitCompositeKey(string(i))
	if err != nil {
		return false
	}
	if len(attrs) == 0 {
		return false
	}

	return p == prefix
}

// IDs is a list of state keys.
type IDs []ID

// Count returns the number of keys.
func (i IDs) Count() int {
	return len(i)
}

// Match reports whether i and keys have the same length and every key of i is
// in keys.
func (i IDs) Match(keys IDs) bool {
	if len(i) != len(keys) {
		return false
	}
	for _, id := range i {
		found := slices.Contains(keys, id)
		if !found {
			return false
		}
	}

	return true
}

// Filter returns the keys for which f returns true, in order.
func (i IDs) Filter(f func(k ID) bool) IDs {
	var filtered IDs
	for _, output := range i {
		if f(output) {
			filtered = append(filtered, output)
		}
	}
	return filtered
}

// Output is a state that a namespace of a transaction writes or deletes, as
// [OutputStream.At] returns it. Get it from OutputStream.At; the zero value is
// not usable.
type Output struct {
	namespace *Namespace
	key       ID
	index     int
	delete    bool
}

// State unmarshals the output into state. A nil receiver, as returned by
// OutputStream.At for an out-of-range position, is reported as an error.
func (o *Output) State(ctx context.Context, state any) error {
	if o == nil {
		return errors.New("output not found")
	}
	return o.namespace.GetOutputAt(ctx, o.index, state)
}

// IsDelete reports whether the output deletes its state.
func (o *Output) IsDelete() bool {
	return o.delete
}

// ID returns the key of the output's state.
func (o *Output) ID() ID {
	return o.key
}

// OutputStream holds the outputs of a namespace in the order of the transaction. Get it
// from [Namespace.Outputs]; its zero value holds nothing.
type OutputStream struct {
	namespace *Namespace
	outputs   []*Output
}

// Filter returns a stream of output filtered applying the passed filter
func (o *OutputStream) Filter(f func(t *Output) bool) *OutputStream {
	var filtered []*Output
	for _, output := range o.outputs {
		if f(output) {
			filtered = append(filtered, output)
		}
	}
	return &OutputStream{namespace: o.namespace, outputs: filtered}
}

// Deleted returns the outputs that are deletes
func (o *OutputStream) Deleted() *OutputStream {
	var filtered []*Output
	for _, output := range o.outputs {
		if output.delete {
			filtered = append(filtered, output)
		}
	}
	return &OutputStream{namespace: o.namespace, outputs: filtered}
}

// Written returns the outputs that are not deletes
func (o *OutputStream) Written() *OutputStream {
	var filtered []*Output
	for _, output := range o.outputs {
		if !output.delete {
			filtered = append(filtered, output)
		}
	}
	return &OutputStream{namespace: o.namespace, outputs: filtered}
}

// Count returns the number of outputs in this stream
func (o *OutputStream) Count() int {
	return len(o.outputs)
}

// At returns the output at the passed position, or nil if it is out of range.
// State reports a nil receiver as an error, but ID and IsDelete dereference it,
// so check the result before calling those.
func (o *OutputStream) At(index int) *Output {
	if index < 0 || index >= len(o.outputs) {
		return nil
	}
	return o.outputs[index]
}

// IDs returns the IDs of the outputs in this stream
func (o *OutputStream) IDs() IDs {
	var filtered []ID
	for _, output := range o.outputs {
		filtered = append(filtered, output.key)
	}
	return filtered
}

// Input is a state that a namespace of a transaction reads, as [InputStream.At]
// returns it. Get it from InputStream.At; the zero value is not usable.
type Input struct {
	namespace *Namespace
	index     int
	key       ID
}

// VerifyCertification verifies this input's certification. A nil receiver is
// reported as an error.
func (i *Input) VerifyCertification(ctx context.Context) error {
	if i == nil {
		return errors.New("input not found")
	}
	return i.namespace.VerifyInputCertificationAt(ctx, i.index, string(i.key))
}

// State unmarshals the input into state. A nil receiver is reported as an error.
func (i *Input) State(ctx context.Context, state any) error {
	if i == nil {
		return errors.New("input not found")
	}
	return i.namespace.GetInputAt(ctx, i.index, state)
}

// ID returns the key of the input's state.
func (i *Input) ID() ID {
	return i.key
}

// InputStream holds the inputs of a namespace in the order of the transaction. Get it
// from [Namespace.Inputs]; its zero value holds nothing.
type InputStream struct {
	namespace *Namespace
	inputs    []*Input
}

// Filter returns a stream of inputs filtered applying the passed filter
func (s *InputStream) Filter(f func(t *Input) bool) *InputStream {
	var filtered []*Input
	for _, output := range s.inputs {
		if f(output) {
			filtered = append(filtered, output)
		}
	}
	return &InputStream{namespace: s.namespace, inputs: filtered}
}

// Count returns the number of inputs in this stream
func (s *InputStream) Count() int {
	return len(s.inputs)
}

// At returns the input at the passed position, or nil if it is out of range.
// See [OutputStream.At].
func (s *InputStream) At(i int) *Input {
	if i < 0 || i >= len(s.inputs) {
		return nil
	}
	return s.inputs[i]
}

// IDs returns the IDs of the inputs in this stream
func (s *InputStream) IDs() IDs {
	var filtered []ID
	for _, i := range s.inputs {
		filtered = append(filtered, i.key)
	}
	return filtered
}

// CommandStream holds the commands of a namespace in the order of the transaction. Get it
// from [Namespace.Commands]; its zero value holds nothing.
type CommandStream struct {
	namespace *Namespace
	commands  []*Command
}

// Filter returns a stream of commands filtered applying the passed filter
func (s *CommandStream) Filter(f func(t *Command) bool) *CommandStream {
	var filtered []*Command
	for _, command := range s.commands {
		if f(command) {
			filtered = append(filtered, command)
		}
	}
	return &CommandStream{namespace: s.namespace, commands: filtered}
}

// Count returns the number of commands in this stream
func (s *CommandStream) Count() int {
	return len(s.commands)
}

// At returns the command at the passed position, or nil if it is out of range,
// so check the result before using it.
func (s *CommandStream) At(i int) *Command {
	if i < 0 || i >= len(s.commands) {
		return nil
	}
	return s.commands[i]
}
