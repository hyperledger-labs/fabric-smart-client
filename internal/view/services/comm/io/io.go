/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package io

import (
	"io"
)

// NewVarintProtoReader creates a reader that uses:
// - varint delimiting
// - protobuf message serialization
func NewVarintProtoReader(reader io.Reader, capacity, maxMessageSize int) ProtoReaderCloser {
	return newProtoReader(newVarintReader(reader, capacity, maxMessageSize))
}

// NewVarintProtoWriter creates a writer that uses:
// - varint delimiting
// - protobuf message serialization
func NewVarintProtoWriter(writer io.Writer, maxSendMsgSize int) ProtoWriterCloser {
	return newProtoWriter(newVarintWriter(writer), maxSendMsgSize)
}
