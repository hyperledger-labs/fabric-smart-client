/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package comm

import (
	"io"
	"log"
	"os"
	"testing"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/commtest"
)

func TestMain(m *testing.M) {
	// go test interleaves log output with benchmark results, which breaks benchstat, and node
	// shutdown always logs errors: stream-close errors through FSC's logger, aborted TLS
	// handshakes through the standard logger, and libp2p listener errors through FSC's logger
	// too. Logs are therefore off unless FSC_LOGSPEC asks for them; benchmark failures are
	// reported through testing.B regardless.
	spec := os.Getenv("FSC_LOGSPEC")
	if spec == "" {
		spec = "panic"
		log.SetOutput(io.Discard)
	}
	if err := logging.Init(logging.Config{LogSpec: spec}); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

// BenchmarkComm runs the comm benchmarks of commtest.Bench once per transport.
func BenchmarkComm(b *testing.B) {
	for _, t := range transports {
		b.Run("transport="+t.name, func(b *testing.B) { commtest.Bench(b, t.newHosts) })
	}
}
