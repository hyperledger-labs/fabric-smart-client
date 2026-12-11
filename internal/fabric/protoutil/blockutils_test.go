/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package protoutil

import (
	"testing"

	chaguarprotoutil "github.com/Chaguar/common/protoutil"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"github.com/stretchr/testify/require"
)

func TestBlockHeaderHashMatchesChaguar(t *testing.T) {
	t.Parallel()
	h := &cb.BlockHeader{Number: 42, PreviousHash: []byte("prev"), DataHash: []byte("data")}
	got, err := BlockHeaderHash(h)
	require.NoError(t, err)
	require.Equal(t, chaguarprotoutil.BlockHeaderHash(h), got)
}
