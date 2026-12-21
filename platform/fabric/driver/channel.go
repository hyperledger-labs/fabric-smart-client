/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import "context"

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/channel.go -fake-name Channel . Channel

// Channel gives access to Fabric channel related information
//
// Implemented by FSC only; methods may be added in minor releases.
type Channel interface {
	// Name returns the name of the channel this instance is bound to
	Name() string

	// Committer returns the committer of this channel.
	Committer() Committer

	// Vault returns the vault of this channel.
	Vault() Vault

	// Delivery returns the delivery service of this channel.
	Delivery() Delivery

	// Ledger returns access to the ledger of this channel.
	Ledger() Ledger

	// Finality returns the finality service of this channel.
	Finality() Finality

	// ChannelMembership returns the membership of this channel.
	ChannelMembership() ChannelMembership

	// ChaincodeManager returns the chaincodes of this channel, or nil on a driver
	// without chaincodes, such as Chaguar.
	ChaincodeManager() ChaincodeManager

	// RWSetLoader returns the loader of the read-write sets of this channel's
	// transactions.
	RWSetLoader() RWSetLoader

	// EnvelopeService returns the store of this channel's transaction envelopes.
	EnvelopeService() EnvelopeService

	// TransactionService returns the store of this channel's endorser transactions.
	TransactionService() EndorserTransactionService

	// MetadataService returns the store of this channel's transaction metadata.
	MetadataService() MetadataService

	// ChannelKey returns the key that identifies this channel to other nodes. It
	// fails while block 0 of the channel cannot be read, and when ctx ends before
	// block 0 is read.
	ChannelKey(ctx context.Context) (*ChannelKey, error)

	// Close stops the channel's services and closes its vault.
	Close() error
}
