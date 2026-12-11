/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package nonce

import (
	"crypto/rand"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

// Size is the length of the nonces Random returns.
const Size = 24

// Random returns Size random bytes from crypto/rand.
func Random() ([]byte, error) {
	nonce := make([]byte, Size)
	if _, err := rand.Read(nonce); err != nil {
		return nil, errors.Wrap(err, "error getting random bytes")
	}
	return nonce, nil
}
