/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import "context"

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o mock/listener.go -fake-name Listener . Listener
//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o mock/event.go -fake-name Event . Event

// Subscriber registers listeners for the events published on a topic.
type Subscriber interface {
	// Subscribe makes receiver get the events published on topic.
	Subscribe(topic string, receiver Listener)
	// Unsubscribe stops receiver from getting the events published on topic.
	Unsubscribe(topic string, receiver Listener)
}

// Publisher publishes events to the listeners of their topic.
type Publisher interface {
	// Publish hands event to the listeners subscribed to its topic.
	Publish(ctx context.Context, event Event)
}

// Listener receives the events of the topics it is subscribed to.
type Listener interface {
	// OnReceive is called with each event published on a subscribed topic.
	OnReceive(ctx context.Context, event Event)
}

// Event is a message published on a topic.
type Event interface {
	// Topic returns the topic the event is published on.
	Topic() string
	// Message returns the content of the event.
	Message() any
}

// EventSystem publishes events and registers their listeners.
type EventSystem interface {
	Subscriber
	Publisher
}
