/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package protos holds the protobuf messages of Chaguar transactions (package fsc.chaguar.v1)
// and the Chaguar transaction format, which its init function registers with
// fabric/protos.RegisterTransactionFormat under the driver name "chaguar" (Platform). A Chaguar
// transaction is exchanged and stored as a fabric/protos.TransactionEnvelope whose payload is a
// Transaction. Importing the package, as the Chaguar transaction core does, makes the format
// available to every conversion in the process.
//
// The init function also registers "fabricx", the name v0.31 nodes write and older stored
// envelopes carry, as an alias of "chaguar" (fabric/protos.RegisterPlatformAlias), so that
// envelopes and finality requests naming either decode on a Chaguar network, and step 3 of the
// endorse-tx store renames stored "fabricx" transactions to "chaguar". The preamble component of
// the platform is published as both "chaguar" and "fabricx"; the preamble package holds both
// names.
package protos

import (
	"encoding/json"

	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	fprotos "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/protos"
)

// Platform is the driver name of Chaguar networks, as driver.ChannelKey.Platform holds it.
const Platform = "chaguar"

func init() {
	fprotos.RegisterTransactionFormat(Platform, fprotos.TransactionFormat{
		ToPayload: toPayload,
		ToJSON:    toJSON,
	})
	fprotos.RegisterPlatformAlias("fabricx", Platform)
}

// txJSON has the JSON field names of a Chaguar Transaction: the fields it shares with Fabric
// and the Key it carries at its top level.
type txJSON struct {
	fprotos.TxJSON
	Key *driver.ChannelKey `json:",omitempty"`
}

// deterministic marshals payloads, which are stored and compared.
var deterministic = proto.MarshalOptions{Deterministic: true}

// toPayload decodes raw, the JSON of a Chaguar Transaction, strictly, and returns it as a
// marshaled Transaction with the key it carries.
func toPayload(raw []byte) ([]byte, *driver.ChannelKey, error) {
	var tx txJSON
	if err := fprotos.DecodeStrict(raw, &tx); err != nil {
		return nil, nil, errors.Wrap(err, "decode transaction JSON")
	}
	base, err := tx.ToMessage()
	if err != nil {
		return nil, nil, err
	}
	payload, err := deterministic.Marshal(&Transaction{Base: base})
	if err != nil {
		return nil, nil, errors.Wrap(err, "marshal transaction")
	}
	return payload, tx.Key, nil
}

// toJSON returns the JSON of the Chaguar Transaction env carries, with a key only when env has
// a genesis hash. It fails as fprotos.TxJSONFromMessage does, including on a channel that
// differs from the signed proposal's, and on a payload without a base transaction.
func toJSON(env *fprotos.TransactionEnvelope) ([]byte, error) {
	msg := &Transaction{}
	if err := proto.Unmarshal(env.GetPayload(), msg); err != nil {
		return nil, errors.Wrap(err, "unmarshal transaction")
	}
	if msg.GetBase() == nil {
		return nil, errors.New("transaction envelope carries no transaction")
	}
	tx, err := fprotos.TxJSONFromMessage(msg.GetBase(), env)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(&txJSON{TxJSON: *tx, Key: fprotos.EnvelopeKey(env)})
	if err != nil {
		return nil, errors.Wrap(err, "marshal transaction JSON")
	}
	return raw, nil
}
