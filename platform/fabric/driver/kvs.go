/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"fmt"

	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type Key struct {
	Network string
	Channel string
	TxID    dbdriver.TxID
}

func (k Key) UniqueKey() string {
	return fmt.Sprintf("%s.%s.%s", k.Network, k.Channel, k.TxID)
}

type MetadataStore interface {
	dbdriver.MetadataStore[Key, TransientMap]
}

type EnvelopeStore interface {
	dbdriver.EnvelopeStore[Key]
}

type EndorseTxStore interface {
	dbdriver.EndorseTxStore[Key]
}
