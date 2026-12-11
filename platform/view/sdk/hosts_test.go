/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/config/configtest"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/viewservice"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
)

type stubHostFactory struct{ driver.HostFactory }

// installWithHost installs the view SDK with fsc.p2p.type set to p2pType and, when entries
// is not empty, those host provider entries provided before the view module installs.
func installWithHost(t *testing.T, p2pType string, entries ...HostProviderEntry) (*dig.Container, error) {
	t.Helper()
	registry := viewservice.NewServiceProvider()
	require.NoError(t, registry.RegisterService(configtest.ServiceFrom(t, "fsc:\n  p2p:\n    type: "+p2pType+"\n")))
	s := Compose(registry, &Module{})
	c := s.Container()
	for _, e := range entries {
		require.NoError(t, c.Provide(func() HostProviderEntry { return e }))
	}
	return c, s.Install(t.Context())
}

func fakeEntry(p2pType string, f driver.HostFactory) HostProviderEntry {
	return HostProviderEntry{Provider: HostProvider{
		Type: p2pType,
		New: func(HostDeps) (driver.HostFactory, error) {
			return f, nil
		},
	}}
}

// A module adds a host type through the group; the view module builds that provider, and
// only that one, when fsc.p2p.type names its type, compared case-insensitively.
func TestHostProviderSelectedByType(t *testing.T) {
	t.Parallel()
	fake := &stubHostFactory{}
	c, err := installWithHost(t, "FakeNet", fakeEntry("fakenet", fake))
	// The test configuration has no node identity, so Install fails later, registering
	// the identity service; the host check comes first and passes.
	require.ErrorContains(t, err, "failed registering type")
	require.NotContains(t, err.Error(), "fsc.p2p.type")
	require.NoError(t, c.Invoke(func(f driver.HostFactory) {
		require.Same(t, fake, f)
	}))
}

func TestHostProviderUnknownTypeFailsInstall(t *testing.T) {
	t.Parallel()
	_, err := installWithHost(t, "carrier-pigeon")
	require.ErrorContains(t, err, "unknown fsc.p2p.type [carrier-pigeon]")
	require.ErrorContains(t, err, "websocket")
}

// Two entries of one type fail Install, also when fsc.p2p.type names another type.
func TestHostProviderDuplicateTypeFailsInstall(t *testing.T) {
	t.Parallel()
	for _, p2pType := range []string{"fakenet", "websocket"} {
		t.Run(p2pType, func(t *testing.T) {
			t.Parallel()
			_, err := installWithHost(t, p2pType, fakeEntry("fakenet", &stubHostFactory{}), fakeEntry("FAKENET", &stubHostFactory{}))
			require.ErrorContains(t, err, "two host providers for fsc.p2p.type [fakenet]")
		})
	}
}
