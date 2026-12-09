/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package driver defines the contracts a communication host implements: a P2P host that opens
// and accepts streams to other nodes, its streams, and the provider that builds it.
package driver

import (
	"context"
	"io"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/preamble"
)

type (
	PeerID        = string
	PeerIPAddress = string
	StreamHash    = string
)

// GeneratorProvider provides the hosts and generates their PKs. An implementation that does
// I/O to build a host, beyond reading local files, does it under ctx.
type GeneratorProvider interface {
	GetNewHost(ctx context.Context) (P2PHost, error)
}

type StreamInfo struct {
	// Always available
	RemotePeerID PeerID
	// Not available before creation of stream
	RemotePeerAddress PeerIPAddress
	// Not available when web socket returns an error
	ContextID string
	// Not available when web socket returns an error
	SessionID string
}

type P2PHost interface {
	// PeerID returns the identifier of this (local) host. It is the
	// cryptographically verified public-key identifier of the local node, i.e.
	// the same value that peers observe as StreamInfo.RemotePeerID (and, at the
	// session level, as SessionInfo.RemotePKID) when talking to this node.
	PeerID() PeerID
	// Start starts a new server that accepts connection requests. ctx bounds what Start does
	// before it returns, such as binding the listen address; the host serves until Close.
	Start(ctx context.Context, newStreamCallback func(stream P2PStream)) error
	// NewStream creates a new stream to info.RemotePeerID. A host dials info.RemotePeerAddress
	// or an address it knows for the peer, depending on the implementation, and fails if it has
	// none.
	// The new stream must return a hash (see P2PStream.Hash) identical to the one
	// returned by P2PHost.StreamHash using the same StreamInfo as input.
	NewStream(ctx context.Context, info StreamInfo) (P2PStream, error)
	// StreamHash calculates the hash of a session. Must be identical to the one calculated by P2PStream.Hash.
	// Sessions that share the same stream hash will be multiplexed into the same stream.
	// If the hash is empty, a new stream must be created
	StreamHash(info StreamInfo) StreamHash

	io.Closer
}

// SharedStreamsHost is an optional interface for a P2PHost whose StreamHash ignores the session,
// so one stream carries the messages of many sessions to the same peer. The comm layer does not
// close such a stream when the last local session using it closes, because the remote may still
// reply on it for another session. The stream is removed when reading from it fails and closed
// when the node stops.
type SharedStreamsHost interface {
	SharedStreams() bool
}

// RetiringHost is an optional interface for a P2PHost that caches connections to a peer. Retire
// makes the next stream to peerID use a new connection; streams already open keep theirs. The
// comm layer calls it when the peer refuses new work because it drains before it stops, so that
// a load balancer in front of the peer's replicas can route the new connection elsewhere.
type RetiringHost interface {
	Retire(peerID PeerID)
}

// PreambleStream is an optional interface for a P2PStream whose transport exchanges preambles
// (see package preamble). Preamble returns the preamble the authenticated peer sent when the
// stream or its connection opened, or nil when the peer runs a release that sends none. A
// transport refuses a peer whose framing epoch differs before it hands out the stream.
type PreambleStream interface {
	Preamble() *preamble.Preamble
}

type P2PStream interface {
	// RemotePeerID returns the peerID of the peer we are connected to (passed with P2PHost.NewStream)
	RemotePeerID() PeerID
	// RemotePeerAddress returns the IP address that we are connected to (passed or resolved in P2PHost.NewStream)
	RemotePeerAddress() PeerIPAddress
	// Hash calculates the hash of the stream.
	// When we attempt to open a new stream that hashes to the same value, the existing stream will be re-used.
	Hash() StreamHash
	// Context returns the context of the stream
	Context() context.Context

	io.Reader
	io.Writer
	io.Closer
}
