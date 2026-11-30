/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/session"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint"
	viewservice "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

// ServerName is the name of the chat server node.
const ServerName = "server"

// exchangeTimeout bounds every send and every wait for an answer.
const exchangeTimeout = 10 * time.Second

// callTimeout is how long a client waits for the server's reply. A post waits for the
// slowest member's push, which takes up to two exchanges (send and acknowledgement).
const callTimeout = 3 * exchangeTimeout

// Server answers the Request a client sends. It knows the client from the session: FSC
// authenticated the remote node, and the server's resolvers name it and its organization.
type Server struct {
	rooms *Rooms
}

func (s *Server) Call(ctx view.Context) (any, error) {
	js := session.JSON(ctx)
	req := &Request{}
	if err := js.ReceiveWithTimeout(req, exchangeTimeout); err != nil {
		return nil, errors.Wrap(err, "failed receiving request")
	}
	caller := js.Info().Caller
	name, org, err := whoIs(ctx, caller)
	if err != nil {
		// FSC drops messages from nodes without a resolver, so this is not expected; answer
		// anyway instead of letting the client wait.
		return nil, sendWithTimeout(ctx.Context(), js, errorReply(err))
	}
	reply := s.handle(ctx, name, org, caller, req)
	return nil, sendWithTimeout(ctx.Context(), js, reply)
}

// maxText is the longest message the server passes on, in bytes.
const maxText = 4096

// channelName is what a channel may be called, after lowercasing.
var channelName = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// checkRequest refuses requests the server should not act on. Any node in the network can
// send a Request, not only the terminal client, so the server checks every one itself.
func checkRequest(req *Request) error {
	switch req.Op {
	case OpJoin, OpLeave, OpPost:
		if !channelName.MatchString(strings.ToLower(req.Channel)) {
			return errors.New("a channel name is 1 to 32 letters, digits or dashes")
		}
	}
	if req.Op == OpPost {
		return checkText(req.Text)
	}
	return nil
}

// checkText refuses a message that is empty, longer than maxText, or holds control
// characters. A line break or a terminal escape code in a message would let its sender print
// a line that looks like it came from someone else.
func checkText(text string) error {
	if strings.TrimSpace(text) == "" {
		return errors.New("nothing to send")
	}
	if len(text) > maxText {
		return errors.Errorf("a message is at most %d bytes", maxText)
	}
	if strings.ContainsFunc(text, unicode.IsControl) {
		return errors.New("a message cannot contain control characters such as line breaks")
	}
	return nil
}

func (s *Server) handle(ctx view.Context, name, org string, caller view.Identity, req *Request) *Reply {
	if err := checkRequest(req); err != nil {
		return errorReply(err)
	}
	switch req.Op {
	case OpLogin:
		return &Reply{Users: s.rooms.Login(name, org, caller)}
	case OpLogout:
		s.rooms.Logout(name)
		return &Reply{}
	case OpWho:
		// who needs a login like the other operations, so that a client the server forgot
		// learns it and logs in again.
		users := s.rooms.Who()
		if !slices.ContainsFunc(users, func(u User) bool { return u.Name == name }) {
			return errorReply(ErrNotOnline)
		}
		return &Reply{Users: users}
	case OpJoin:
		return errorReply(s.rooms.Join(name, req.Channel))
	case OpLeave:
		return errorReply(s.rooms.Leave(name, req.Channel))
	case OpPost:
		return s.post(ctx, name, req)
	default:
		return &Reply{Error: "unknown operation " + string(req.Op)}
	}
}

// post pushes the message to every other member of the channel, all at once with a session
// each, so a member whose node hangs delays nobody else. It reports and logs out the members
// that did not confirm the message in time; their clients log in again on their next request.
func (s *Server) post(ctx view.Context, name string, req *Request) *Reply {
	recipients, err := s.rooms.Recipients(name, req.Channel)
	if err != nil {
		return errorReply(err)
	}
	manager, err := viewservice.GetManager(ctx)
	if err != nil {
		return errorReply(err)
	}
	msg := Message{Channel: strings.ToLower(req.Channel), From: name, Text: req.Text}
	var (
		mu     sync.Mutex
		failed []string
		wg     sync.WaitGroup
	)
	for member, id := range recipients {
		wg.Go(func() {
			// Each push runs in a view context of its own, since a context is not meant to
			// run views from several goroutines.
			if _, err := manager.InitiateView(ctx.Context(), &Push{To: id, Msg: msg}); err != nil {
				logger.Warnf("failed delivering to [%s], logging it out: %s", member, err)
				s.rooms.Forget(member, id)
				mu.Lock()
				failed = append(failed, member)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	slices.Sort(failed)
	return &Reply{Failed: failed}
}

// Push delivers a channel message from the server to one member.
type Push struct {
	To  view.Identity
	Msg Message
}

func (p *Push) Call(ctx view.Context) (any, error) {
	return nil, exchange(ctx, p, p.To, p.Msg)
}

// RegisterServer registers the server's responder on the node sp. The organizations it
// knows, and so the organization channels, are those of the nodes it has resolvers for.
func RegisterServer(sp services.Provider) error {
	var orgs []string
	for _, r := range endpoint.GetService(sp).Resolvers() {
		orgs = append(orgs, orgOf(r.Domain))
	}
	server := &Server{rooms: NewRooms(orgs)}
	return viewservice.GetRegistry(sp).RegisterResponder(server, &Call{})
}

// whoIs returns the name and organization of the node with identity id.
func whoIs(ctx view.Context, id view.Identity) (name, org string, err error) {
	r, err := endpoint.GetService(ctx).GetResolver(ctx.Context(), id)
	if err != nil {
		return "", "", errors.Wrapf(err, "unknown node [%s]", id)
	}
	return r.Name, orgOf(r.Domain), nil
}

// orgOf returns the organization of a domain: org1 for org1.example.com. It relies on the
// naming nwo generates, one domain <org>.example.com per organization. A resolver carries no
// organization of its own, so a deployment with other domains needs its own mapping, for
// example from the CA that issued the caller's certificate.
func orgOf(domain string) string {
	org, _, _ := strings.Cut(domain, ".")
	return org
}

// exchange opens a session from v to party, sends out, and waits for the Reply.
func exchange(ctx view.Context, v view.View, party view.Identity, out any) error {
	_, err := request(ctx, v, party, out, exchangeTimeout)
	return err
}

// request opens a session from v to party, sends out, and returns the Reply, waiting for it
// at most wait; a Reply with an error is returned as an error.
func request(ctx view.Context, v view.View, party view.Identity, out any, wait time.Duration) (*Reply, error) {
	js, err := session.NewJSON(ctx, v, party)
	if err != nil {
		return nil, errors.Wrap(err, "failed opening session")
	}
	if err := sendWithTimeout(ctx.Context(), js, out); err != nil {
		return nil, err
	}
	reply := &Reply{}
	if err := js.ReceiveWithTimeout(reply, wait); err != nil {
		return nil, errors.Wrap(err, "failed receiving reply")
	}
	if err := reply.err(); err != nil {
		return nil, err
	}
	return reply, nil
}

type sender interface {
	Send(ctx context.Context, state any) error
}

func sendWithTimeout(ctx context.Context, s sender, out any) error {
	ctx, cancel := context.WithTimeout(ctx, exchangeTimeout)
	defer cancel()
	return errors.Wrap(s.Send(ctx, out), "failed sending")
}
