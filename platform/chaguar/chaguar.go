/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package chaguar holds the driver name and the key-version encoding of the Chaguar
// platform. An application uses a Chaguar network through platform/fabric, as it uses a
// Fabric network: the Chaguar driver implements the contracts of platform/fabric/driver,
// and platform/chaguar/sdk wires it into the Fabric module. The services only Chaguar
// has, which applications call directly, are in platform/chaguar/services/queryservice,
// platform/chaguar/services/finality and platform/chaguar/services/ledger.
//
// Importing this package registers the Chaguar transaction format.
//
// Where the contracts of platform/fabric/driver leave a choice to the driver, the Chaguar
// driver behaves as follows:
//
//   - Committer.ProcessNamespace does nothing and returns nil: the node does not
//     replay the channel.
//   - Ledger.GetTransactionByID returns an error wrapping ErrTxNotFound when the
//     committer has no transaction with the ID.
//   - Finality.IsFinal gives up when the notification service settles the
//     transaction as Unknown without a verdict, for instance after
//     notificationService.requestTimeout or notificationService.listenerTTL, when
//     the committer refuses the subscription, or when the manager stops, with an
//     error wrapping ErrFinalityTimeout. A REJECTED_DUPLICATE_TX_ID verdict that
//     the node did not check against its vault does not wrap
//     ErrTransactionInvalid.
//   - A FinalityListener gets a ctx with a deadline; a listener added for a
//     transaction the query service already reports as final runs on its own
//     goroutine, on a ctx without one.
//   - The writes of an RWSet and AddReadAt may query the ledger the first time they
//     touch a namespace, to pin its version.
//   - Until the config monitor has put a channel configuration in force,
//     ChannelMembership.CheckACL reports ErrNotInitialized, or ErrConfigRejected
//     once a configuration has arrived and failed validation.
//   - The transaction factory computes an empty TransactionSpec.TxID only when
//     Creator is set, and sends ProposalSpec.Version as given.
//   - RWSet.GetState and RWSet.GetStateMetadata default to FromBoth, so an RWSet
//     sees its own writes; Fabric defaults to FromStorage.
//   - QueryExecutor.GetStateMetadata returns nil metadata, and
//     QueryExecutor.GetStateRange returns an error.
//   - Vault.Statuses returns one entry per txID, in the order given, with code
//     Unknown for a transaction the committer does not know.
package chaguar

import "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/chaguarpb"

const (
	// DriverName is the name of the Chaguar driver; its transactions use the format
	// registered under this name.
	DriverName = chaguarpb.Platform
)
