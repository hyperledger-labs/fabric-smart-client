/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package pingpong

import (
	"github.com/hyperledger-labs/fabric-smart-client/integration/assert"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	viewservice "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/view"
)

type StreamerView struct{}

func (*StreamerView) Call(viewCtx view.Context) (any, error) {
	stream, err := viewservice.GetStream(viewCtx)
	if err != nil {
		return nil, err
	}
	assert.NoError(stream.Send("hello"), "failed to send hello")
	var msg string
	assert.NoError(stream.Recv(&msg), "failed to receive message")
	assert.Equal("ciao", msg)

	return "OK", nil
}

// StreamerViewFactory is the factory of Initiator views
type StreamerViewFactory struct{}

// NewView returns a new instance of the Initiator view
func (*StreamerViewFactory) NewView(_ []byte) (view.View, error) {
	return &StreamerView{}, nil
}
