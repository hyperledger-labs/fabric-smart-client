/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package viewservice

import (
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/lookup"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/stream.go -fake-name Stream . Stream

// Stream models a communication stream.
type Stream interface {
	// Recv receives a message from the stream.
	Recv(m any) error
	// Send sends a message to the stream.
	Send(m any) error
}

// GetStream returns the stream registered in sp, or an error if there is none.
func GetStream(sp driver.Provider) (Stream, error) {
	return lookup.Get[Stream](sp)
}
