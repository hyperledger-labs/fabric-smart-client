/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package io

import (
	"io"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm/io/streamio"
)

type MsgConn interface {
	io.Writer
	streamio.MsgReader
	Flush() error
}
