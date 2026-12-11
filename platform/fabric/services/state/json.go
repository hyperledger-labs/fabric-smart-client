/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import (
	"encoding/json"
)

// marshalState returns the bytes of a Serializable v, or its JSON otherwise.
func marshalState(v any) ([]byte, error) {
	s, ok := v.(Serializable)
	if ok {
		return s.Bytes()
	}
	return json.Marshal(v)
}

// unmarshalState sets a State v from data, or decodes data as JSON into v otherwise.
func unmarshalState(data []byte, v any) error {
	s, ok := v.(State)
	if ok {
		return s.SetFromBytes(data)
	}
	return json.Unmarshal(data, v)
}
