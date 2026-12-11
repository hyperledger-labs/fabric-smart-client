/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package rwset

import (
	"context"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o mock/rwset_inspector.go -fake-name RWSetInspector . RWSetInspector

// RWSetInspector builds a read-write set from its marshalled form.
type RWSetInspector interface {
	NewRWSetFromBytes(ctx context.Context, txID driver.TxID, rwset []byte) (driver.RWSet, error)
	InspectRWSet(ctx context.Context, rwsetBytes []byte, namespaces ...vstore.Namespace) (driver.RWSet, error)
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o mock/rwset_payload_handler.go -fake-name RWSetPayloadHandler . RWSetPayloadHandler

// RWSetPayloadHandler loads the read-write set of a transaction payload of one header type.
type RWSetPayloadHandler interface {
	Load(ctx context.Context, payl *cb.Payload, header *cb.ChannelHeader) (driver.RWSet, driver.ProcessTransaction, error)
}
