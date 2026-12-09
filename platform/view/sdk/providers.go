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
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/multiplexed"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
)

func newTracerProvider(metricsProvider metrics.Provider, configService vdriver.ConfigService) (tracerProviders, error) {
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

func newMultiplexedDriver(in struct {
	dig.In
	Config  vdriver.ConfigService
	Drivers []dbdriver.NamedDriver[dbdriver.Driver] `group:"fsc-db-drivers"`
},
) multiplexed.Driver {
	return multiplexed.NewDriver(in.Config, in.Drivers...)
}

func newKMSDriver(in struct {
	dig.In
	Config  vdriver.ConfigService
	Drivers []vdriver.NamedKMSDriver `group:"fsc-kms-drivers"`
},
) (vdriver.KMSDriver, error) {
	driverName := cmp.Or(in.Config.GetString("fsc.identity.type"), "file")
	for _, d := range in.Drivers {
		if string(d.Name) == driverName {
			return d.Driver, nil
		}
	}
	return nil, errors.Errorf("unknown fsc.identity.type [%s]", driverName)
}
