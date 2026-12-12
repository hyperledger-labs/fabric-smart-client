/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package libp2p

import vmetrics "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"

// Metric label names.
const (
	PeerID     = "peer"
	ProtocolID = "protocol"
)

var (
	bytesSent = vmetrics.CounterOpts{
		Name:       "bytes_sent",
		Help:       "The amount of data sent.",
		LabelNames: []string{PeerID, ProtocolID},
	}
	bytesReceived = vmetrics.CounterOpts{
		Name:       "bytes_received",
		Help:       "The amount of data received.",
		LabelNames: []string{PeerID, ProtocolID},
	}
	rejectedStreams = vmetrics.CounterOpts{
		Name:       "rejected_streams",
		Help:       "The number of streams refused, by reason.",
		LabelNames: []string{reasonLabel},
	}
)

const (
	reasonLabel = "reason"
	// versionReason labels streams refused because of the peer's preamble.
	versionReason = "version"
)

type metrics struct {
	BytesSent       vmetrics.Counter
	BytesReceived   vmetrics.Counter
	RejectedStreams vmetrics.Counter
}

func newMetrics(p vmetrics.Provider) *metrics {
	return &metrics{
		BytesSent:       p.NewCounter(bytesSent),
		BytesReceived:   p.NewCounter(bytesReceived),
		RejectedStreams: p.NewCounter(rejectedStreams),
	}
}
