/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import "github.com/hyperledger-labs/fabric-smart-client/platform/view"

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/view/mock/registry.go -fake-name ServiceRegistry . Registry

// Registry is a view.ServiceProvider that services can also be registered with.
//
// Implemented by FSC only; methods may be added in minor releases.
type Registry interface {
	view.ServiceProvider
	// RegisterService adds service to the registry. GetService returns the first registered
	// service that matches the requested type.
	RegisterService(service any) error
}
