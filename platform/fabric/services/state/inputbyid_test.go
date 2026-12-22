/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/endorser"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// platformRWSet keeps the committed values apart from the transaction's writes and
// reads them as a driver does: without an option it uses defaultOpt, and a read from
// storage records a read.
type platformRWSet struct {
	*testRWSet
	committed  map[vstore.PKey]vstore.RawValue
	defaultOpt driver.GetStateOpt
}

func (r *platformRWSet) GetState(_ context.Context, ns vstore.Namespace, key vstore.PKey, opts ...driver.GetStateOpt) (vstore.RawValue, error) {
	opt := r.defaultOpt
	if len(opts) == 1 {
		opt = opts[0]
	}
	if opt != driver.FromStorage {
		if v, ok := r.state[ns][key]; ok {
			return cloneRaw(v), nil
		}
	}
	if opt == driver.FromIntermediate {
		return nil, nil
	}
	r.reads[ns] = append(r.reads[ns], testRead{key: key, value: cloneRaw(r.committed[key])})
	return cloneRaw(r.committed[key]), nil
}

// AddInputByLinearID reads the committed state, and records the read, also when the
// transaction already writes id, whatever the driver's default GetState option.
func TestAddInputByLinearIDReadsStorage(t *testing.T) {
	t.Parallel()

	for name, defaultOpt := range map[string]driver.GetStateOpt{
		"default FromStorage": driver.FromStorage,
		"default FromBoth":    driver.FromBoth,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			committed, err := json.Marshal(&House{Address: "committed", LinearID: "h1"})
			require.NoError(t, err)
			rws := &platformRWSet{
				testRWSet:  newTestRWSet(),
				committed:  map[vstore.PKey]vstore.RawValue{"h1": committed},
				defaultOpt: defaultOpt,
			}
			driverTx := newTestDriverTransaction(rws)
			driverTx.chaincode = "assetns"
			conf := &fdrivermock.ConfigService{}
			conf.DriverNameReturns(fabric.DriverName)
			fns := &fdrivermock.FabricNetworkService{}
			fns.ConfigServiceReturns(conf)
			endorserTx := &endorser.Transaction{Transaction: fabric.NewTransaction(fabric.NewNetworkService(nil, fns, "net"), driverTx)}
			tx := &Transaction{Transaction: endorserTx, Namespace: newNamespace(endorserTx)}

			pending, err := json.Marshal(&House{Address: "pending", LinearID: "h1"})
			require.NoError(t, err)
			require.NoError(t, rws.SetState(t.Context(), "assetns", "h1", pending))

			var in House
			require.NoError(t, tx.AddInputByLinearID(t.Context(), "h1", &in))
			require.Equal(t, "committed", in.Address)
			require.Equal(t, 1, rws.NumReads("assetns"))
		})
	}
}
