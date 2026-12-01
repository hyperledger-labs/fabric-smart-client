/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package transaction

import (
	"github.com/hyperledger/fabric-x-common/protoutil"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// computeTxID returns the txID of a Chaguar transaction with nonce and creator on ch:
// protoutil.ComputeTxID over nonce and the creator encoding that envelopeCreator returns.
// That is the encoding the envelope's SignatureHeader carries, and the Chaguar orderer
// refuses an envelope whose txID is not derived from it.
func computeTxID(ch driver.Channel, nonce, creator []byte) (string, error) {
	c, err := envelopeCreator(ch, creator)
	if err != nil {
		return "", err
	}
	return protoutil.ComputeTxID(nonce, c), nil
}

// envelopeCreator returns creator, a serialized MSP identity, as a Chaguar envelope's
// SignatureHeader carries it: see toMSPSignerIdentityWithCertificateID. The membership of
// ch tells whether creator's MSP is Idemix.
func envelopeCreator(ch driver.Channel, creator []byte) ([]byte, error) {
	membership := ch.ChannelMembership()
	if membership == nil {
		return nil, errors.Errorf("no channel membership for channel [%s]", ch.Name())
	}
	c, err := toMSPSignerIdentityWithCertificateID(creator, membership.IsIdemixMSP)
	if err != nil {
		return nil, errors.Wrap(err, "converting creator to cached identity")
	}
	return c, nil
}
