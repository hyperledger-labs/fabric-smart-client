/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"

	"github.com/hyperledger-labs/fabric-smart-client/examples/chat/views"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
)

// logoutTimeout bounds the logout on quitting, so that a hung server cannot keep the
// client from exiting.
const logoutTimeout = 2 * time.Second

// Run shows the chat of user me until the user quits. It logs in first and logs out last.
func Run(mgr viewservice.Manager, inbox *views.Inbox, me string) error {
	input := textinput.New()
	input.Placeholder = "type a message or /join <channel>"
	input.Focus()
	m := &model{mgr: mgr, inbox: inbox, me: me, input: input, viewport: viewport.New(viewport.WithWidth(80), viewport.WithHeight(20)), jobs: make(chan job, 64)}
	p := tea.NewProgram(m)
	// One worker runs the view calls one after the other, in the order the user typed them,
	// so that two lines typed quickly reach the other members in that order.
	go func() {
		for j := range m.jobs {
			j(p.Send)
		}
	}()
	_, err := p.Run()
	close(m.jobs)
	return err
}

// job is a view call the worker runs; it reports to the model through send.
type job func(send func(tea.Msg))

type model struct {
	mgr      viewservice.Manager
	inbox    *views.Inbox
	me, org  string
	channels []string
	current  string
	lines    []string
	viewport viewport.Model
	input    textinput.Model
	jobs     chan job
	quitting bool
}

// The results of the commands the model runs in the background.
type (
	lineMsg    string
	errMsg     struct{ err error }
	loginMsg   []views.User
	joinedMsg  string
	leftMsg    string
	inboxMsg   []views.Message
	logoutDone struct{}
)

func (m *model) Init() tea.Cmd {
	return tea.Batch(textinput.Blink, m.waitInbox(), m.request(views.OpLogin, "", "", func(r *views.Reply) tea.Msg { return loginMsg(r.Users) }))
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.viewport.SetWidth(msg.Width)
		m.viewport.SetHeight(max(msg.Height-3, 1))
		m.input.SetWidth(msg.Width - 4)
		m.refresh()
		return m, nil
	case tea.KeyPressMsg:
		switch msg.String() {
		case "ctrl+c":
			if m.quitting {
				return m, tea.Quit
			}
			return m, m.logout()
		case "enter":
			line := m.input.Value()
			m.input.Reset()
			return m, m.run(line)
		}
	case lineMsg:
		m.add(string(msg))
	case errMsg:
		m.add("! " + msg.err.Error())
	case loginMsg:
		for _, u := range msg {
			if u.Name == m.me {
				m.org = u.Org
			}
		}
		m.add(fmt.Sprintf("logged in as %s; %s, Ctrl-C quits", m.me, usage))
	case joinedMsg:
		if !slices.Contains(m.channels, string(msg)) {
			m.channels = append(m.channels, string(msg))
		}
		m.current = string(msg)
		m.add("joined #" + string(msg))
	case leftMsg:
		m.channels = slices.DeleteFunc(m.channels, func(c string) bool { return c == string(msg) })
		if m.current == string(msg) {
			m.current = ""
			if len(m.channels) > 0 {
				m.current = m.channels[len(m.channels)-1]
			}
		}
		m.add("left #" + string(msg))
	case inboxMsg:
		for _, in := range msg {
			if in.Channel == "" {
				m.add(fmt.Sprintf("[dm] %s: %s", in.From, in.Text))
			} else {
				m.add(fmt.Sprintf("[#%s] %s: %s", in.Channel, in.From, in.Text))
			}
		}
		return m, m.waitInbox()
	case logoutDone:
		return m, tea.Quit
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

func (m *model) View() tea.View {
	var header strings.Builder
	for _, c := range m.channels {
		if c == m.current {
			fmt.Fprintf(&header, "[#%s] ", c)
		} else {
			fmt.Fprintf(&header, " #%s  ", c)
		}
	}
	fmt.Fprintf(&header, "  %s", m.me)
	if m.org != "" {
		fmt.Fprintf(&header, " (%s)", m.org)
	}
	v := tea.NewView(header.String() + "\n" + m.viewport.View() + "\n" + m.input.View())
	v.AltScreen = true
	return v
}

// run turns an input line into the command that carries it out.
func (m *model) run(line string) tea.Cmd {
	c, err := Parse(line)
	if err != nil {
		return msgCmd(errMsg{err})
	}
	switch c.Kind {
	case KindPost:
		if m.current == "" {
			return msgCmd(lineMsg("! join a channel first: /join <channel>"))
		}
		channel := m.current
		echo := fmt.Sprintf("[#%s] %s: %s", channel, m.me, c.Text)
		return m.request(views.OpPost, channel, c.Text, func(r *views.Reply) tea.Msg {
			if len(r.Failed) > 0 {
				return lineMsg(echo + "  (not confirmed by " + strings.Join(r.Failed, ", ") + ")")
			}
			return lineMsg(echo)
		})
	case KindJoin:
		return m.request(views.OpJoin, c.Arg, "", func(*views.Reply) tea.Msg { return joinedMsg(c.Arg) })
	case KindLeave:
		channel := c.Arg
		if channel == "" {
			channel = m.current
		}
		if channel == "" {
			return msgCmd(lineMsg("! not in a channel"))
		}
		return m.request(views.OpLeave, channel, "", func(*views.Reply) tea.Msg { return leftMsg(channel) })
	case KindMsg:
		return m.call(&views.DM{To: c.Arg, Text: c.Text}, func(any) tea.Msg {
			return lineMsg(fmt.Sprintf("[dm to %s] %s: %s", c.Arg, m.me, c.Text))
		})
	case KindWho:
		return m.request(views.OpWho, "", "", func(r *views.Reply) tea.Msg {
			var users []string
			for _, u := range r.Users {
				users = append(users, fmt.Sprintf("%s (%s)", u.Name, u.Org))
			}
			return lineMsg("online: " + strings.Join(users, ", "))
		})
	default: // KindQuit
		return m.logout()
	}
}

// request sends a Request to the server in the background and turns the reply into a message.
func (m *model) request(op views.Op, channel, text string, done func(*views.Reply) tea.Msg) tea.Cmd {
	return m.call(&views.Call{Op: op, Channel: channel, Text: text}, func(res any) tea.Msg {
		reply, _ := res.(*views.Reply)
		if reply == nil {
			reply = &views.Reply{}
		}
		return done(reply)
	})
}

// call queues v for the worker; errors become a line in the chat. When the server no longer
// knows the user, because it restarted or logged the user out after a missed message, the
// worker logs in again, rejoins the channels and runs v once more.
func (m *model) call(v view.View, done func(any) tea.Msg) tea.Cmd {
	// The channels as they are when the line is typed: a /join still in the queue is not in
	// them yet, which only matters to someone typing faster than the server answers.
	channels := slices.Clone(m.channels)
	j := func(send func(tea.Msg)) {
		res, err := m.mgr.InitiateView(context.Background(), v)
		if forgotten(err, v, channels) {
			if rejoinErr := m.rejoin(channels); rejoinErr != nil {
				send(errMsg{rejoinErr})
				return
			}
			send(lineMsg("logged in to the server again"))
			res, err = m.mgr.InitiateView(context.Background(), v)
		}
		if err != nil {
			send(errMsg{err})
			return
		}
		send(done(res))
	}
	// Never block here: Update runs on the event loop, and the worker reports through that
	// loop, so a blocked send would stop both, Ctrl-C included.
	select {
	case m.jobs <- j:
		return nil
	default:
		return msgCmd(errMsg{errors.New("too many pending commands; wait for the server to answer")})
	}
}

// forgotten reports whether err says the server no longer knows the user: not logged in,
// or not a member of a channel the client had joined.
func forgotten(err error, v view.View, channels []string) bool {
	if errors.Is(err, views.ErrNotOnline) {
		return true
	}
	c, ok := v.(*views.Call)
	return ok && errors.Is(err, views.ErrNotMember) && slices.Contains(channels, c.Channel)
}

// rejoin logs in and joins channels again.
func (m *model) rejoin(channels []string) error {
	if _, err := m.mgr.InitiateView(context.Background(), &views.Call{Op: views.OpLogin}); err != nil {
		return err
	}
	for _, c := range channels {
		if _, err := m.mgr.InitiateView(context.Background(), &views.Call{Op: views.OpJoin, Channel: c}); err != nil {
			return errors.WithMessagef(err, "failed joining #%s again", c)
		}
	}
	return nil
}

// logout logs out, waiting at most logoutTimeout, and quits; it quits even when the server
// cannot be reached. A second Ctrl-C quits at once.
func (m *model) logout() tea.Cmd {
	m.quitting = true
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), logoutTimeout)
		defer cancel()
		_, _ = m.mgr.InitiateView(ctx, &views.Call{Op: views.OpLogout})
		return logoutDone{}
	}
}

func (m *model) waitInbox() tea.Cmd {
	return func() tea.Msg {
		<-m.inbox.Notify()
		return inboxMsg(m.inbox.Drain())
	}
}

func (m *model) add(line string) {
	m.lines = append(m.lines, line)
	m.refresh()
}

func (m *model) refresh() {
	m.viewport.SetContent(strings.Join(m.lines, "\n"))
	m.viewport.GotoBottom()
}

func msgCmd(msg tea.Msg) tea.Cmd {
	return func() tea.Msg { return msg }
}
