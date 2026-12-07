/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package view

import (
	"maps"
	"slices"
	"sync"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

// Session encapsulates a communication channel to an endpoint.
//
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/session.go -fake-name Session . Session
type Session = view.Session

// Sessions is responsible for managing a set of sessions.
type Sessions struct {
	s  map[string]view.Session
	mu sync.RWMutex
}

func newSessions() *Sessions {
	return &Sessions{s: map[string]view.Session{}}
}

// PutDefault registers a session as the default session for the given party.
func (s *Sessions) PutDefault(party view.Identity, session view.Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.s[party.UniqueID()] = session
}

// Get returns the session for the given view ID and party.
func (s *Sessions) Get(viewID string, party view.Identity) view.Session {
	s.mu.RLock()
	defer s.mu.RUnlock()
	key := lookupKey(viewID, party)
	session := s.s[key]
	if logger.IsEnabledFor(logging.DebugLevel) {
		logger.Debugf("Sessions.Get [%s] found [%t]", key, session != nil)
	}
	return session
}

// GetFirstOpen calls the party resolvers in order and returns the session
// registered for viewID with the first resolved party that has one, and that
// party. A resolver runs only if no earlier party had a session, and one that
// fails is skipped. If that session is closed, it is removed and
// GetFirstOpen returns a nil session with that party. If no party has a
// session, it returns a nil session with the last party resolved, or nil if
// none resolved.
func (s *Sessions) GetFirstOpen(viewID string, parties ...func() (view.Identity, error)) (view.Session, view.Identity) {
	var targetID view.Identity
	for _, resolve := range parties {
		party, err := resolve()
		if err != nil {
			continue
		}

		session := s.Get(viewID, party)
		if session != nil {
			if session.Info().Closed {
				logger.Debugf("removing session [%s:%s], it is closed", viewID, party)
				s.Delete(viewID, party)
				return nil, party
			}
			logger.Debugf("session for [%s] found with identifier [%s]", party, viewID)
			return session, party
		}
		targetID = party
	}
	return nil, targetID
}

// Put registers a session for the given view ID and party.
func (s *Sessions) Put(viewID string, party view.Identity, session view.Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := lookupKey(viewID, party)
	if logger.IsEnabledFor(logging.DebugLevel) {
		logger.Debugf("Sessions.Put [%s] found [%t]", key, session != nil)
	}
	s.s[key] = session
}

// Delete removes the session for the given view ID and party.
func (s *Sessions) Delete(viewID string, party view.Identity) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.s, lookupKey(viewID, party))
}

// Reset removes all registered sessions and returns them. A session registered under several
// keys is returned once per key.
func (s *Sessions) Reset() []view.Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.s
	s.s = map[string]view.Session{}
	return slices.Collect(maps.Values(old))
}

func lookupKey(viewID string, party view.Identity) string {
	return viewID + party.UniqueID()
}
