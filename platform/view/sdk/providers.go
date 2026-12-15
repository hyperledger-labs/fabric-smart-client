/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"cmp"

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

func newTracerProvider(metricsProvider metrics.Provider, configService driver.ConfigService) (tracerProviders, error) {
	base, err := tracing.NewProviderFromConfigService(configService)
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
	if name, dup := firstDuplicate(in.Drivers, func(d vstore.NamedDriver[vstore.Driver]) vstore.PersistenceType { return d.Name }); dup {
		return multiplexed.Driver{}, errors.Errorf("two storage drivers are named [%s] in the %s group", name, DBDriversGroup)
	}
	return multiplexed.NewDriver(in.Config, in.Drivers...), nil
}

func newKMSDriver(in struct {
	dig.In
	Config  driver.ConfigService
	Drivers []kmsdriver.NamedDriver `group:"fsc-kms-drivers"`
},
) (kmsdriver.Driver, error) {
	if name, dup := firstDuplicate(in.Drivers, func(d kmsdriver.NamedDriver) kmsdriver.Name { return d.Name }); dup {
		return nil, errors.Errorf("two KMS drivers are named [%s] in the %s group", name, KMSDriversGroup)
	}
	driverName := cmp.Or(in.Config.GetString("fsc.identity.type"), "file")
	for _, d := range in.Drivers {
		if string(d.Name) == driverName {
			return d.Driver, nil
		}
	}
	return nil, errors.Errorf("unknown fsc.identity.type [%s]", driverName)
}

// firstDuplicate returns the first name of items, as name gives it, that an earlier item
// already had, and true; or the zero value and false if every name is distinct.
func firstDuplicate[T any, N comparable](items []T, name func(T) N) (N, bool) {
	seen := make(map[N]struct{}, len(items))
	for _, it := range items {
		n := name(it)
		if _, ok := seen[n]; ok {
			return n, true
		}
		seen[n] = struct{}{}
	}
	var zero N
	return zero, false
}
