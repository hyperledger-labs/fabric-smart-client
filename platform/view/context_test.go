/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package view

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
)

func TestCompileRunViewOptions(t *testing.T) {
	t.Parallel()
	callFn := func(Context) (any, error) { return "ok", nil }
	resetInitiator := func(o *RunViewOptions) error {
		o.AsInitiator = false
		return nil
	}

	tests := []struct {
		name        string
		opts        []RunViewOption
		check       func(t *testing.T, opts *RunViewOptions)
		expectedErr string
	}{
		{
			name: "No_Options_Returns_Zero_Value",
			opts: nil,
			check: func(t *testing.T, opts *RunViewOptions) {
				t.Helper()
				require.NotNil(t, opts)
				require.Nil(t, opts.Session)
				require.False(t, opts.AsInitiator)
				require.Nil(t, opts.Call)
				require.False(t, opts.SameContext)
			},
		},
		{
			name: "AsInitiator_Sets_Flag",
			opts: []RunViewOption{AsInitiator()},
			check: func(t *testing.T, opts *RunViewOptions) {
				t.Helper()
				require.True(t, opts.AsInitiator)
			},
		},
		{
			name: "AsResponder_Sets_Session",
			opts: []RunViewOption{AsResponder(nil)},
			check: func(t *testing.T, opts *RunViewOptions) {
				t.Helper()
				require.Nil(t, opts.Session)
			},
		},
		{
			name: "WithViewCall_Sets_Call_Function",
			opts: []RunViewOption{WithViewCall(callFn)},
			check: func(t *testing.T, opts *RunViewOptions) {
				t.Helper()
				require.NotNil(t, opts.Call)
				result, err := opts.Call(nil)
				require.NoError(t, err)
				require.Equal(t, "ok", result)
			},
		},
		{
			name: "WithSameContext_Sets_Flag",
			opts: []RunViewOption{WithSameContext()},
			check: func(t *testing.T, opts *RunViewOptions) {
				t.Helper()
				require.True(t, opts.SameContext)
			},
		},
		{
			name: "Multiple_Options_All_Applied_In_Order",
			opts: []RunViewOption{AsInitiator(), WithViewCall(callFn), WithSameContext()},
			check: func(t *testing.T, opts *RunViewOptions) {
				t.Helper()
				require.True(t, opts.AsInitiator)
				require.NotNil(t, opts.Call)
				require.True(t, opts.SameContext)
			},
		},
		{
			name: "Later_Option_Overrides_Earlier",
			opts: []RunViewOption{AsInitiator(), resetInitiator},
			check: func(t *testing.T, opts *RunViewOptions) {
				t.Helper()
				require.False(t, opts.AsInitiator)
			},
		},
		{
			name:        "Stops_On_First_Error",
			opts:        []RunViewOption{WithSameContext(), func(_ *RunViewOptions) error { return errors.New("option failed") }, AsInitiator()},
			expectedErr: "option failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			opts, err := CompileRunViewOptions(tt.opts...)

			if tt.expectedErr != "" {
				require.EqualError(t, err, tt.expectedErr)
				require.Nil(t, opts)
				return
			}

			require.NoError(t, err)
			if tt.check != nil {
				tt.check(t, opts)
			}
		})
	}
}
