/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"testing"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	ledgerrwset "github.com/hyperledger/fabric-protos-go-apiv2/ledger/rwset"
	"github.com/hyperledger/fabric-protos-go-apiv2/ledger/rwset/kvrwset"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/protoutil"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rwset"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rwset/fake"
)

func TestReadWriteSetZeroValue(t *testing.T) {
	t.Parallel()

	var s ReadWriteSet
	require.Empty(t, s.Namespaces())
	require.Zero(t, s.NumReads("ns"))
	require.Zero(t, s.NumWrites("ns"))
	_, err := s.GetReadKeyAt("ns", 0)
	require.Error(t, err)
	_, err = s.GetReadVersion("ns", "k")
	require.Error(t, err)
	_, _, err = s.GetWriteAt("ns", 0)
	require.Error(t, err)
	_, err = s.GetWrite("ns", "k")
	require.Error(t, err)
	_, err = s.GetStateMetadata("ns", "k")
	require.Error(t, err)
}

func TestReadWriteSet(t *testing.T) {
	t.Parallel()

	rws := rwset.EmptyRWSet()
	rws.ReadSet.Add("ns1", "r2", []byte("v2"))
	rws.ReadSet.Add("ns1", "r1", []byte("v1"))
	require.NoError(t, rws.WriteSet.Add("ns2", "w2", []byte("x2")))
	require.NoError(t, rws.WriteSet.Add("ns2", "w1", []byte("x1")))
	require.NoError(t, rws.WriteSet.Add("ns2", "gone", nil))
	require.NoError(t, rws.MetaWriteSet.Add("ns3", "m", map[string][]byte{"k": []byte("mv")}))
	s := ReadWriteSet{rws: rws}

	require.Equal(t, []string{"ns1", "ns2", "ns3"}, s.Namespaces())

	t.Run("reads in read order", func(t *testing.T) {
		t.Parallel()
		require.Equal(t, 2, s.NumReads("ns1"))
		for i, want := range []string{"r2", "r1"} {
			key, err := s.GetReadKeyAt("ns1", i)
			require.NoError(t, err)
			require.Equal(t, want, key)
		}
		_, err := s.GetReadKeyAt("ns1", 2)
		require.Error(t, err)
		_, err = s.GetReadKeyAt("ns1", -1)
		require.Error(t, err)
		version, err := s.GetReadVersion("ns1", "r1")
		require.NoError(t, err)
		require.Equal(t, []byte("v1"), version)
		_, err = s.GetReadVersion("ns1", "missing")
		require.Error(t, err)
	})

	t.Run("writes in write order", func(t *testing.T) {
		t.Parallel()
		require.Equal(t, 3, s.NumWrites("ns2"))
		for i, want := range []struct {
			key   string
			value []byte
		}{{"w2", []byte("x2")}, {"w1", []byte("x1")}, {"gone", nil}} {
			key, value, err := s.GetWriteAt("ns2", i)
			require.NoError(t, err)
			require.Equal(t, want.key, key)
			require.Equal(t, want.value, value)
		}
		_, _, err := s.GetWriteAt("ns2", 3)
		require.Error(t, err)
		_, _, err = s.GetWriteAt("ns2", -1)
		require.Error(t, err)
		value, err := s.GetWrite("ns2", "w1")
		require.NoError(t, err)
		require.Equal(t, []byte("x1"), value)
		value, err = s.GetWrite("ns2", "gone")
		require.NoError(t, err, "a delete is a write")
		require.Empty(t, value)
		_, err = s.GetWrite("ns2", "missing")
		require.Error(t, err)
	})

	t.Run("metadata writes", func(t *testing.T) {
		t.Parallel()
		meta, err := s.GetStateMetadata("ns3", "m")
		require.NoError(t, err)
		require.Equal(t, map[string][]byte{"k": []byte("mv")}, meta)
		_, err = s.GetStateMetadata("ns3", "missing")
		require.Error(t, err)
	})

	t.Run("returned values are copies", func(t *testing.T) {
		t.Parallel()
		version, err := s.GetReadVersion("ns1", "r2")
		require.NoError(t, err)
		version[0] = 'X'
		_, value, err := s.GetWriteAt("ns2", 0)
		require.NoError(t, err)
		value[0] = 'X'
		written, err := s.GetWrite("ns2", "w1")
		require.NoError(t, err)
		written[0] = 'X'
		meta, err := s.GetStateMetadata("ns3", "m")
		require.NoError(t, err)
		meta["k"][0] = 'X'
		meta["new"] = nil

		version, err = s.GetReadVersion("ns1", "r2")
		require.NoError(t, err)
		require.Equal(t, []byte("v2"), version)
		_, value, err = s.GetWriteAt("ns2", 0)
		require.NoError(t, err)
		require.Equal(t, []byte("x2"), value)
		written, err = s.GetWrite("ns2", "w1")
		require.NoError(t, err)
		require.Equal(t, []byte("x1"), written)
		meta, err = s.GetStateMetadata("ns3", "m")
		require.NoError(t, err)
		require.Equal(t, map[string][]byte{"k": []byte("mv")}, meta)
	})
}

func TestEndorserTransactionReadWriteSet(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		kv, err := proto.Marshal(&kvrwset.KVRWSet{
			Reads:  []*kvrwset.KVRead{{Key: "k1", Version: &kvrwset.Version{BlockNum: 1, TxNum: 2}}},
			Writes: []*kvrwset.KVWrite{{Key: "k2", Value: []byte("v2")}},
			MetadataWrites: []*kvrwset.KVMetadataWrite{
				{Key: "k3", Entries: []*kvrwset.KVMetadataEntry{{Name: "m1", Value: []byte("mv1")}}},
			},
		})
		require.NoError(t, err)
		results, err := proto.Marshal(&ledgerrwset.TxReadWriteSet{
			DataModel: ledgerrwset.TxReadWriteSet_KV,
			NsRwset:   []*ledgerrwset.NsReadWriteSet{{Namespace: "ns1", Rwset: kv}},
		})
		require.NoError(t, err)
		payl, chdr := endorserTransaction(t, results)

		s, err := EndorserTransactionReadWriteSet("test-network", payl, chdr)
		require.NoError(t, err)
		require.Equal(t, []string{"ns1"}, s.Namespaces())
		key, err := s.GetReadKeyAt("ns1", 0)
		require.NoError(t, err)
		require.Equal(t, "k1", key)
		value, err := s.GetWrite("ns1", "k2")
		require.NoError(t, err)
		require.Equal(t, []byte("v2"), value)
		meta, err := s.GetStateMetadata("ns1", "k3")
		require.NoError(t, err)
		require.Equal(t, []byte("mv1"), meta["m1"])
	})

	t.Run("invalid read-write set", func(t *testing.T) {
		t.Parallel()
		payl, chdr := endorserTransaction(t, []byte("bad-rwset"))
		_, err := EndorserTransactionReadWriteSet("test-network", payl, chdr)
		require.ErrorContains(t, err, "provided invalid read-write set bytes")
	})
}

// endorserTransaction returns the payload and channel header of a signed endorser
// transaction whose chaincode action carries results.
func endorserTransaction(t *testing.T, results []byte) (*cb.Payload, *cb.ChannelHeader) {
	t.Helper()

	creator, nonce := []byte("creator"), []byte("nonce")
	cis := &pb.ChaincodeInvocationSpec{ChaincodeSpec: &pb.ChaincodeSpec{
		Type:        pb.ChaincodeSpec_GOLANG,
		ChaincodeId: &pb.ChaincodeID{Name: "mycc", Version: "v1"},
		Input:       &pb.ChaincodeInput{Args: [][]byte{[]byte("invoke")}},
	}}
	proposal, _, err := protoutil.CreateChaincodeProposalWithTxIDNonceAndTransient(
		protoutil.ComputeTxID(nonce, creator), cb.HeaderType_ENDORSER_TRANSACTION, "mychannel", cis, nonce, creator, nil,
	)
	require.NoError(t, err)
	response := &pb.Response{Status: 200, Message: "OK"}
	prp, err := protoutil.GetBytesProposalResponsePayload([]byte("proposal-hash"), response, results, nil, cis.ChaincodeSpec.ChaincodeId)
	require.NoError(t, err)
	env, err := protoutil.CreateSignedTx(proposal, &fake.SignerSerializer{Serialized: creator, Signature: []byte("signature")}, &pb.ProposalResponse{
		Payload:     prp,
		Response:    response,
		Endorsement: &pb.Endorsement{Endorser: []byte("endorser"), Signature: []byte("endorser-sig")},
	})
	require.NoError(t, err)
	payl, err := protoutil.UnmarshalPayload(env.Payload)
	require.NoError(t, err)
	chdr, err := protoutil.UnmarshalChannelHeader(payl.Header.ChannelHeader)
	require.NoError(t, err)
	return payl, chdr
}
