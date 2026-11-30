/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package deadline_test

import (
	"context"
	"database/sql/driver"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/storage/deadline"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
)

func TestJoin(t *testing.T) {
	t.Parallel()
	expired, cancel := context.WithTimeout(t.Context(), 0)
	t.Cleanup(cancel)
	<-expired.Done()
	cancelled, cancelNow := context.WithCancel(t.Context())
	cancelNow()

	t.Run("nil error", func(t *testing.T) {
		t.Parallel()
		require.NoError(t, deadline.Join(expired, nil))
	})
	t.Run("live context keeps the error", func(t *testing.T) {
		t.Parallel()
		err := errors.Wrap(driver.ErrBadConn, "failed setting tx to busy")
		require.Equal(t, err, deadline.Join(t.Context(), err))
	})
	t.Run("expired context joins its error", func(t *testing.T) {
		t.Parallel()
		err := deadline.Join(expired, errors.Wrap(driver.ErrBadConn, "failed setting tx to busy"))
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.ErrorIs(t, err, driver.ErrBadConn)
	})
	t.Run("cancelled context joins its error", func(t *testing.T) {
		t.Parallel()
		require.ErrorIs(t, deadline.Join(cancelled, driver.ErrBadConn), context.Canceled)
	})
	t.Run("error already wrapping the context error is kept", func(t *testing.T) {
		t.Parallel()
		err := errors.Wrap(context.DeadlineExceeded, "failed writing state")
		assert.Equal(t, err, deadline.Join(expired, err))
	})
}
