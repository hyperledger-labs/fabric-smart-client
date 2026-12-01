/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package ccviews

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

// TestFactoriesRejectInvalidInput checks that a factory reports input it
// cannot decode as an error.
func TestFactoriesRejectInvalidInput(t *testing.T) {
	t.Parallel()
	for name, f := range map[string]interface {
		NewView(in []byte) (view.View, error)
	}{
		"CreateAsset":                &CreateAssetViewFactory{},
		"ReadAsset":                  &ReadAssetViewFactory{},
		"ReadAssetPrivateProperties": &ReadAssetPrivatePropertiesViewFactory{},
		"ChangePublicDescription":    &ChangePublicDescriptionViewFactory{},
		"AgreeToSell":                &AgreeToSellViewFactory{},
		"AgreeToBuy":                 &AgreeToBuyViewFactory{},
		"Transfer":                   &TransferViewFactory{},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := f.NewView([]byte("{"))
			require.Error(t, err)
		})
	}
}
