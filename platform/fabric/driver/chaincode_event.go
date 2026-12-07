/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

// ChaincodeEvent is an event a chaincode emitted in a committed transaction, as the
// committer delivers it to the listeners of that chaincode.
type ChaincodeEvent struct {
	BlockNumber   uint64
	TransactionID string
	ChaincodeID   string
	EventName     string
	Payload       []byte
	// Err is set, and the other fields are empty, when listening stopped before an event
	// arrived, for example because the context was cancelled.
	Err error
}

// Message returns the event itself, the payload of the event-bus message.
func (e *ChaincodeEvent) Message() any {
	return e
}

// Topic returns the chaincode ID: listeners subscribe to the events of one chaincode.
func (e *ChaincodeEvent) Topic() string {
	return e.ChaincodeID
}
