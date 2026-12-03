/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package middleware

import (
	"net/http"
	"slices"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
)

var logger = logging.MustGetLogger()

//go:generate counterfeiter -header ../../../../../../scripts/mock-header.txt -o fakes/http_handler.go -fake-name HTTPHandler net/http.Handler

type Middleware func(http.Handler) http.Handler

// A Chain is a middleware chain use for http request processing.
type Chain struct {
	mw []Middleware
}

// NewChain creates a new Middleware chain. The chain will call the Middleware
// in the order provided.
func NewChain(middlewares ...Middleware) Chain {
	return Chain{
		mw: append([]Middleware{}, middlewares...),
	}
}

// Handler returns an http.Handler for this chain.
func (c Chain) Handler(h http.Handler) http.Handler {
	if h == nil {
		h = http.DefaultServeMux
	}

	for _, v := range slices.Backward(c.mw) {
		h = v(h)
	}
	return h
}
