/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/integration/assert"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/chaincode"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
)

var logger = logging.MustGetLogger()

type EventsView struct {
	*Events
}

type Events struct {
	Function  string
	EventName string
}

type EventReceived struct {
	Event *fdriver.ChaincodeEvent
}

func (c *EventsView) Call(viewCtx view.Context) (any, error) {
	wg := sync.WaitGroup{}
	wg.Add(1)
	var eventReceived *fdriver.ChaincodeEvent
	var eventError error

	// Register for events
	callBack := func(event *fdriver.ChaincodeEvent) (bool, error) {
		logger.Debugf("Chaincode Event Received in callback %s", event.EventName)
		if event.Err != nil {
			logger.Debugf("chaincode event callback received error [%s]", event.Err)
			eventError = event.Err
			wg.Done()
			return true, nil //nolint:nilerr // event.Err is captured in eventError for the test's own assertions below; the callback's error return only makes the listener goroutine log it (see RegisterChaincodeEvents), so returning it here would just duplicate that log, not change test behaviour.
		}

		if event.EventName == c.EventName {
			eventReceived = event
			wg.Done()
			return true, nil
		}

		return false, nil
	}

	// Test timeout
	ctx, cancelFunc := context.WithTimeout(viewCtx.Context(), 10*time.Second)
	defer cancelFunc()
	_, err := viewservice.WrapContext(ctx, viewCtx).RunView(chaincode.NewListenToEventsView("events", callBack))
	assert.NoError(err, "failed to listen to events")
	wg.Wait()
	assert.Error(eventError, "expected error to have happened")
	assert.Equal(errors.Cause(eventError), context.DeadlineExceeded, "expected deadline exceeded error")
	cancelFunc()

	// Now invoke the chaincode
	// Invoke the chaincode
	wg.Add(1)
	eventReceived = nil
	eventError = nil
	ctx1, cancelFunc1 := context.WithTimeout(viewCtx.Context(), 1*time.Minute)
	defer cancelFunc1()
	_, err = viewservice.WrapContext(ctx1, viewCtx).RunView(chaincode.NewListenToEventsView("events", callBack))
	assert.NoError(err, "failed to listen to events")
	_, err = viewCtx.RunView(
		chaincode.NewInvokeView(
			"events",
			c.Function,
		),
	)
	assert.NoError(err, "Failed Running Invoke View")
	wg.Wait()
	assert.NoError(eventError, "expected error to not have happened")
	assert.NotNil(eventReceived, "expected to have received an event")

	return &EventReceived{
		Event: eventReceived,
	}, nil
}

type EventsViewFactory struct{}

func (*EventsViewFactory) NewView(in []byte) (view.View, error) {
	f := &EventsView{Events: &Events{}}
	err := json.Unmarshal(in, f)
	assert.NoError(err, "failed unmarshalling input")
	return f, nil
}
