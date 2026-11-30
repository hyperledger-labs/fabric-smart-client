/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package views holds the chat views: a server node keeps channels and fans
// channel messages out to their members, and clients send each other direct messages.
package views

import "github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"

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

// Reply is the answer to a Request, and the acknowledgement of a received Message.
type Reply struct {
	// Users is set by login and who.
	Users []User `json:"users,omitempty"`
	// Failed lists the members that did not confirm a post in time. The server logs them out;
	// a member whose node only hung may still get the message later.
	Failed []string `json:"failed,omitempty"`
	// Error is set when the request was refused.
	Error string `json:"error,omitempty"`
	// Code names the refusal, for the refusals a client acts on; see codes.
	Code string `json:"code,omitempty"`
}

// codes maps a Reply.Code to the error it stands for, so that errors.Is works on a client.
var codes = map[string]error{
	"not_online": ErrNotOnline,
	"org_only":   ErrOrgOnly,
	"not_member": ErrNotMember,
}

// errorReply returns the Reply for err: empty for nil, else with its message and code.
func errorReply(err error) *Reply {
	if err == nil {
		return &Reply{}
	}
	reply := &Reply{Error: err.Error()}
	for code, sentinel := range codes {
		if errors.Is(err, sentinel) {
			reply.Code = code
		}
	}
	return reply
}

// err returns the refusal r carries, as the sentinel error its code names if it has one.
func (r *Reply) err() error {
	if r.Error == "" {
		return nil
	}
	if sentinel, ok := codes[r.Code]; ok {
		return sentinel
	}
	return errors.New(r.Error)
}

// Message is a chat message as a client receives it.
type Message struct {
	// Channel is empty for a direct message.
	Channel string `json:"channel,omitempty"`
	From    string `json:"from"`
	Text    string `json:"text"`
}
