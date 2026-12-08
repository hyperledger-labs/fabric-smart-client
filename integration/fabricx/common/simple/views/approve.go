/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import (
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabricx/services/queryservice"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

type ApproveView struct{}

func (*ApproveView) Call(viewCtx view.Context) (any, error) {
	logger.Infof("Approve View called! great")

	tx, err := state.ReceiveTransaction(viewCtx)
	if err != nil {
		return nil, err
	}

	network, ch, err := fabric.GetChannel(viewCtx, tx.Network(), tx.Channel())
	if err != nil {
		return nil, err
	}
	qs, err := queryservice.GetQueryService(viewCtx, network.Name(), ch.Name())
	if err != nil {
		return nil, err
	}

	// check that the proposal is signed by a party who can write to the channel
	if err := ch.ACLProvider().CheckACL(tx.SignedProposal()); err != nil {
		return nil, err
	}

	// check that tx has a create command
	commands, err := tx.Commands()
	if err != nil {
		return nil, err
	}
	if commands.Count() != 1 {
		return nil, errors.Errorf("cmd count is wrong, expected 1 but got %d", commands.Count())
	}

	cmd := commands.At(0)
	if cmd.Name != "create" {
		return nil, errors.Errorf("cmd type is wrong, expected `create` but got %s", cmd.Name)
	}

	numOutputs, err := tx.NumOutputs(viewCtx.Context())
	if err != nil {
		return nil, err
	}
	if numOutputs != 1 {
		return nil, errors.Errorf("num of output must be 1, got %d", numOutputs)
	}

	obj := &SomeObject{}
	if err = tx.GetOutputAt(viewCtx.Context(), 0, obj); err != nil {
		return nil, err
	}

	logger.Infof("Check with the committer if the object exists ( using the QS )")
	objKey, err := obj.GetLinearID()
	if err != nil {
		return nil, err
	}

	val, err := qs.GetState(viewCtx.Context(), "simple", objKey)
	if err != nil {
		return nil, err
	}

	// note that this obj should not yet exist
	if val != nil {
		return nil, errors.New("this should be an error")
	}

	// some additional checks
	if obj.Value < 0 {
		return nil, errors.Errorf("obj value can not be smaller than 0, got %d", obj.Value)
	}

	// The approver is ready to send back the transaction signed
	if _, err = viewCtx.RunView(state.NewEndorseView(tx)); err != nil {
		return nil, err
	}

	logger.Infof("Finished approving")

	return nil, nil
}
