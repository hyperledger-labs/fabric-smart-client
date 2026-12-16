/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package libp2p

import (
	"context"

	"github.com/libp2p/go-libp2p/core/network"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/preamble/preamblepb"
)

type stream struct {
	network.Stream
	info driver.StreamInfo
	// ctx carries the values, such as the span, of the context the stream was opened or
	// accepted under, without its cancellation: the stream outlives it.
	ctx context.Context
	// preamble is the peer's, read when the stream opened; nil on viewProtocol.
	preamble *preamblepb.Preamble
}

// Preamble implements driver.PreambleStream.
func (s *stream) Preamble() *preamblepb.Preamble { return s.preamble }

func (s *stream) RemotePeerID() driver.PeerID {
	return s.Conn().RemotePeer().String()
}

func (s *stream) RemotePeerAddress() driver.PeerIPAddress {
	return s.Conn().RemoteMultiaddr().String()
}

func (s *stream) Hash() driver.StreamHash {
	return streamHash(s.info)
}

func (s *stream) Context() context.Context { return s.ctx }

func (s *stream) Close() error {
	logger.Debugf("libp2p: Closing stream to [%s] (address: [%s], hash: [%s])...", s.RemotePeerID(), s.RemotePeerAddress(), s.Hash())
	err := s.Stream.Close()
	logger.Debugf("libp2p: stream to [%s] closed with error [%v]", s.RemotePeerID(), err)
	return err
}

// streamHash keys streams by remote peer only, so all sessions to a peer share its streams.
// An incoming stream carries no session metadata, so a per-session key would never match it and
// every reply would open a second stream, quickly reaching libp2p's per-peer stream limit.
// Shared streams are not closed when a session closes (see SharedStreams).
func streamHash(info driver.StreamInfo) driver.StreamHash {
	return info.RemotePeerID
}
