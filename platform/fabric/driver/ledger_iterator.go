/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import "github.com/hyperledger-labs/fabric-smart-client/pkg/utils/collections/maps"

type ValidationCodeProvider interface {
	ToInt32(ValidationCode) TxStatusCode
	FromInt32(TxStatusCode) ValidationCode
}

func NewValidationCodeProvider(m map[ValidationCode]TxStatusCode) ValidationCodeProvider {
	return &validationCodeProvider{a: m, b: maps.Inverse(m)}
}

type validationCodeProvider struct {
	a map[ValidationCode]TxStatusCode
	b map[TxStatusCode]ValidationCode
}

func (p *validationCodeProvider) ToInt32(code ValidationCode) TxStatusCode   { return p.a[code] }
func (p *validationCodeProvider) FromInt32(code TxStatusCode) ValidationCode { return p.b[code] }
