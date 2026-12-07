/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault

import (
	"os"
	"testing"

	fvault "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/storage/vault"
)

func TestMain(m *testing.M) { os.Exit(fvault.RunTests(m)) }
