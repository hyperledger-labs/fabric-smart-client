/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package api is the ticket demo's REST API and web UI. Both are plain
// net/http handlers mounted on the FSC node's web listener; they call the
// views in the same process.
package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/examples/tickets/states"
	"github.com/hyperledger-labs/fabric-smart-client/examples/tickets/views"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
	web "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/web/server"
)

var logger = logging.MustGetLogger()

// WebServer is the node's web listener (fsc.web). With web.RequireClientCert, a
// request needs a client certificate from a CA the listener trusts.
type WebServer interface {
	RegisterHandler(pattern string, handler http.Handler, auth web.ClientAuth)
}

// Config is what Mount needs from the node's configuration.
type Config struct {
	// Name is this node's name (fsc.id); Promoter is the promoter's
	// (tickets.promoter).
	Name, Promoter string
	// Clients are the DER client certificates of this organization's own
	// systems (tickets.api.clients). Only they may call /api.
	Clients [][]byte
	// Demo enables what only the demo needs (tickets.demo): the web page and
	// the hold parameter of a buy.
	Demo bool
}

type handlers struct {
	sp      view.ServiceProvider
	mgr     viewservice.Manager
	clients [][]byte
	name    string
	// promoter reports whether this node is the promoter.
	promoter bool
	demo     bool
}

// Mount registers the API on ws: the read routes on every node, event
// management on the promoter, buying on the resellers, and in demo mode the
// web page.
func Mount(ws WebServer, sp view.ServiceProvider, mgr viewservice.Manager, cfg Config) {
	h := &handlers{sp: sp, mgr: mgr, clients: cfg.Clients, name: cfg.Name, promoter: cfg.Name == cfg.Promoter, demo: cfg.Demo}
	route := func(pattern string, f http.HandlerFunc) {
		ws.RegisterHandler(pattern, h.auth(f), web.RequireClientCert)
	}

	route("GET /api/events", h.list)
	route("GET /api/events/{id}", h.get)
	if h.promoter {
		route("POST /api/events", h.create)
		route("PUT /api/events/{id}", h.update)
	} else {
		route("POST /api/events/{id}/seats/{n}", h.buy)
	}
	if cfg.Demo {
		mountUI(ws, h)
	}
}

// Event is an event as the API returns it.
type Event struct {
	states.Event
	// Sold counts the sold seats per reseller.
	Sold map[string]int `json:"sold"`
	// Seating lists every seat; it is only set for a single event.
	Seating []Seat `json:"seating,omitempty"`
}

// Seat is one seat of an event.
type Seat struct {
	N        int    `json:"seat"`
	Sold     bool   `json:"sold"`
	Reseller string `json:"reseller,omitempty"`
}

func (h *handlers) event(ctx context.Context, id string, withSeating bool) (*Event, error) {
	e, seats, err := views.GetEvent(ctx, h.sp, id)
	if err != nil {
		return nil, err
	}
	out := &Event{Event: *e, Sold: map[string]int{}}
	for i, s := range seats {
		seat := Seat{N: i + 1}
		if s != nil {
			seat.Sold, seat.Reseller = true, s.Reseller
			out.Sold[s.Reseller]++
		}
		if withSeating {
			out.Seating = append(out.Seating, seat)
		}
	}
	return out, nil
}

func (h *handlers) events(ctx context.Context) ([]*Event, error) {
	list, err := views.ListEvents(ctx, h.sp)
	if err != nil {
		return nil, err
	}
	out := make([]*Event, 0, len(list))
	for _, e := range list {
		ev, err := h.event(ctx, e.ID, false)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, nil
}

func (h *handlers) list(w http.ResponseWriter, r *http.Request) {
	out, err := h.events(r.Context())
	reply(w, http.StatusOK, out, err)
}

func (h *handlers) get(w http.ResponseWriter, r *http.Request) {
	out, err := h.event(r.Context(), r.PathValue("id"), true)
	reply(w, http.StatusOK, out, err)
}

func (h *handlers) create(w http.ResponseWriter, r *http.Request) {
	in := states.Event{}
	if !readJSON(w, r, &in) {
		return
	}
	out, err := h.mgr.InitiateView(r.Context(), &views.CreateEventView{Event: in})
	reply(w, http.StatusCreated, out, err)
}

func (h *handlers) update(w http.ResponseWriter, r *http.Request) {
	in := states.Event{}
	if !readJSON(w, r, &in) {
		return
	}
	in.ID = r.PathValue("id")
	out, err := h.mgr.InitiateView(r.Context(), &views.UpdateEventView{Event: in})
	reply(w, http.StatusOK, out, err)
}

func (h *handlers) buy(w http.ResponseWriter, r *http.Request) {
	in, err := h.parseBuy(r.PathValue("id"), r.PathValue("n"), r.URL.Query().Get("hold"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	out, err := h.mgr.InitiateView(r.Context(), &views.BuyView{Buy: in})
	reply(w, http.StatusCreated, out, err)
}

// parseBuy checks the seat and the hold before any view runs. Only demo mode
// accepts a hold.
func (h *handlers) parseBuy(eventID, seat, hold string) (views.Buy, error) {
	n, err := strconv.Atoi(seat)
	if err != nil {
		return views.Buy{}, errors.Wrap(views.ErrInvalidInput, "seat must be a number")
	}
	if n < 1 || n > states.MaxSeats {
		return views.Buy{}, errors.Wrapf(views.ErrUnknownEvent, "no seat %d", n)
	}
	in := views.Buy{EventID: eventID, Seat: n}
	if hold != "" && !h.demo {
		return views.Buy{}, errors.Wrap(views.ErrInvalidInput, "hold is only available in demo mode (tickets.demo)")
	}
	if hold != "" {
		if in.Hold, err = time.ParseDuration(hold); err != nil || in.Hold < 0 || in.Hold > views.MaxHold {
			return views.Buy{}, errors.Wrapf(views.ErrInvalidInput, "hold must be a duration up to %s", views.MaxHold)
		}
	}
	return in, nil
}

// maxBody bounds a request body: an event is a few hundred bytes.
const maxBody = 16 << 10

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body is not a valid event: "+err.Error())
		return false
	}
	return true
}

func reply(w http.ResponseWriter, status int, v any, err error) {
	if err != nil {
		code, name := statusOf(err)
		writeError(w, code, name, publicMessage(err))
		return
	}
	writeJSON(w, status, v)
}

// publicMessage is what a client may see of err. The message of an error the
// API maps explains the outcome; anything else may carry internal detail, so
// it goes to the node's log and the client gets a generic message.
func publicMessage(err error) string {
	if _, code := statusOf(err); code == "internal" {
		logger.Errorf("request failed: %s", err)
		return "internal error; see the node's log"
	}
	return err.Error()
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]string{"error": code, "message": msg})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
