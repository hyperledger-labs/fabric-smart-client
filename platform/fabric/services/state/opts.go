/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

type addOutputOptions struct {
	contract   string
	hashHiding bool
	sbe        bool
}

// AddOutputOption configures a single call to [Namespace.AddOutput]. An option that
// returns an error aborts the call before anything is written.
type AddOutputOption func(*addOutputOptions) error

// WithContract records contract as the name of the contract governing the output,
// under the "contract" key of the output's state metadata. On Chaguar, which
// commits no state metadata, the option has no effect.
func WithContract(contract string) AddOutputOption {
	return func(o *addOutputOptions) error {
		o.contract = contract
		return nil
	}
}

// WithHashHiding stores the SHA-256 digest of the encoded state on the ledger in
// place of the state itself, and keeps the preimage in the transaction's transient
// data. Recovering the state requires that transient data; the ledger alone yields
// only the digest. A reader uses a preimage only if it hashes to the digest. A
// transaction can read a hash-hidden state and write it again, because it keeps
// the preimages of the value read and of the value written in separate entries.
//
// This hides the whole state. A single []byte field is hidden the same way by tagging
// it state:"hash", independently of this option; [Namespace.AddOutput] returns an
// error if that tag appears on a field of any other type, or on a field of a struct
// nested in the state.
func WithHashHiding() AddOutputOption {
	return func(o *addOutputOptions) error {
		o.hashHiding = true
		return nil
	}
}

// WithStateBasedEndorsement sets the output's validation parameter to a state-based
// endorsement policy requiring every owner of the state to endorse, replacing any
// policy already stored there.
//
// The state must implement [Ownable]; for any other state the option has no effect.
// On Chaguar, which commits no state metadata, it has no effect either.
func WithStateBasedEndorsement() AddOutputOption {
	return func(o *addOutputOptions) error {
		o.sbe = true
		return nil
	}
}

type addInputOptions struct {
	certification bool
}

// AddInputOption configures a single call to [Namespace.AddInputByLinearID]. An option
// that returns an error aborts the call.
type AddInputOption func(*addInputOptions) error

// WithCertification certifies the input, so the other parties can check that the value
// read is the committed one. The certification is produced before the call returns, and a
// failure to produce it fails the call. On a Fabric network the chaincode certifier produces
// it; on another driver the [Certifier] registered as a service does, or the chaincode
// certifier if none is registered.
func WithCertification() AddInputOption {
	return func(o *addInputOptions) error {
		o.certification = true
		return nil
	}
}
