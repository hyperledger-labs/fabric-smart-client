/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package chaincode holds views that call a chaincode on a Fabric channel.
// NewInvokeView endorses and submits an invocation and waits for its finality,
// NewEndorseView only collects the endorsements and returns the envelope,
// NewQueryView evaluates a function without submitting a transaction, and
// NewListenToEventsView passes the chaincode's events to a callback.
package chaincode
