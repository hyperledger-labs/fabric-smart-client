/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package events

//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/listener.go -fake-name Listener . Listener
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/event.go -fake-name Event . Event

type Subscriber interface {
	Subscribe(topic string, receiver Listener)
	Unsubscribe(topic string, receiver Listener)
}

type Publisher interface {
	Publish(event Event)
}

type Listener interface {
	OnReceive(event Event)
}

type Event interface {
	Topic() string
	Message() any
}

type EventSystem interface {
	Subscriber
	Publisher
}
