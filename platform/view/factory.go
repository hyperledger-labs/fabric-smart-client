/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package view

//go:generate counterfeiter -header ../../scripts/mock-header.txt -o ../../internal/view/mock/view_factory.go -fake-name ViewFactory . Factory

// Factory is used to create instances of the View interface.
type Factory interface {
	// NewView returns an instance of the View interface built using the passed argument.
	NewView(in []byte) (View, error)
}
