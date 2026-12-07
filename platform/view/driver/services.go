/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o mock/provider.go -fake-name ServiceProvider . Provider

// Provider returns the services registered with a node.
type Provider interface {
	// GetService returns a service assignable to the type of v, or to v itself when v is a
	// reflect.Type, such as reflect.TypeFor[MyService](). It returns an error when no registered
	// service matches.
	GetService(v any) (any, error)
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o mock/registry.go -fake-name ServiceRegistry . Registry

// Registry is a Provider that services can also be registered with.
type Registry interface {
	Provider
	// RegisterService adds service to the registry. GetService returns the first registered
	// service that matches the requested type.
	RegisterService(service any) error
}
