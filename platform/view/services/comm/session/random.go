/*
Copyright IBM Corp. 2016 All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package session

import (
	"crypto/rand"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

const (
	// nonceSize is the default nonceSize
	nonceSize = 24
)

// getRandomBytes returns n random looking bytes
func getRandomBytes(n int) ([]byte, error) {
	key := make([]byte, n)

	// TODO: rand could fill less bytes then n
	_, err := rand.Read(key)
	if err != nil {
		return nil, errors.Wrap(err, "error getting random bytes")
	}

	return key, nil
}

// GetRandomNonce returns 24 random bytes.
func GetRandomNonce() ([]byte, error) {
	return getRandomBytes(nonceSize)
}
