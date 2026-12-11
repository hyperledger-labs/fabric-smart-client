/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package transaction

import (
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/protoutil"
	"github.com/hyperledger-labs/fabric-smart-client/internal/nonce"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

func ComputeTxID(id *driver.TxIDComponents) string {
	if len(id.Nonce) == 0 {
		n, err := nonce.Random()
		if err != nil {
			panic(err)
		}
		id.Nonce = n
	}
	return protoutil.ComputeTxID(id.Nonce, id.Creator)
}
