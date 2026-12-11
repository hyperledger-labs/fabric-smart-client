/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package ledger reads the ledger of a Chaguar network: its height, its blocks, and the
// transactions they hold. [Provider] builds one fabric/driver Ledger per network, which asks a
// committer of the node's organization and retries on another one when it is unavailable.
// The Chaguar SDK registers the Provider; views get it with [GetLedgerProvider].
package ledger
