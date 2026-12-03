/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fsc

import (
	"context"
	"time"

	"github.com/onsi/gomega"
	"github.com/onsi/gomega/gexec"

	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/commands"
)

type fscCLIViewClient struct {
	timeout time.Duration
	p       *Platform
	CMD     commands.View
}

// CallView runs fsccli view for fid with input in and returns what it prints. The command
// runs until it exits or the platform's EventuallyTimeout passes; ctx does not stop it.
func (f *fscCLIViewClient) CallView(_ context.Context, fid string, in []byte) (any, error) {
	f.CMD.Input = string(in)
	f.CMD.Function = fid

	sess, err := f.p.FSCCLI(f.CMD)
	if err != nil {
		return nil, err
	}
	gomega.Eventually(sess, f.timeout).Should(gexec.Exit(0))

	return string(sess.Out.Contents()), nil
}
