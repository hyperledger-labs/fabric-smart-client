/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault_test

import (
	"os"
	"testing"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/storage/vault/vaulttest"
)

func TestMain(m *testing.M) { os.Exit(vaulttest.RunTests(m)) }
