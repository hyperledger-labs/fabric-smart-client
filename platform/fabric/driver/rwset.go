/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"

	"github.com/hyperledger/fabric-protos-go-apiv2/common"
)

type (
	RWSetPayloadHandlerProvider = func(network, channel string, v RWSetInspector) RWSetPayloadHandler
)

type RWSetInspector interface {
	NewRWSetFromBytes(ctx context.Context, txID TxID, rwset []byte) (RWSet, error)
	InspectRWSet(ctx context.Context, rwsetBytes []byte, namespaces ...Namespace) (RWSet, error)
}

type RWSetPayloadHandler interface {
	Load(ctx context.Context, payl *common.Payload, header *common.ChannelHeader) (RWSet, ProcessTransaction, error)
}

type RWSetLoader interface {
	AddHandlerProvider(headerType common.HeaderType, handlerProvider RWSetPayloadHandlerProvider) error
	GetRWSetFromEvn(ctx context.Context, txID TxID) (RWSet, ProcessTransaction, error)
	GetRWSetFromETx(ctx context.Context, txID TxID) (RWSet, ProcessTransaction, error)
	GetInspectingRWSetFromEvn(ctx context.Context, id TxID, envelopeRaw []byte) (RWSet, ProcessTransaction, error)
}
