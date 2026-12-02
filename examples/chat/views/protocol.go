/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package views holds the chat views: a server node keeps channels and fans
// channel messages out to their members, and clients send each other direct messages.
package views

import (
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/session"
)

// Op is an operation a client asks the server for.
type Op string

// The operations of Request.
const (
	OpLogin  Op = "login"
	OpLogout Op = "logout"
	OpWho    Op = "who"
	OpJoin   Op = "join"
	OpLeave  Op = "leave"
	OpPost   Op = "post"
)

// Request is what a client sends the server. The server takes the sender from the session,
// so a request carries no name.
type Request struct {
	Op      Op     `json:"op"`
	Channel string `json:"channel,omitempty"`
	Text    string `json:"text,omitempty"`
}

// User is a logged-in user and the organization of its node.
type User struct {
	Name string `json:"name"`
	Org  string `json:"org"`
}

// Reply is the answer to a Request, and the acknowledgement of a received Message. A refused
// request gets no Reply: the responder fails, and the caller receives its error (see refuse).
type Reply struct {
	// Users is set by login and who.
	Users []User `json:"users,omitempty"`
	// Failed lists the members that did not confirm a post in time. The server logs them out;
	// a member whose node only hung may still get the message later.
	Failed []string `json:"failed,omitempty"`
}

// refusals pairs each refusal a client acts on with the reason it carries on the wire.
var refusals = []struct{ sentinel, reason error }{
	{ErrNotOnline, session.NewRefusal("chat.not_online")},
	{ErrOrgOnly, session.NewRefusal("chat.org_only")},
	{ErrNotMember, session.NewRefusal("chat.not_member")},
}

// refuse returns the error a responder fails with for err. If err is one of the refusals,
// the error wraps its reason, so the error reply starts with the reason and the caller can
// match it; any other error goes out as its text.
func refuse(err error) error {
	for _, r := range refusals {
		if errors.Is(err, r.sentinel) {
			return errors.Wrap(r.reason, err.Error())
		}
	}
	return err
}

// local returns the error a caller reports for err, the error its session received: the
// refusal's sentinel if err carries one of the reasons, so that errors.Is works and the
// user reads the sentinel's text, else err itself.
func local(err error) error {
	for _, r := range refusals {
		if errors.Is(err, r.reason) {
			return r.sentinel
		}
	}
	return err
}

// Message is a chat message as a client receives it.
type Message struct {
	// Channel is empty for a direct message.
	Channel string `json:"channel,omitempty"`
	From    string `json:"from"`
	Text    string `json:"text"`
}
