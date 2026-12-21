/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

// ChaincodeEvent is an event a chaincode emitted in a committed transaction, as the
// committer delivers it to the listeners of that chaincode.
type ChaincodeEvent struct {
	// BlockNumber is the number of the block that holds the transaction.
	BlockNumber uint64
	// TransactionID is the ID of the transaction that emitted the event.
	TransactionID string
	// ChaincodeID is the name of the chaincode that emitted the event.
	ChaincodeID string
	// EventName is the name the chaincode gave the event.
	EventName string
	// Payload is the payload the chaincode set on the event.
	Payload []byte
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
