/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package chaincode

import (
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// EndorseView collects endorsements for a chaincode invocation without
// submitting it; Call returns the endorsed envelope. The With* methods set its
// options. Create it with [NewEndorseView]; the zero value has no chaincode to
// invoke.
type EndorseView struct {
	invokeCall invokeCall
}

// NewEndorseView returns an [EndorseView] that endorses function of chaincode
// with args.
func NewEndorseView(chaincode, function string, args ...any) *EndorseView {
	return &EndorseView{
		invokeCall: invokeCall{
			ChaincodeName: chaincode,
			Function:      function,
			Args:          args,
		},
	}
}

// Call runs Endorse and returns its envelope.
func (v *EndorseView) Call(viewCtx view.Context) (any, error) {
	return v.Endorse(viewCtx)
}

// Endorse collects the endorsements of the invocation and returns the envelope. The calls to
// the peers and the waits between retries run under viewCtx's context.
func (v *EndorseView) Endorse(viewCtx view.Context) (*fabric.Envelope, error) {
	if len(v.invokeCall.ChaincodeName) == 0 {
		return nil, errors.New("no chaincode specified")
	}

	fNetwork, err := fabric.GetFabricNetworkService(viewCtx, v.invokeCall.Network)
	if err != nil {
		return nil, errors.WithMessagef(err, "fabric network service [%s] not found", v.invokeCall.Network)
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
	invocation := chaincode.Endorse(
		v.invokeCall.Function,
		v.invokeCall.Args...,
	).WithInvokerIdentity(
		v.invokeCall.InvokerIdentity,
	).WithTxID(
		v.invokeCall.TxID,
	)
	invocation.WithTransientEntries(v.invokeCall.TransientMap)
	if len(v.invokeCall.EndorsersMSPIDs) != 0 {
		invocation.WithEndorsersByMSPIDs(v.invokeCall.EndorsersMSPIDs...)
	}
	if v.invokeCall.EndorsersFromMyOrg {
		invocation.WithEndorsersFromMyOrg()
	}
	if v.invokeCall.SetNumRetries {
		invocation.WithNumRetries(v.invokeCall.NumRetries)
	}
	if v.invokeCall.SetRetrySleep {
		invocation.WithRetrySleep(v.invokeCall.RetrySleep)
	}

	envelope, err := invocation.Call(viewCtx.Context())
	if err != nil {
		return nil, err
	}
	return envelope, nil
}

// WithTransientEntry adds the transient entry k with value to the invocation.
func (v *EndorseView) WithTransientEntry(k string, value any) *EndorseView {
	if v.invokeCall.TransientMap == nil {
		v.invokeCall.TransientMap = map[string]any{}
	}
	v.invokeCall.TransientMap[k] = value
	return v
}

// WithNetwork sets the network to use; empty means the default network.
func (v *EndorseView) WithNetwork(name string) *EndorseView {
	v.invokeCall.Network = name
	return v
}

// WithChannel sets the channel to use; empty means the default channel of the
// network.
func (v *EndorseView) WithChannel(name string) *EndorseView {
	v.invokeCall.Channel = name
	return v
}

// WithEndorsersByMSPIDs restricts the endorsing peers to those of the given MSP
// IDs.
func (v *EndorseView) WithEndorsersByMSPIDs(mspIDs ...string) *EndorseView {
	v.invokeCall.EndorsersMSPIDs = mspIDs
	return v
}

// WithEndorsersFromMyOrg restricts the endorsing peers to those of the signer's
// MSP, unless WithEndorsersByMSPIDs names the MSPs.
func (v *EndorseView) WithEndorsersFromMyOrg() *EndorseView {
	v.invokeCall.EndorsersFromMyOrg = true
	return v
}

// WithSignerIdentity sets the identity that signs the invocation; none means
// the default identity of the network.
func (v *EndorseView) WithSignerIdentity(id view.Identity) *EndorseView {
	v.invokeCall.InvokerIdentity = id
	return v
}

// WithTxID sets the components the transaction ID is computed from.
func (v *EndorseView) WithTxID(id driver.TxIDComponents) *EndorseView {
	v.invokeCall.TxID = id
	return v
}

// WithNumRetries sets how many times the call is attempted, the first attempt
// included.
func (v *EndorseView) WithNumRetries(numRetries uint) *EndorseView {
	v.invokeCall.SetNumRetries = true
	v.invokeCall.NumRetries = numRetries
	return v
}

// WithRetrySleep sets the time to wait between attempts.
func (v *EndorseView) WithRetrySleep(duration time.Duration) *EndorseView {
	v.invokeCall.SetRetrySleep = true
	v.invokeCall.RetrySleep = duration
	return v
}
