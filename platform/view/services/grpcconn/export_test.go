/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package grpcconn

// The package-only helpers the external tests use.
var (
	AddPemToCertPool                 = addPemToCertPool
	NewServerTransportCredentials    = newServerTransportCredentials
	NewTLSConfig                     = newTLSConfig
	ErrClientHandshakeNotImplemented = errClientHandshakeNotImplemented
	ErrOverrideHostnameNotSupported  = errOverrideHostnameNotSupported
	DefaultTLSCipherSuites           = defaultTLSCipherSuites
	NewServerFromListener            = newServerFromListener
)
