/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// TestIsolationLevelsMap checks the defined levels map to their sql equivalents and an
// undefined level is rejected.
func TestIsolationLevelsMap(t *testing.T) {
	t.Parallel()

	il, err := IsolationLevels.Map(driver.LevelDefault)
	require.NoError(t, err)
	assert.Equal(t, sql.LevelDefault, il)

	il, err = IsolationLevels.Map(driver.LevelSerializable)
	require.NoError(t, err)
	assert.Equal(t, sql.LevelSerializable, il)

	_, err = IsolationLevels.Map(driver.IsolationLevel(99))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "99", "the requested level is reported")
}
