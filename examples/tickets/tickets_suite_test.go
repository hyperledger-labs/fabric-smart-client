/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package tickets_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/hyperledger-labs/fabric-smart-client/integration"
)

func TestEndToEnd(t *testing.T) { //nolint:paralleltest
	// Every FSC node the suite starts inherits these: demo mode on, and the
	// trusted client certificates in a file next to each node's core.yaml.
	t.Setenv("CORE_TICKETS_DEMO", "true")
	t.Setenv("CORE_TICKETS_API_CLIENTS", clientCertFile)
	RegisterFailHandler(Fail)
	RunSpecs(t, "Tickets Suite")
}

var _ = AfterSuite(integration.CleanupBuildArtifacts)
