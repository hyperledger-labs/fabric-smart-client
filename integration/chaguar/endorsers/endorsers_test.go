/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package endorsers_test

import (
	. "github.com/onsi/ginkgo/v2"

	"github.com/hyperledger-labs/fabric-smart-client/integration"
	"github.com/hyperledger-labs/fabric-smart-client/integration/chaguar/endorsers"
	fendorsers "github.com/hyperledger-labs/fabric-smart-client/integration/fabric/common/endorsers"
	"github.com/hyperledger-labs/fabric-smart-client/integration/fabric/common/faultrecovery"
	nwochaguar "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/chaguar"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc"
)

// The specs share one network: each must leave it healthy, see faultrecovery.ShareNetwork.
var _ = Describe("Endorsers with Chaguar", Ordered, ContinueOnFailure, Label(fsc.WebSocket), func() {
	s := integration.NewTestSuite(func() (*integration.Infrastructure, error) {
		ii, err := integration.New(integration.ChaguarEndorsersPort.StartPortForNode(), "", endorsers.Topology()...)
		if err != nil {
			return nil, err
		}
		ii.RegisterPlatformFactory(nwochaguar.NewPlatformFactory())
		ii.EnableRaceDetector()
		ii.Generate()
		return ii, nil
	})
	faultrecovery.ShareNetwork(s)
	fendorsers.Specs(s)
})
