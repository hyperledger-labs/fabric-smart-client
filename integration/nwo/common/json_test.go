/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package common

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestJSONUnmarshalAs(t *testing.T) {
	t.Parallel()
	require.Equal(t, "OK", JSONUnmarshalAs[string](JSONMarshall("OK")))
	require.Equal(t, 42, JSONUnmarshalAs[int](string(JSONMarshall(42))))
	require.Panics(t, func() { JSONUnmarshalAs[int](42) })
}
