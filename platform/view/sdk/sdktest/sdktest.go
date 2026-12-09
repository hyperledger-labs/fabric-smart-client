/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package sdktest checks the dig wiring of a list of modules without starting a node.
package sdktest

import (
	"context"
	"time"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
)

// Option sets a value of the configuration DryRunWiring hands the SDK.
type Option func(*configService)

// WithBool makes the configuration return value for key.
func WithBool(key string, value bool) Option {
	return func(c *configService) { c.bools[key] = value }
}

// WithString makes the configuration return value for key.
func WithString(key, value string) Option {
	return func(c *configService) { c.strings[key] = value }
}

// DryRunWiring installs and starts the SDK of mods, composed as sdk.Compose composes them, the
// first at the bottom, in a dig container in dry-run mode, so dig checks that every
// constructor's dependencies can be satisfied, without calling the constructors. It reports
// missing dependencies, duplicate provisions and cycles. List the view module first, as a
// node does. The SDK sees a configuration that is empty apart from the values opts set.
func DryRunWiring(mods []driver.Module, opts ...Option) error {
	config := &configService{strings: map[string]string{}, bools: map[string]bool{}}
	for _, opt := range opts {
		opt(config)
	}
	provider := viewservice.NewServiceProvider()
	if err := provider.RegisterService(config); err != nil {
		return err
	}
	s := sdk.NewBase(dig.New(dig.DryRun(true)), provider)
	for _, m := range mods {
		s = sdk.Wrap(s, m)
	}
	ctx := context.Background()
	if err := s.Install(ctx); err != nil {
		return err
	}
	return s.Start(ctx)
}

type configService struct {
	strings map[string]string
	bools   map[string]bool
}

func (c *configService) GetString(key string) string            { return c.strings[key] }
func (*configService) GetInt(string) int                        { return 0 }
func (*configService) GetDuration(string) time.Duration         { return 0 }
func (c *configService) GetBool(key string) bool                { return c.bools[key] }
func (*configService) GetStringSlice(string) []string           { return nil }
func (*configService) IsSet(string) bool                        { return false }
func (*configService) UnmarshalKey(string, any) error           { return nil }
func (*configService) ConfigFileUsed() string                   { return "" }
func (*configService) GetPath(string) string                    { return "" }
func (*configService) TranslatePath(string) string              { return "" }
func (*configService) RawSubtree(string) (map[string]any, bool) { return nil, false }
func (*configService) RawSubtrees(string) []map[string]any      { return nil }
