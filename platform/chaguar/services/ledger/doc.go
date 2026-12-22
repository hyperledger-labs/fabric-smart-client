/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package ledger reads the ledger of a Chaguar network: its height, its blocks, and the
// transactions they hold. [Provider] builds one fabric/driver Ledger per network, which
// asks one of the network's configured committers and, when that one is unavailable,
// retries once, on another one if one is healthy.
// The Chaguar SDK registers the Provider; views get it with [GetProvider].
package ledger
