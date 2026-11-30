/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package tui

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/examples/chat/views"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
)

func TestForgotten(t *testing.T) {
	t.Parallel()
	joined := []string{"general"}
	post := func(channel string) *views.Call { return &views.Call{Op: views.OpPost, Channel: channel, Text: "hi"} }
	wrapped := func(err error) error { return errors.Wrap(err, "failed running view") }

	require.True(t, forgotten(wrapped(views.ErrNotOnline), post("general"), joined))
	require.True(t, forgotten(wrapped(views.ErrNotMember), post("general"), joined))
	require.False(t, forgotten(wrapped(views.ErrNotMember), post("typo"), joined), "a channel never joined")
	require.False(t, forgotten(wrapped(views.ErrOrgOnly), post("general"), joined))
	require.False(t, forgotten(nil, post("general"), joined))
	require.False(t, forgotten(wrapped(views.ErrNotMember), &views.DM{To: "bob"}, joined))
}
