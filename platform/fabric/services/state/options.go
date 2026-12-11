/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

// serviceOptions defines the options for the state service.
type serviceOptions struct {
	// Network is the name of the network to use
	Network string
	// Channel is the name of the channel to use
	Channel string
	// Identity is the name of the identity to use
	Identity string
}

// compileServiceOptions compiles the service options.
func compileServiceOptions(opts ...ServiceOption) (*serviceOptions, error) {
	txOptions := &serviceOptions{}
	for _, opt := range opts {
		if err := opt(txOptions); err != nil {
			return nil, err
		}
	}
	return txOptions, nil
}

// ServiceOption models an option
type ServiceOption func(*serviceOptions) error

// WithNetwork is a ServiceOption to set the network
func WithNetwork(network string) ServiceOption {
	return func(o *serviceOptions) error {
		o.Network = network
		return nil
	}
}

// WithChannel is a ServiceOption to set the channel
func WithChannel(channel string) ServiceOption {
	return func(o *serviceOptions) error {
		o.Channel = channel
		return nil
	}
}

// WithIdentity is a ServiceOption to set the identity
func WithIdentity(identity string) ServiceOption {
	return func(o *serviceOptions) error {
		o.Identity = identity
		return nil
	}
}
