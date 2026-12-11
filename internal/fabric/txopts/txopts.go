/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package txopts holds the options of a Fabric transaction, which the fabric.With*
// options set. It lets the endorser read options that applications can only build.
package txopts

import (
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// Options are the options of a new or decoded Fabric transaction.
type Options struct {
	// Network names the local network; empty selects the default one.
	Network         string
	Creator         view.Identity
	Nonce           []byte
	TxID            string
	Channel         string
	TransactionType driver.TransactionType
}

// Compile compiles opts, a []fabric.TransactionOption. platform/fabric sets it from
// init, since this package cannot name its option type.
var Compile func(opts any) (*Options, error)
