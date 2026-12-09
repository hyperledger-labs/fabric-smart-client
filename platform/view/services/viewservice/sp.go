/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package viewservice

import (
	internalview "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/view"
)

// ServiceProvider is a driver.Provider that holds services registered with RegisterService. It
// is safe for concurrent use.
type ServiceProvider struct {
	sp *internalview.ServiceProvider
}

// NewServiceProvider returns an empty service provider.
func NewServiceProvider() *ServiceProvider {
	return &ServiceProvider{sp: internalview.NewServiceProvider()}
}

// GetService returns the first registered service assignable to the type of v, or to v when v
// is a reflect.Type, or an error wrapping view.ErrServiceNotFound if there is none.
func (sp *ServiceProvider) GetService(v any) (any, error) {
	return sp.sp.GetService(v)
}

// RegisterService registers a service in the service provider.
func (sp *ServiceProvider) RegisterService(service any) error {
	return sp.sp.RegisterService(service)
}

// String lists the registered services.
func (sp *ServiceProvider) String() string {
	return sp.sp.String()
}
