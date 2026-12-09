/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package kvs

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// fakeConfig sets fsc.kvs.cache.size to size if set is true.
type fakeConfig struct {
	set  bool
	size int
}

func (fakeConfig) UnmarshalKey(string, any) error { return nil }
func (c fakeConfig) IsSet(string) bool            { return c.set }
func (c fakeConfig) GetInt(string) int            { return c.size }

func TestCacheSizeFromConfig(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		config         fakeConfig
		expectedSize   int
		expectedErrMsg string
	}{
		{
			name:         "cache size not set - use default",
			config:       fakeConfig{},
			expectedSize: DefaultCacheSize,
		},
		{
			name:         "valid cache size",
			config:       fakeConfig{set: true, size: 200},
			expectedSize: 200,
		},
		{
			name:           "zero cache size - error",
			config:         fakeConfig{set: true, size: 0},
			expectedSize:   DefaultCacheSize,
			expectedErrMsg: "expect value >= 1, actual 0",
		},
		{
			name:           "negative cache size - error",
			config:         fakeConfig{set: true, size: -1},
			expectedSize:   DefaultCacheSize,
			expectedErrMsg: "expect value >= 1, actual -1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			size, err := cacheSizeFromConfig(tt.config)

			require.Equal(t, tt.expectedSize, size)
			if tt.expectedErrMsg != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), tt.expectedErrMsg)
			} else {
				require.NoError(t, err)
			}
		})
	}
}
