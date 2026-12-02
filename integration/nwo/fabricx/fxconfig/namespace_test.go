/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fxconfig

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// fxconfig namespace create and update read the channel config version from
// the query service, so both need its address.
func TestNamespaceCommonEnvSetsQueriesAddress(t *testing.T) {
	t.Parallel()

	c := NamespaceCommon{QueryConfig: QueryConfig{Address: "127.0.0.1:7001"}}
	for _, env := range [][]string{
		(&CreateNamespace{NamespaceCommon: c}).Env(),
		(&UpdateNamespace{NamespaceCommon: c}).Env(),
	} {
		assert.Contains(t, env, "FXCONFIG_QUERIES_ADDRESS=127.0.0.1:7001")
	}
}
