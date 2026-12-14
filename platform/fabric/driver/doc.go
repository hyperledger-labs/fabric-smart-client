/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package driver holds the contracts of the Fabric platform: networks, channels,
// transactions and their services, and the ledger contracts Chaguar shares with
// it: vault, query executor, read-write set and finality listeners, and the
// ledger identifiers they use (TxID, BlockNum, TxNum, RawVersion). Namespaces,
// keys and values are the types of platform/view/services/storage/driver.
//
// FSC's ledger drivers implement this package. Applications implement only the
// extension points [FinalityListener], [Processor] and [VerifierProvider],
// which never gain methods. Every other interface says in its doc that FSC
// implements it, and may gain methods in a minor release.
package driver
