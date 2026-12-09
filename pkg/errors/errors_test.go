/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package errors

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWrapfSimpleNesting(t *testing.T) {
	t.Parallel()
	nestedErr := New("nested err")
	err := Wrapf(nestedErr, "some error")
	require.True(t, Is(err, nestedErr))
}

func TestWrapfDoubleNesting(t *testing.T) {
	t.Parallel()
	nestedErr := Errorf("nested err")
	err := Wrapf(Wrapf(nestedErr, "some error"), "other error")
	require.True(t, Is(err, nestedErr))
}

func TestNew(t *testing.T) {
	t.Parallel()
	err := New("test error")
	require.Error(t, err)
	require.Equal(t, "test error", err.Error())
}

func TestErrorf(t *testing.T) {
	t.Parallel()
	err := Errorf("error %d", 42)
	require.Error(t, err)
	require.Contains(t, err.Error(), "error 42")
}

func TestWrap(t *testing.T) {
	t.Parallel()
	inner := New("inner")
	wrapped := Wrap(inner, "outer")
	require.True(t, Is(wrapped, inner))
}

func TestWithMessage(t *testing.T) {
	t.Parallel()
	inner := New("inner")
	annotated := WithMessage(inner, "some message")
	require.True(t, Is(annotated, inner))
}

func TestWithMessagef(t *testing.T) {
	t.Parallel()
	inner := New("inner")
	annotated := WithMessagef(inner, "message %d", 1)
	require.True(t, Is(annotated, inner))
}

func TestCause(t *testing.T) {
	t.Parallel()
	inner := New("inner")
	wrapped := Wrapf(inner, "outer")
	cause := Cause(wrapped)
	require.Error(t, cause)
}

func TestIs(t *testing.T) {
	t.Parallel()
	inner := New("inner")
	wrapped := Wrapf(inner, "outer")
	require.True(t, Is(wrapped, inner))
}

func TestIs_Nil(t *testing.T) {
	t.Parallel()
	require.False(t, Is(New("err"), nil))
}

func TestJoin(t *testing.T) {
	t.Parallel()
	e1 := New("error 1")
	e2 := New("error 2")
	joined := Join(e1, e2)
	require.Error(t, joined)
	require.True(t, Is(joined, e1))
	require.True(t, Is(joined, e2))
}

func TestJoin_NilErrors(t *testing.T) {
	t.Parallel()
	result := Join(nil, nil)
	require.NoError(t, result)
}

type typedErr struct{ msg string }

func (e *typedErr) Error() string { return e.msg }

func TestIsDoesNotMatchBySameText(t *testing.T) {
	t.Parallel()
	a, b := New("not found"), New("not found")
	require.False(t, Is(a, b))
	require.False(t, Is(Wrapf(a, "lookup"), b))
	require.True(t, Is(Wrapf(a, "lookup"), a))
}

func TestIsAndAsSeeThroughWrappers(t *testing.T) {
	t.Parallel()
	inner := &typedErr{msg: "inner"}
	for name, err := range map[string]error{
		"Wrapf":        Wrapf(inner, "outer %d", 1),
		"Wrap":         Wrap(inner, "outer"),
		"WithMessagef": WithMessagef(inner, "outer %d", 1),
		"WithMessage":  WithMessage(inner, "outer"),
		"Join":         Join(New("other"), inner),
	} {
		require.True(t, Is(err, inner), name)
		var target *typedErr
		require.True(t, As(err, &target), name)
		require.Same(t, inner, target, name)
	}
}

func TestAsNoMatch(t *testing.T) {
	t.Parallel()
	var target *typedErr
	require.False(t, As(Wrap(New("plain"), "outer"), &target))
	require.False(t, As(nil, &target))
}

func TestIsNilSource(t *testing.T) {
	t.Parallel()
	require.False(t, Is(nil, New("err")))
}
