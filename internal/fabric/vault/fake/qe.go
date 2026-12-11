/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fake

import (
	"context"
	"encoding/binary"

	fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type QE struct {
	State    driver.VaultValue
	Metadata map[string][]byte
}

func NewQE() QE {
	return QE{
		State: driver.VaultValue{
			Raw:     []byte("raw"),
			Version: blockTxIndexToBytes(1, 1),
		},
		Metadata: map[string][]byte{
			"md": []byte("meta"),
		},
	}
}

func (qe QE) GetStateMetadata(context.Context, vstore.Namespace, vstore.PKey) (vstore.Metadata, driver.RawVersion, error) {
	return qe.Metadata, blockTxIndexToBytes(1, 1), nil
}

func (qe QE) GetState(_ context.Context, _ vstore.Namespace, pkey vstore.PKey) (*driver.VaultRead, error) {
	return &driver.VaultRead{
		Key:     pkey,
		Raw:     qe.State.Raw,
		Version: qe.State.Version,
	}, nil
}

func (QE) Done() error {
	return nil
}

type TxStatusStore struct{}

func (TxStatusStore) GetTxStatus(_ context.Context, txID driver.TxID) (*fstore.TxStatus, error) {
	return &fstore.TxStatus{TxID: txID, Code: 1}, nil
}

func blockTxIndexToBytes(block driver.BlockNum, txNum driver.TxNum) []byte {
	buf := make([]byte, 8)
	binary.BigEndian.PutUint32(buf[:4], uint32(block))
	binary.BigEndian.PutUint32(buf[4:], uint32(txNum))
	return buf
}
