/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package common

import (
	"encoding/json"
	"fmt"

	"github.com/onsi/gomega"
)

func JSONMarshall(v any) []byte {
	raw, err := json.Marshal(v)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	return raw
}

func JSONUnmarshal(raw []byte, v any) any {
	err := json.Unmarshal(raw, v)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	return v
}

// JSONUnmarshalAs decodes v, JSON as a []byte or a string, into a T.
// It panics if v is of any other type.
func JSONUnmarshalAs[T any](v any) T {
	var raw []byte
	switch v := v.(type) {
	case []byte:
		raw = v
	case string:
		raw = []byte(v)
	default:
		panic(fmt.Sprintf("type not recognized [%T]", v))
	}
	var res T
	gomega.Expect(json.Unmarshal(raw, &res)).To(gomega.Succeed())
	return res
}

// JSONUnmarshalString is JSONUnmarshalAs[string].
func JSONUnmarshalString(v any) string { return JSONUnmarshalAs[string](v) }

// JSONUnmarshalInt is JSONUnmarshalAs[int].
func JSONUnmarshalInt(v any) int { return JSONUnmarshalAs[int](v) }
