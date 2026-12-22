/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package chaincode

import (
	"maps"
	"slices"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// QueryView evaluates a chaincode function on endorsing peers without
// submitting a transaction; Call returns the chaincode's result. The With*
// methods set its options. Create it with [NewQueryView]; the zero value has
// no chaincode to query.
type QueryView struct {
	invokeCall invokeCall
}

// NewQueryView returns a [QueryView] that queries function of chaincode with
// args.
func NewQueryView(chaincode, function string, args ...any) *QueryView {
	return &QueryView{
		invokeCall: invokeCall{
			ChaincodeName: chaincode,
			Function:      function,
			Args:          args,
		},
	}
}

// Call runs Query and returns its result.
func (v *QueryView) Call(viewCtx view.Context) (any, error) {
	return v.Query(viewCtx)
}

// Query queries the chaincode and returns its result. The calls to the peers and the waits
// between retries run under viewCtx's context.
func (v *QueryView) Query(viewCtx view.Context) ([]byte, error) {
	if len(v.invokeCall.ChaincodeName) == 0 {
		return nil, errors.New("no chaincode specified")
	}

	fNetwork, err := fabric.GetFabricNetworkService(viewCtx, v.invokeCall.Network)
	if err != nil {
		return nil, err
	}
	channel, err := fNetwork.Channel(v.invokeCall.Channel)
	if err != nil {
		return nil, errors.WithMessagef(err, "failed getting channel [%s:%s]", v.invokeCall.Network, v.invokeCall.Channel)
	}
	if v.invokeCall.InvokerIdentity.IsNone() {
		v.invokeCall.InvokerIdentity = fNetwork.IdentityProvider().DefaultIdentity()
	}

	chaincode := channel.Chaincode(v.invokeCall.ChaincodeName)
	if chaincode == nil {
		return nil, errors.Errorf("fabric chaincode %s not found", v.invokeCall.ChaincodeName)
	}
	invocation := chaincode.Query(v.invokeCall.Function, v.invokeCall.Args...).WithInvokerIdentity(v.invokeCall.InvokerIdentity)
	for _, k := range slices.Sorted(maps.Keys(v.invokeCall.TransientMap)) {
		invocation.WithTransientEntry(k, v.invokeCall.TransientMap[k])
	}
	if len(v.invokeCall.EndorsersMSPIDs) != 0 {
		invocation.WithEndorsersByMSPIDs(v.invokeCall.EndorsersMSPIDs...)
	}
	if v.invokeCall.EndorsersFromMyOrg {
		invocation.WithEndorsersFromMyOrg()
	}
	if v.invokeCall.MatchEndorsementPolicy {
		invocation.WithMatchEndorsementPolicy()
	}
	if v.invokeCall.SetNumRetries {
		invocation.WithNumRetries(v.invokeCall.NumRetries)
	}
	if v.invokeCall.SetRetrySleep {
		invocation.WithRetrySleep(v.invokeCall.RetrySleep)
	}

	return invocation.Call(viewCtx.Context())
}

// WithTransientEntry adds the transient entry k with value to the invocation.
func (v *QueryView) WithTransientEntry(k string, value any) *QueryView {
	if v.invokeCall.TransientMap == nil {
		v.invokeCall.TransientMap = map[string]any{}
	}
	v.invokeCall.TransientMap[k] = value
	return v
}

// WithNetwork sets the network to use; empty means the default network.
func (v *QueryView) WithNetwork(name string) *QueryView {
	v.invokeCall.Network = name
	return v
}

// WithChannel sets the channel to use; empty means the default channel of the
// network.
func (v *QueryView) WithChannel(name string) *QueryView {
	v.invokeCall.Channel = name
	return v
}

// WithMatchEndorsementPolicy queries the endorsers discovery returns for the
// chaincode instead of every peer. Discovery drops peers the channel does not
// recognize, so the set may not satisfy the endorsement policy.
func (v *QueryView) WithMatchEndorsementPolicy() *QueryView {
	v.invokeCall.MatchEndorsementPolicy = true
	return v
}

// WithEndorsersByMSPIDs restricts the endorsing peers to those of the given MSP
// IDs.
func (v *QueryView) WithEndorsersByMSPIDs(mspIDs ...string) *QueryView {
	v.invokeCall.EndorsersMSPIDs = mspIDs
	return v
}

// WithEndorsersFromMyOrg restricts the endorsing peers to those of the signer's
// MSP, unless WithEndorsersByMSPIDs names the MSPs.
func (v *QueryView) WithEndorsersFromMyOrg() *QueryView {
	v.invokeCall.EndorsersFromMyOrg = true
	return v
}

// WithSignerIdentity sets the identity that signs the invocation; none means
// the default identity of the network.
func (v *QueryView) WithSignerIdentity(id view.Identity) *QueryView {
	v.invokeCall.InvokerIdentity = id
	return v
}

// WithNumRetries sets how many times the call is attempted, the first attempt
// included.
func (v *QueryView) WithNumRetries(numRetries uint) *QueryView {
	v.invokeCall.SetNumRetries = true
	v.invokeCall.NumRetries = numRetries
	return v
}

// WithRetrySleep sets the time to wait between attempts.
func (v *QueryView) WithRetrySleep(duration time.Duration) *QueryView {
	v.invokeCall.SetRetrySleep = true
	v.invokeCall.RetrySleep = duration
	return v
}
