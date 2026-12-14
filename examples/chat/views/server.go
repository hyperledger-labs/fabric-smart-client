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

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/session"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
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
	js := session.NewJSONFromContext(ctx)
	req := &Request{}
	if err := js.ReceiveWithTimeout(ctx.Context(), req, exchangeTimeout); err != nil {
		return nil, errors.Wrap(err, "failed receiving request")
	}
	caller := js.Info().Caller
	name, org, err := whoIs(ctx, caller)
	if err != nil {
		// FSC drops messages from nodes without a resolver, so this is not expected; fail
		// anyway, which answers the client instead of letting it wait.
		return nil, err
	}
	reply, err := s.handle(ctx, name, org, caller, req)
	if err != nil {
		// The view P2P service sends a failing responder's error to the caller.
		return nil, refuse(err)
	}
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

// handle answers req from the user name of organization org, or refuses it with an error.
func (s *Server) handle(ctx view.Context, name, org string, caller view.Identity, req *Request) (*Reply, error) {
	if err := checkRequest(req); err != nil {
		return nil, err
	}
	switch req.Op {
	case OpLogin:
		return &Reply{Users: s.rooms.Login(name, org, caller)}, nil
	case OpLogout:
		s.rooms.Logout(name)
		return &Reply{}, nil
	case OpWho:
		// who needs a login like the other operations, so that a client the server forgot
		// learns it and logs in again.
		users := s.rooms.Who()
		if !slices.ContainsFunc(users, func(u User) bool { return u.Name == name }) {
			return nil, ErrNotOnline
		}
		return &Reply{Users: users}, nil
	case OpJoin:
		if err := s.rooms.Join(name, req.Channel); err != nil {
			return nil, err
		}
		return &Reply{}, nil
	case OpLeave:
		if err := s.rooms.Leave(name, req.Channel); err != nil {
			return nil, err
		}
		return &Reply{}, nil
	case OpPost:
		return s.post(ctx, name, req)
	default:
		return nil, errors.Errorf("unknown operation %s", req.Op)
	}
}

// post pushes the message to every other member of the channel, all at once with a session
// each, so a member whose node hangs delays nobody else. It reports and logs out the members
// that did not confirm the message in time; their clients log in again on their next request.
func (s *Server) post(ctx view.Context, name string, req *Request) (*Reply, error) {
	recipients, err := s.rooms.Recipients(name, req.Channel)
	if err != nil {
		return nil, err
	}
	msg := Message{Channel: strings.ToLower(req.Channel), From: name, Text: req.Text}
	var (
		mu     sync.Mutex
		failed []string
		wg     sync.WaitGroup
	)
	for member, id := range recipients {
		wg.Go(func() {
			// The pushes share the request's context; each opens its own session to its member.
			if _, err := ctx.RunView(&Push{To: id, Msg: msg}); err != nil {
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
	return &Reply{Failed: failed}, nil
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
func RegisterServer(sp view.ServiceProvider) error {
	endpoints, err := endpoint.GetService(sp)
	if err != nil {
		return err
	}
	var orgs []string
	for _, r := range endpoints.Resolvers() {
		if r.Organization != "" {
			orgs = append(orgs, r.Organization)
		}
	}
	server := &Server{rooms: NewRooms(orgs)}
	registry, err := viewservice.GetRegistry(sp)
	if err != nil {
		return err
	}
	return registry.RegisterResponder(server, &Call{})
}

// whoIs returns the name and organization of the node with identity id.
func whoIs(ctx view.Context, id view.Identity) (name, org string, err error) {
	endpoints, err := endpoint.GetService(ctx)
	if err != nil {
		return "", "", err
	}
	r, err := endpoints.GetResolver(ctx.Context(), id)
	if err != nil {
		return "", "", errors.Wrapf(err, "unknown node [%s]", id)
	}
	return r.GetName(), r.GetOrganization(), nil
}

// exchange opens a session from v to party, sends out, and waits for the Reply.
func exchange(ctx view.Context, v view.View, party view.Identity, out any) error {
	_, err := request(ctx, v, party, out, exchangeTimeout)
	return err
}

// request opens a session from v to party, sends out, and returns the Reply, waiting for it
// at most wait. A refusal is returned as its sentinel (see local).
func request(ctx view.Context, v view.View, party view.Identity, out any, wait time.Duration) (*Reply, error) {
	js, err := session.NewJSON(ctx, v, party)
	if err != nil {
		return nil, errors.Wrap(err, "failed opening session")
	}
	if err := sendWithTimeout(ctx.Context(), js, out); err != nil {
		return nil, err
	}
	return receiveReply(ctx.Context(), js, wait)
}

type receiver interface {
	ReceiveWithTimeout(ctx context.Context, state any, d time.Duration) error
}

// receiveReply waits at most wait for the Reply on r. A refusal is returned as its sentinel
// (see local), so that errors.Is works and the user reads the sentinel's text.
func receiveReply(ctx context.Context, r receiver, wait time.Duration) (*Reply, error) {
	reply := &Reply{}
	if err := r.ReceiveWithTimeout(ctx, reply, wait); err != nil {
		return nil, local(errors.Wrap(err, "failed receiving reply"))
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
