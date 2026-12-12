/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package viewservice

import (
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/lookup"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o ../../../../internal/view/mock/view_stream.go -fake-name ViewStream . Stream

// Stream connects a view to the client that started it with client.Client.StreamCallView;
// [GetStream] returns it to that view. Messages travel as JSON, in order in each direction.
//
// Implemented by FSC only; methods may be added in minor releases.
type Stream interface {
	// Recv blocks until the client sends its next message and decodes it into m. It returns
	// an error once the client has closed the stream or the call has ended.
	Recv(m any) error
	// Send encodes m as JSON and sends it to the client.
	Send(m any) error
}

// GetStream returns the stream registered in sp, or an error if there is none.
func GetStream(sp view.ServiceProvider) (Stream, error) {
	return lookup.Get[Stream](sp)
}
