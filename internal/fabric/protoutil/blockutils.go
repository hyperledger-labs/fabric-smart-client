/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package protoutil

import (
	"crypto/sha256"
	"encoding/asn1"
	"math/big"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

type asn1Header struct {
	Number       *big.Int
	PreviousHash []byte
	DataHash     []byte
}

// BlockHeaderHash returns the SHA-256 hash of the ASN.1 encoding of b, the hash
// a block's successor stores as its previous hash.
func BlockHeaderHash(b *cb.BlockHeader) ([]byte, error) {
	raw, err := asn1.Marshal(asn1Header{
		PreviousHash: b.PreviousHash,
		DataHash:     b.DataHash,
		Number:       new(big.Int).SetUint64(b.Number),
	})
	if err != nil {
		return nil, errors.Wrap(err, "failed encoding block header")
	}
	sum := sha256.Sum256(raw)
	return sum[:], nil
}
