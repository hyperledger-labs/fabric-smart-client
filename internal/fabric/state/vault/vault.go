/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault

import (
	"context"
	"encoding/json"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/lazy"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/endorser"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type storage interface {
	NewQueryExecutor(ctx context.Context) (driver.QueryExecutor, error)
}

type localMembership interface {
	DefaultIdentity() view.Identity
}

type vault struct {
	sp              view.ServiceProvider
	network         string
	channel         string
	vaultStore      storage
	localMembership localMembership
}

func (v *vault) GetState(ctx context.Context, namespace vstore.Namespace, id vstore.PKey, out any) error {
	qe, err := v.vaultStore.NewQueryExecutor(ctx)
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

	if s, ok := out.(state.State); ok {
		return s.SetFromBytes(value.Raw)
	}
	return json.Unmarshal(value.Raw, out)
}

func (v *vault) GetStateCertification(ctx context.Context, namespace vstore.Namespace, key vstore.PKey) ([]byte, error) {
	tx, err := endorser.NewTransactionWith(ctx, v.sp, fabric.WithNetwork(v.network), fabric.WithChannel(v.channel), fabric.WithCreator(v.localMembership.DefaultIdentity()))
	if err != nil {
		return nil, errors.Wrapf(err, "failed creating transaction [%s:%s]", namespace, key)
	}
	defer tx.Close()
	tx.SetProposal(driver.ProposalSpec{Chaincode: namespace, Function: "state_certification", Params: []string{namespace, key}})
	rws, err := tx.RWSet(ctx)
	if err != nil {
		return nil, errors.Wrapf(err, "failed getting rws [%s:%s]", namespace, key)
	}
	value, err := rws.GetState(ctx, namespace, key)
	if err != nil {
		return nil, errors.Wrapf(err, "failed retrieving state [%s:%s]", namespace, key)
	}
	if err := rws.SetState(ctx, namespace, key, value); err != nil {
		return nil, errors.Wrapf(err, "failed setting state [%s:%s]", namespace, key)
	}
	err = tx.Endorse(ctx)
	if err != nil {
		return nil, errors.Wrapf(err, "failed endorsing transaction [%s:%s]", namespace, key)
	}
	raw, err := tx.Bytes()
	if err != nil {
		return nil, errors.Wrapf(err, "failed marshalling transaction [%s:%s]", namespace, key)
	}
	return raw, nil
}

type vaultKey struct{ network, channel string }

// provider is the state.VaultProvider of a node.
type provider struct {
	sp     view.ServiceProvider
	fnsp   *fabric.NetworkServiceProvider
	vaults lazy.Provider[vaultKey, state.Vault]
}

// NewProvider returns the state.VaultProvider that builds the vault of a network and channel on the
// first call and shares it afterwards. A failed build is not cached, so the next call retries.
func NewProvider(sp view.ServiceProvider, fnsp *fabric.NetworkServiceProvider) *provider {
	p := &provider{sp: sp, fnsp: fnsp}
	p.vaults = lazy.NewProvider(p.newVault)
	return p
}

func (p *provider) Vault(network, channel string) (state.Vault, error) {
	return p.vaults.Get(vaultKey{network: network, channel: channel})
}

func (p *provider) newVault(k vaultKey) (state.Vault, error) {
	fns, err := p.fnsp.FabricNetworkService(k.network)
	if err != nil {
		return nil, err
	}
	ch, err := fns.Channel(k.channel)
	if err != nil {
		return nil, err
	}
	return &vault{
		sp:              p.sp,
		network:         fns.Name(),
		channel:         ch.Name(),
		vaultStore:      ch.Vault(),
		localMembership: fns.LocalMembership(),
	}, nil
}
