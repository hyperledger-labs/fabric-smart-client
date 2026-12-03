/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package events

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/integration/fabric/events/views"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/common"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

type ViewClient interface {
	CallView(ctx context.Context, fid string, in []byte) (any, error)
}

type Client struct {
	id view.Identity
	c  ViewClient
}

func NewClient(c ViewClient, id view.Identity) *Client {
	return &Client{c: c, id: id}
}

func (c *Client) EventsView(chaincodeFunction, eventName string) (any, error) {
	event, err := c.c.CallView(context.Background(), "EventsView", common.JSONMarshall(&views.Events{
		Function:  chaincodeFunction,
		EventName: eventName,
	}))
	return event, err
}

func (c *Client) MultipleListenersView(chaincodeFunction, eventName string, listenerCount int) (any, error) {
	event, err := c.c.CallView(context.Background(), "MultipleListenersView", common.JSONMarshall(&views.MultipleListeners{
		Function:      chaincodeFunction,
		EventName:     eventName,
		ListenerCount: listenerCount,
	}))
	return event, err
}

func (c *Client) MultipleEventsView(chaincodeFunctions []string, eventCount uint8) (any, error) {
	event, err := c.c.CallView(context.Background(), "MultipleEventsView", common.JSONMarshall(&views.MultipleEvents{
		Functions:  chaincodeFunctions,
		EventCount: eventCount,
	}))
	return event, err
}
