/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault

import fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"

// The read-write set model is part of the Fabric driver API.
type (
	ReadWriteSet             = fdriver.ReadWriteSet
	MetaWrites               = fdriver.MetaWrites
	KeyedMetaWrites          = fdriver.KeyedMetaWrites
	NamespaceKeyedMetaWrites = fdriver.NamespaceKeyedMetaWrites
	MetaWriteSet             = fdriver.MetaWriteSet
	NamespaceWrites          = fdriver.NamespaceWrites
	Writes                   = fdriver.Writes
	WriteSet                 = fdriver.WriteSet
	Version                  = fdriver.Version
	NamespaceReads           = fdriver.NamespaceReads
	Reads                    = fdriver.Reads
	ReadSet                  = fdriver.ReadSet
)

// EmptyRWSet returns a read-write set with no reads, writes or metadata writes.
func EmptyRWSet() ReadWriteSet { return fdriver.EmptyRWSet() }
