/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package chaincode_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/hyperledger/fabric-protos-go-apiv2/gossip"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/chaincode"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/discovery"
	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// TestManager_Stop_StopsDiscoveryCache asserts a Manager's per-chaincode discovery
// cache goroutine stops when the Manager is stopped.
//
// The Manager is rooted at a context this test never cancels, so Stop() is the only
// thing that can retire the cache goroutine; goleak fails the test if it survives.
func TestManager_Stop_StopsDiscoveryCache(t *testing.T) { //nolint:paralleltest // uses goleak.VerifyNone; must run serially
	defer goleak.VerifyNone(t)

	mockCS := &fdrivermock.ConfigService{}
	mockCS.NetworkNameReturns("test-network")
	mockCC := &fdrivermock.ChannelConfig{}
	mockCC.IDReturns("test-channel")
	mockCC.GetNumRetriesReturns(1)
	mockCC.GetRetrySleepReturns(0)
	mockCC.DiscoveryTimeoutReturns(time.Second)
	mockCC.DiscoveryDefaultTTLReturns(time.Second)

	m := chaincode.NewManager(
		context.Background(),
		"test-network",
		"test-channel",
		mockCS,
		mockCC,
		1,
		0,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
	)

	// Force creation of a chaincode (and thus its discovery cache).
	cc := m.Chaincode("cc")
	require.NotNil(t, cc)
	require.Same(t, cc, m.Chaincode("cc"), "a chaincode is built once per name")
	require.NotSame(t, cc, m.Chaincode("other"))

	m.Stop()
}

// newPeerFixture returns a discovery peer carrying the minimum an alive
// message needs for toDiscoveredPeers to consider it, so that tests exercise
// validation rather than the earlier skip paths.
func newPeerFixture(t *testing.T, mspID, endpoint string, identity []byte) *discovery.Peer {
	t.Helper()
	return &discovery.Peer{
		MSPID:    mspID,
		Identity: identity,
		AliveMessage: &discovery.SignedGossipMessage{
			GossipMessage: &gossip.GossipMessage{
				Content: &gossip.GossipMessage_AliveMsg{
					AliveMsg: &gossip.AliveMessage{
						Membership: &gossip.Member{Endpoint: endpoint},
						Timestamp:  &gossip.PeerTime{IncNum: 1, SeqNum: 1},
					},
				},
			},
		},
	}
}

// discoverPeers runs a peers-query discovery whose response reports the given
// peers, against a chaincode whose trust anchor is the fixture's MSPProvider.
func discoverPeers(t *testing.T, fix *discoveryTestFixture, peers ...*discovery.Peer) ([]driver.DiscoveredPeer, error) {
	t.Helper()
	fix.ChannelResponse.PeersReturns(peers, nil)

	d := chaincode.NewDiscovery(fix.Chaincode)
	d.QueryForPeers = true
	return d.GetPeers(t.Context())
}

func TestToDiscoveredPeersValidIdentityPasses(t *testing.T) {
	t.Parallel()

	fix := setupDiscoveryTest(t)

	id := &fdrivermock.MSPIdentity{}
	id.GetMSPIdentifierReturns("Org1MSP")
	id.ValidateReturns(nil)

	mgr := &fdrivermock.MSPManager{}
	mgr.DeserializeIdentityReturns(id, nil)

	fix.MSPProvider.MSPManagerReturns(mgr)
	fix.MSPProvider.TLSRootCertsByMSPIDReturns([][]byte{[]byte("trusted-root")}, nil)

	peers, err := discoverPeers(t, fix, newPeerFixture(t, "Org1MSP", "peer0:7051", []byte("id-bytes")))
	require.NoError(t, err)
	require.Len(t, peers, 1)
	require.Equal(t, "peer0:7051", peers[0].Endpoint)
	require.Equal(t, "Org1MSP", peers[0].MSPID)
	require.Equal(t, [][]byte{[]byte("trusted-root")}, peers[0].TLSRootCerts,
		"TLS roots must come from the channel config, not the discovery response")
}

func TestToDiscoveredPeersUntrustedCADropped(t *testing.T) {
	t.Parallel()

	fix := setupDiscoveryTest(t)

	mgr := &fdrivermock.MSPManager{}
	mgr.DeserializeIdentityReturns(nil, errors.New("the supplied identity is not valid: x509: certificate signed by unknown authority"))

	fix.MSPProvider.MSPManagerReturns(mgr)

	peers, err := discoverPeers(t, fix, newPeerFixture(t, "Org1MSP", "evil:7051", []byte("forged")))
	require.Error(t, err, "a response whose only peer fails validation must not succeed")
	require.Empty(t, peers)
	require.Contains(t, err.Error(), "validation",
		"error must attribute the empty result to validation, got [%v]", err)
}

func TestToDiscoveredPeersInvalidIdentityDropped(t *testing.T) {
	t.Parallel()

	fix := setupDiscoveryTest(t)

	id := &fdrivermock.MSPIdentity{}
	id.GetMSPIdentifierReturns("Org1MSP")
	id.ValidateReturns(errors.New("certificate revoked"))

	mgr := &fdrivermock.MSPManager{}
	mgr.DeserializeIdentityReturns(id, nil)

	fix.MSPProvider.MSPManagerReturns(mgr)

	peers, err := discoverPeers(t, fix, newPeerFixture(t, "Org1MSP", "revoked:7051", []byte("id-bytes")))
	require.Error(t, err)
	require.Empty(t, peers)
}

func TestToDiscoveredPeersMSPIDMismatchDropped(t *testing.T) {
	t.Parallel()

	fix := setupDiscoveryTest(t)

	// A genuine Org2 identity presented as an Org1 peer: valid in itself, but
	// not under the MSP the discovery response claimed.
	id := &fdrivermock.MSPIdentity{}
	id.GetMSPIdentifierReturns("Org2MSP")
	id.ValidateReturns(nil)

	mgr := &fdrivermock.MSPManager{}
	mgr.DeserializeIdentityReturns(id, nil)

	fix.MSPProvider.MSPManagerReturns(mgr)

	peers, err := discoverPeers(t, fix, newPeerFixture(t, "Org1MSP", "peer0:7051", []byte("org2-id")))
	require.Error(t, err)
	require.Empty(t, peers)
}

func TestToDiscoveredPeersRogueDroppedOthersKept(t *testing.T) {
	t.Parallel()

	fix := setupDiscoveryTest(t)

	good := &fdrivermock.MSPIdentity{}
	good.GetMSPIdentifierReturns("Org1MSP")
	good.ValidateReturns(nil)

	mgr := &fdrivermock.MSPManager{}
	// First peer fails, second passes.
	mgr.DeserializeIdentityReturnsOnCall(0, nil, errors.New("certificate signed by unknown authority"))
	mgr.DeserializeIdentityReturnsOnCall(1, good, nil)

	fix.MSPProvider.MSPManagerReturns(mgr)
	fix.MSPProvider.TLSRootCertsByMSPIDReturns([][]byte{[]byte("trusted-root")}, nil)

	peers, err := discoverPeers(t, fix,
		newPeerFixture(t, "Org1MSP", "evil:7051", []byte("forged")),
		newPeerFixture(t, "Org1MSP", "peer0:7051", []byte("genuine")),
	)
	require.NoError(t, err, "one rogue peer must not fail an otherwise satisfiable set")
	require.Len(t, peers, 1)
	require.Equal(t, "peer0:7051", peers[0].Endpoint)
}

// TestToDiscoveredPeersConfigRejectedPropagates asserts that a rejected
// channel configuration is reported as a configuration problem, not as a
// peer that failed MSP validation. Those are different operational
// conditions: without this distinction, a node starting up during a config
// race reports its own peers as cryptographically untrusted, sending an
// operator hunting a CA problem that does not exist.
func TestToDiscoveredPeersConfigRejectedPropagates(t *testing.T) {
	t.Parallel()

	fix := setupDiscoveryTest(t)

	mgr := &fdrivermock.MSPManager{}
	mgr.DeserializeIdentityReturns(nil, driver.ErrConfigRejected)

	fix.MSPProvider.MSPManagerReturns(mgr)

	_, err := discoverPeers(t, fix, newPeerFixture(t, "Org1MSP", "peer0:7051", []byte("id-bytes")))
	require.ErrorIs(t, err, driver.ErrConfigRejected)
	require.NotContains(t, err.Error(), "failed MSP validation",
		"a configuration that is unavailable must not be reported as peers failing validation")
}

// TestToDiscoveredPeersNotInitializedPropagates is
// TestToDiscoveredPeersConfigRejectedPropagates's twin for the other
// deferred-configuration error: deleting just the ErrNotInitialized disjunct
// from toDiscoveredPeers's fail-fast check leaves the ErrConfigRejected test
// green, so both errors need their own witness.
func TestToDiscoveredPeersNotInitializedPropagates(t *testing.T) {
	t.Parallel()

	fix := setupDiscoveryTest(t)

	mgr := &fdrivermock.MSPManager{}
	mgr.DeserializeIdentityReturns(nil, driver.ErrNotInitialized)

	fix.MSPProvider.MSPManagerReturns(mgr)

	_, err := discoverPeers(t, fix, newPeerFixture(t, "Org1MSP", "peer0:7051", []byte("id-bytes")))
	require.ErrorIs(t, err, driver.ErrNotInitialized)
	require.NotContains(t, err.Error(), "failed MSP validation",
		"a configuration that is unavailable must not be reported as peers failing validation")
}

// TestToDiscoveredPeersWaitsForTheConfiguration asserts that discovery waits for
// the channel configuration under the caller's context, bounded by the discovery
// timeout, and reports a wait that ends without one unchanged.
func TestToDiscoveredPeersWaitsForTheConfiguration(t *testing.T) {
	t.Parallel()

	fix := setupDiscoveryTest(t)
	var hasDeadline bool
	fix.MSPProvider.WaitForConfigStub = func(ctx context.Context) error {
		_, hasDeadline = ctx.Deadline()
		return driver.ErrNotInitialized
	}

	_, err := discoverPeers(t, fix, newPeerFixture(t, "Org1MSP", "peer0:7051", []byte("id-bytes")))
	require.ErrorIs(t, err, driver.ErrNotInitialized)
	require.Equal(t, 1, fix.MSPProvider.WaitForConfigCallCount())
	require.True(t, hasDeadline, "the wait must be bounded by the discovery timeout")
	require.Zero(t, fix.MSPProvider.MSPManagerCallCount(), "peers must not be checked without a configuration")
}

// TestToDiscoveredPeersEmptySetIsNotAValidationFailure asserts the design
// property that a legitimately-empty filter result (no peers were ever
// discovered, so none were rejected) is not itself reported as a validation
// failure - only rejected > 0 warrants that error.
func TestToDiscoveredPeersEmptySetIsNotAValidationFailure(t *testing.T) {
	t.Parallel()

	fix := setupDiscoveryTest(t)
	peers, err := discoverPeers(t, fix)
	require.NoError(t, err, "an empty discovery result is not a validation failure")
	require.Empty(t, peers)
}

// TestToDiscoveredPeersTimedOutWaitPropagatesAsNotInitialized is
// TestToDiscoveredPeersNotInitializedPropagates's twin for a real waiting
// accessor's timeout rather than a mock returning the sentinel directly: it
// asserts that a wait that ran out - reported as driver.ErrNotInitialized wrapped with a
// "timed out waiting" message, exactly what deferred.Holder.WaitForValue now
// produces - is still classified as a configuration problem and not
// misreported as every peer having failed MSP validation.
func TestToDiscoveredPeersTimedOutWaitPropagatesAsNotInitialized(t *testing.T) {
	t.Parallel()

	fix := setupDiscoveryTest(t)

	mgr := &fdrivermock.MSPManager{}
	mgr.DeserializeIdentityReturns(nil, errors.Wrap(driver.ErrNotInitialized,
		"channel [test-channel] configuration not loaded: timed out waiting for channel [test-channel] configuration: context deadline exceeded"))

	fix.MSPProvider.MSPManagerReturns(mgr)

	_, err := discoverPeers(t, fix, newPeerFixture(t, "Org1MSP", "peer0:7051", []byte("id-bytes")))
	require.ErrorIs(t, err, driver.ErrNotInitialized)
	require.NotContains(t, err.Error(), "failed MSP validation",
		"a wait that timed out must not be reported as peers failing validation")
}

// discoverEndorsersForCollections runs an endorsers-query discovery for the
// named implicit collections, with the discovery response reporting the matching
// entry of perCollection for each one in turn. GetEndorsers queries once per
// collection, which is what makes every collection's endorsers a requirement
// rather than a preference.
func discoverEndorsersForCollections(t *testing.T, fix *discoveryTestFixture, collections []string, perCollection [][]*discovery.Peer) ([]driver.DiscoveredPeer, error) {
	t.Helper()
	require.Len(t, perCollection, len(collections), "one peer list per collection")

	for i, peers := range perCollection {
		fix.ChannelResponse.EndorsersReturnsOnCall(i, peers, nil)
	}

	d := chaincode.NewDiscovery(fix.Chaincode)
	d.WithImplicitCollections(collections...)
	return d.GetEndorsers(t.Context())
}

// mspManagerAcceptingOnly returns an MSPManager that validates identities of the
// given MSP and rejects every other one the way an untrusted CA would.
func mspManagerAcceptingOnly(mspID string) *fdrivermock.MSPManager {
	mgr := &fdrivermock.MSPManager{}
	mgr.DeserializeIdentityStub = func(serialized []byte) (driver.MSPIdentity, error) {
		if !strings.HasPrefix(string(serialized), mspID) {
			return nil, errors.New("the supplied identity is not valid: x509: certificate signed by unknown authority")
		}
		id := &fdrivermock.MSPIdentity{}
		id.GetMSPIdentifierReturns(mspID)
		id.ValidateReturns(nil)
		return id, nil
	}
	return mgr
}

// TestToDiscoveredPeersEmptiedImplicitCollectionIsReported asserts that an
// implicit collection left with no endorsers by validation fails the call, even
// though other collections still have some.
//
// Dropping an unrecognized peer instead of failing rests on the survivors still
// being able to satisfy the request, and for implicit collections they cannot:
// every organization in the set has to endorse. Returning the truncated set
// would trade the validation error an operator can act on for an opaque
// endorsement-policy failure later.
func TestToDiscoveredPeersEmptiedImplicitCollectionIsReported(t *testing.T) {
	t.Parallel()

	fix := setupDiscoveryTest(t)
	fix.MSPProvider.MSPManagerReturns(mspManagerAcceptingOnly("Org2MSP"))
	fix.MSPProvider.TLSRootCertsByMSPIDReturns([][]byte{[]byte("trusted-root")}, nil)

	peers, err := discoverEndorsersForCollections(t, fix,
		[]string{"Org1MSP", "Org2MSP"},
		[][]*discovery.Peer{
			{newPeerFixture(t, "Org1MSP", "peer0.org1:7051", []byte("Org1MSP-forged"))},
			{newPeerFixture(t, "Org2MSP", "peer0.org2:7051", []byte("Org2MSP-valid"))},
		},
	)
	require.Error(t, err, "a collection with no surviving endorser cannot be endorsed")
	require.Empty(t, peers)
	require.Contains(t, err.Error(), "Org1MSP",
		"the error must name the organization that was emptied, got [%v]", err)
	require.Contains(t, err.Error(), "failed MSP validation",
		"the error must say why the organization was emptied, got [%v]", err)
}

// TestToDiscoveredPeersImplicitCollectionKeepsGoodPeer asserts that the rule
// above is about an organization being emptied, not about any rejection in it: a
// collection that loses one peer and keeps another is still satisfiable, so the
// call succeeds with the survivor.
func TestToDiscoveredPeersImplicitCollectionKeepsGoodPeer(t *testing.T) {
	t.Parallel()

	fix := setupDiscoveryTest(t)
	fix.MSPProvider.MSPManagerReturns(mspManagerAcceptingOnly("Org1MSP"))
	fix.MSPProvider.TLSRootCertsByMSPIDReturns([][]byte{[]byte("trusted-root")}, nil)

	peers, err := discoverEndorsersForCollections(t, fix,
		[]string{"Org1MSP"},
		[][]*discovery.Peer{{
			newPeerFixture(t, "Org1MSP", "evil.org1:7051", []byte("forged")),
			newPeerFixture(t, "Org1MSP", "peer0.org1:7051", []byte("Org1MSP-valid")),
		}},
	)
	require.NoError(t, err)
	require.Len(t, peers, 1)
	require.Equal(t, "peer0.org1:7051", peers[0].Endpoint)
}

// TestToDiscoveredPeersImplicitCollectionWithNoPeersIsNotAValidationFailure
// asserts that a collection discovery reported no peers for at all is left as it
// was. Nothing was rejected, so there is no validation failure to report, and
// inventing one here would change what an unrelated empty result means.
func TestToDiscoveredPeersImplicitCollectionWithNoPeersIsNotAValidationFailure(t *testing.T) {
	t.Parallel()

	fix := setupDiscoveryTest(t)
	fix.MSPProvider.MSPManagerReturns(mspManagerAcceptingOnly("Org1MSP"))
	fix.MSPProvider.TLSRootCertsByMSPIDReturns([][]byte{[]byte("trusted-root")}, nil)

	// Org2MSP's query comes back empty rather than with peers that fail.
	peers, err := discoverEndorsersForCollections(t, fix,
		[]string{"Org1MSP", "Org2MSP"},
		[][]*discovery.Peer{
			{newPeerFixture(t, "Org1MSP", "peer0.org1:7051", []byte("Org1MSP-valid"))},
			nil,
		},
	)
	require.NoError(t, err)
	require.Len(t, peers, 1)
	require.Equal(t, "Org1MSP", peers[0].MSPID)
}

// TestToDiscoveredPeersResolvesMSPManagerOncePerCall asserts that
// toDiscoveredPeers obtains the driver.MSPManager once for the whole batch of
// peers rather than once per peer, so that every peer in one response is
// validated against the same membership. Resolving it per peer would let a
// configuration update landing mid-loop split a single response's verdicts
// across two configurations, admitting a peer the later one revokes.
//
// This is not what bounds the wait budget - MSPManager() only allocates, and the
// waiting is done by the manager's own DeserializeIdentity. What keeps a stalled
// configuration from being waited on once per peer is the fail-fast branch,
// which TestToDiscoveredPeersNotInitializedPropagates covers.
func TestToDiscoveredPeersResolvesMSPManagerOncePerCall(t *testing.T) {
	t.Parallel()

	fix := setupDiscoveryTest(t)

	mgr := &fdrivermock.MSPManager{}
	mgr.DeserializeIdentityReturns(nil, driver.ErrNotInitialized)

	fix.MSPProvider.MSPManagerReturns(mgr)

	_, err := discoverPeers(t, fix,
		newPeerFixture(t, "Org1MSP", "peer0:7051", []byte("id-bytes-0")),
		newPeerFixture(t, "Org1MSP", "peer1:7051", []byte("id-bytes-1")),
		newPeerFixture(t, "Org1MSP", "peer2:7051", []byte("id-bytes-2")),
	)
	require.ErrorIs(t, err, driver.ErrNotInitialized)
	require.Equal(t, 1, fix.MSPProvider.MSPManagerCallCount(),
		"MSPManager must be resolved once per toDiscoveredPeers call, not once per peer")
}

// GetPeers for several implicit collections returns the peers of each collection's
// organization: filtering once per collection, each pass on the previous one's output, kept
// no peer as soon as two collections were asked for.
func TestGetPeersForSeveralImplicitCollections(t *testing.T) {
	t.Parallel()

	fix := setupDiscoveryTest(t)
	mgr := &fdrivermock.MSPManager{}
	mgr.DeserializeIdentityStub = func(serialized []byte) (driver.MSPIdentity, error) {
		id := &fdrivermock.MSPIdentity{}
		id.GetMSPIdentifierReturns(strings.SplitN(string(serialized), "-", 2)[0])
		id.ValidateReturns(nil)
		return id, nil
	}
	fix.MSPProvider.MSPManagerReturns(mgr)
	fix.MSPProvider.TLSRootCertsByMSPIDReturns([][]byte{[]byte("trusted-root")}, nil)
	fix.ChannelResponse.PeersReturns([]*discovery.Peer{
		newPeerFixture(t, "Org1MSP", "peer0.org1:7051", []byte("Org1MSP-peer0")),
		newPeerFixture(t, "Org2MSP", "peer0.org2:7051", []byte("Org2MSP-peer0")),
		newPeerFixture(t, "Org3MSP", "peer0.org3:7051", []byte("Org3MSP-peer0")),
	}, nil)

	d := chaincode.NewDiscovery(fix.Chaincode)
	d.QueryForPeers = true
	d.WithImplicitCollections("Org1MSP", "Org2MSP")
	peers, err := d.GetPeers(t.Context())
	require.NoError(t, err)

	mspIDs := make([]string, 0, len(peers))
	for _, p := range peers {
		mspIDs = append(mspIDs, p.MSPID)
	}
	require.ElementsMatch(t, []string{"Org1MSP", "Org2MSP"}, mspIDs)
}
