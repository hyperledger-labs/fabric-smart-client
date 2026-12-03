/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package libp2p

import (
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/pem"
	"os"

	"github.com/libp2p/go-libp2p/core/crypto"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
)

func newCryptoPrivKeyFromMSP(secretKeyPath string) (crypto.PrivKey, error) {
	logger.Debugf("libp2p: loading private key from...")
	fileCont, err := os.ReadFile(secretKeyPath)
	if err != nil {
		return nil, err
	}
	if len(fileCont) == 0 {
		return nil, errors.New("invalid pem, it must be different from nil")
	}
	block, _ := pem.Decode(fileCont)
	if block == nil {
		return nil, errors.Errorf("failed decoding pem, block must be different from nil [%s]", secretKeyPath)
	}

	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}

	ecdsaKey, ok := k.(*ecdsa.PrivateKey)
	if !ok {
		return nil, errors.Errorf("unsupported private key type [%T]: the libp2p host needs an ECDSA fsc.identity key, use the websocket host for ML-DSA", k)
	}
	priv, _, err := crypto.ECDSAKeyPairFromKey(ecdsaKey)
	if err != nil {
		return nil, err
	}

	logger.Debugf("libp2p: successfully loaded private")
	return priv, nil
}
