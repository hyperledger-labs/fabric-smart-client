/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package evm_test

import (
	"os"
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/examples/evmiou/nwo/evm"
)

// TestImagePins checks that every image the EVM example runs is one the Makefile pulls.
func TestImagePins(t *testing.T) {
	t.Parallel()

	makefile, err := os.ReadFile("../../../../Makefile")
	require.NoError(t, err)
	pins := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^([A-Z0-9_]+_VERSION) \?= (\S+)$`).FindAllStringSubmatch(string(makefile), -1) {
		pins[m[1]] = m[2]
	}
	require.NotEmpty(t, pins, "no NAME_VERSION ?= value lines in the Makefile")
	var pulled []string
	for _, m := range regexp.MustCompile(`(?m)^\tdocker pull (\S+)$`).FindAllStringSubmatch(string(makefile), -1) {
		pulled = append(pulled, regexp.MustCompile(`\$\(([A-Z0-9_]+)\)`).ReplaceAllStringFunc(m[1], func(v string) string {
			return pins[v[2:len(v)-1]]
		}))
	}

	images := map[string]string{
		"evm.DefaultBesuImage": evm.DefaultBesuImage,
	}
	for name, ref := range images {
		require.Contains(t, pulled, ref, "%s is not an image the Makefile pulls", name)
	}
}
