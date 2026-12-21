/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package chaincode

import (
	"maps"
	"slices"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// invokeCall is the invocation a chaincode view runs, as its constructor and
// With* methods set it.
type invokeCall struct {
	InvokerIdentity        view.Identity
	Network                string
	Channel                string
	ChaincodeName          string
	TransientMap           map[string]any
	EndorsersMSPIDs        []string
	EndorsersFromMyOrg     bool
	Function               string
	Args                   []any
	MatchEndorsementPolicy bool
	SetNumRetries          bool
	NumRetries             uint
	SetRetrySleep          bool
	RetrySleep             time.Duration
	TxID                   driver.TxIDComponents
}

// InvokeView endorses a chaincode invocation and submits it for ordering;
// Call returns the transaction ID and the chaincode's result. The With*
// methods set its options. Create it with [NewInvokeView]; the zero value has
// no chaincode to invoke.
type InvokeView struct {
	invokeCall invokeCall
}

// NewInvokeView returns an [InvokeView] that invokes function of chaincode
// with args.
func NewInvokeView(chaincode, function string, args ...any) *InvokeView {
	return &InvokeView{
		invokeCall: invokeCall{
			ChaincodeName: chaincode,
			Function:      function,
			Args:          args,
		},
	}
}

// Call runs Invoke and returns []any{txID, result}.
func (i *InvokeView) Call(viewCtx view.Context) (any, error) {
	txid, result, err := i.Invoke(viewCtx)
	if err != nil {
		return nil, err
	}
	return []any{txid, result}, nil
}

// Invoke endorses and submits the invocation and returns its transaction ID and result. The
// calls to the peers and the waits between retries run under viewCtx's context.
func (i *InvokeView) Invoke(viewCtx view.Context) (string, []byte, error) {
	// TODO: endorse and then send to ordering
	info := &info{
		chaincodeName: i.invokeCall.ChaincodeName,
		network:       i.invokeCall.Network,
		channel:       i.invokeCall.Channel,
		identity:      i.invokeCall.InvokerIdentity,
	}
	chaincode, err := getChaincode(viewCtx, info)
	if err != nil {
		return "", nil, err
	}
	i.invokeCall.InvokerIdentity = info.identity

	logger.Debugf("chaincode [%s:%s:%s] is a standard chaincode", i.invokeCall.Network, i.invokeCall.Channel, i.invokeCall.ChaincodeName)
	invocation := chaincode.Invoke(i.invokeCall.Function, i.invokeCall.Args...).WithInvokerIdentity(i.invokeCall.InvokerIdentity)
	for _, k := range slices.Sorted(maps.Keys(i.invokeCall.TransientMap)) {
		invocation.WithTransientEntry(k, i.invokeCall.TransientMap[k])
	}
	if len(i.invokeCall.EndorsersMSPIDs) != 0 {
		invocation.WithEndorsersByMSPIDs(i.invokeCall.EndorsersMSPIDs...)
	}
	if i.invokeCall.EndorsersFromMyOrg {
		invocation.WithEndorsersFromMyOrg()
	}
	if i.invokeCall.SetNumRetries {
		invocation.WithNumRetries(i.invokeCall.NumRetries)
	}
	if i.invokeCall.SetRetrySleep {
		invocation.WithRetrySleep(i.invokeCall.RetrySleep)
	}

	txid, result, err := invocation.Call(viewCtx.Context())
	if err != nil {
		return "", nil, err
	}
	return txid, result, nil
}

// WithTransientEntry adds the transient entry k with value to the invocation.
func (i *InvokeView) WithTransientEntry(k string, v any) *InvokeView {
	if i.invokeCall.TransientMap == nil {
		i.invokeCall.TransientMap = map[string]any{}
	}
	i.invokeCall.TransientMap[k] = v
	return i
}

// WithNetwork sets the network to use; empty means the default network.
func (i *InvokeView) WithNetwork(name string) *InvokeView {
	i.invokeCall.Network = name
	return i
}

// WithChannel sets the channel to use; empty means the default channel of the
// network.
func (i *InvokeView) WithChannel(name string) *InvokeView {
	i.invokeCall.Channel = name
	return i
}

// WithEndorsersByMSPIDs restricts the endorsing peers to those of the given MSP
// IDs.
func (i *InvokeView) WithEndorsersByMSPIDs(mspIDs ...string) *InvokeView {
	i.invokeCall.EndorsersMSPIDs = mspIDs
	return i
}

// WithEndorsersFromMyOrg restricts the endorsing peers to those of the signer's
// MSP, unless WithEndorsersByMSPIDs names the MSPs.
func (i *InvokeView) WithEndorsersFromMyOrg() *InvokeView {
	i.invokeCall.EndorsersFromMyOrg = true
	return i
}

// WithSignerIdentity sets the identity that signs the invocation; none means
// the default identity of the network.
func (i *InvokeView) WithSignerIdentity(id view.Identity) *InvokeView {
	i.invokeCall.InvokerIdentity = id
	return i
}

// WithNumRetries sets how many times the call is attempted, the first attempt
// included.
func (i *InvokeView) WithNumRetries(numRetries uint) *InvokeView {
	i.invokeCall.SetNumRetries = true
	i.invokeCall.NumRetries = numRetries
	return i
}

// WithRetrySleep sets the time to wait between attempts.
func (i *InvokeView) WithRetrySleep(duration time.Duration) *InvokeView {
	i.invokeCall.SetRetrySleep = true
	i.invokeCall.RetrySleep = duration
	return i
}
