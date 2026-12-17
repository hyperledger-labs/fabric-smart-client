/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"cmp"
	"context"

	"go.opentelemetry.io/otel/trace"
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	kmsdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id/kms/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/multiplexed"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
)

// provideTracerProviders builds the tracer providers under ctx and provides them in c. The
// view module's Init calls it first, before any service that traces is built. A failure is
// provided with the providers, so every service that needs them fails with it.
func provideTracerProviders(ctx context.Context, c *dig.Container) error {
	var (
		tp    tracerProviders
		tpErr error
	)
	if err := c.Invoke(func(m metrics.Provider, cs driver.ConfigService) {
		tp, tpErr = newTracerProvider(ctx, m, cs)
	}); err != nil {
		return err
	}
	return provideOpened(c, tp, tpErr)
}

func newTracerProvider(ctx context.Context, metricsProvider metrics.Provider, configService driver.ConfigService) (tracerProviders, error) {
	base, err := tracing.NewProviderFromConfigService(ctx, configService)
	if err != nil {
		return tracerProviders{}, err
	}
	backed := tracing.NewProviderWithBackingProvider(base, metricsProvider)
	return tracerProviders{
		Base:    base,
		Backed:  backed,
		Default: backed,
	}, nil
}

type tracerProviders struct {
	dig.Out

	// Base explicitly requires no bound metrics provider
	Base trace.TracerProvider `name:"base-tracer-provider"`

	// Backed explicitly requires a bound metrics provider
	Backed trace.TracerProvider `name:"backed-tracer-provider"`

	// Default is the default tracing provider
	Default tracing.Provider
}

// newMultiplexedDriver builds the storage driver over the drivers of DBDriversGroup. It fails if
// two of them share a name.
func newMultiplexedDriver(in struct {
	dig.In
	Config  driver.ConfigService
	Drivers []vstore.NamedDriver[vstore.Driver] `group:"fsc-db-drivers"`
},
) (multiplexed.Driver, error) {
	seen := map[vstore.PersistenceType]bool{}
	for _, d := range in.Drivers {
		if seen[d.Name] {
			return multiplexed.Driver{}, errors.Errorf("two storage drivers are named [%s] in the %s group", d.Name, DBDriversGroup)
		}
		seen[d.Name] = true
	}
	return multiplexed.NewDriver(in.Config, in.Drivers...), nil
}

// newKMSDriver returns the KMS driver that fsc.identity.type names, "file" if unset. It fails
// if two drivers of KMSDriversGroup share a name.
func newKMSDriver(in struct {
	dig.In
	Config  driver.ConfigService
	Drivers []kmsdriver.NamedDriver `group:"fsc-kms-drivers"`
},
) (kmsdriver.Driver, error) {
	seen := map[kmsdriver.Name]bool{}
	for _, d := range in.Drivers {
		if seen[d.Name] {
			return nil, errors.Errorf("two KMS drivers are named [%s] in the %s group", d.Name, KMSDriversGroup)
		}
		seen[d.Name] = true
	}
	driverName := cmp.Or(in.Config.GetString("fsc.identity.type"), "file")
	for _, d := range in.Drivers {
		if string(d.Name) == driverName {
			return d.Driver, nil
		}
	}
	return nil, errors.Errorf("unknown fsc.identity.type [%s]", driverName)
}
