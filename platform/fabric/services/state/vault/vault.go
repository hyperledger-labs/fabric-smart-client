/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault

import (
	"context"
	"encoding/json"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver/ledger"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/endorser"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

type storage interface {
	NewQueryExecutor(ctx context.Context) (ledger.QueryExecutor, error)
}

type localMembership interface {
	DefaultIdentity() view.Identity
}

type vault struct {
	sp              services.Provider
	network         string
	channel         string
	vaultStore      storage
	localMembership localMembership
}

func (f *vault) GetState(ctx context.Context, namespace driver.Namespace, id driver.PKey, out any) error {
	qe, err := f.vaultStore.NewQueryExecutor(ctx)
	if err != nil {
		return err
	}
	defer func() {
		_ = qe.Done()
	}()

	value, err := qe.GetState(ctx, namespace, id)
	if err != nil {
		return err
	}
	if value == nil || len(value.Raw) == 0 {
		return errors.Wrapf(state.ErrNotFound, "id [%s]", id)
	}

	if err := json.Unmarshal(value.Raw, out); err != nil {
		return err
	}
	return nil
}

func (f *vault) GetStateCertification(ctx context.Context, namespace driver.Namespace, key driver.PKey) ([]byte, error) {
	tx, err := endorser.NewTransactionWith(ctx, f.sp, f.network, f.channel, f.localMembership.DefaultIdentity())
	if err != nil {
		return nil, errors.Wrapf(err, "failed creating transaction [%s:%s]", namespace, key)
	}
	defer tx.Close()
	tx.SetProposal(namespace, "", "state_certification", namespace, key)
	rws, err := tx.RWSet()
	if err != nil {
		return nil, errors.Wrapf(err, "failed getting rws [%s:%s]", namespace, key)
	}
	v, err := rws.GetState(namespace, key)
	if err != nil {
		return nil, errors.Wrapf(err, "failed retrieving state [%s:%s]", namespace, key)
	}
	if err := rws.SetState(namespace, key, v); err != nil {
		return nil, errors.Wrapf(err, "failed setting state [%s:%s]", namespace, key)
	}
	err = tx.Endorse()
	if err != nil {
		return nil, errors.Wrapf(err, "failed endorsing transaction [%s:%s]", namespace, key)
	}
	raw, err := tx.Bytes()
	if err != nil {
		return nil, errors.Wrapf(err, "failed marshalling transaction [%s:%s]", namespace, key)
	}
	return raw, nil
}

type service struct {
	sp   services.Provider
	fnsp *fabric.NetworkServiceProvider
}

func NewService(sp services.Provider, fnsp *fabric.NetworkServiceProvider) *service {
	return &service{sp: sp, fnsp: fnsp}
}

func (w *service) Vault(network, channel string) (state.Vault, error) {
	fns, err := w.fnsp.FabricNetworkService(network)
	if err != nil {
		return nil, err
	}
	ch, err := fns.Channel(channel)
	if err != nil {
		return nil, err
	}
	return &vault{
		sp:              w.sp,
		network:         fns.Name(),
		channel:         ch.Name(),
		vaultStore:      ch.Vault(),
		localMembership: fns.LocalMembership(),
	}, nil
}
