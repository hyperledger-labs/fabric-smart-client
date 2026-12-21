/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package driver is the contract of a KMS driver: what loads the node's default identity, with
// its signer and verifier, for the identity service. The view SDK collects the drivers as
// [NamedDriver] values and uses the one fsc.identity.type names, "file" if unset.
//
// Code outside FSC may implement the interfaces of this package, so they never gain methods;
// a new capability comes as a new interface. An interface that FSC implements and applications
// only call says so in its doc, and may gain methods in a minor release.
package driver

import (
	"context"
	"crypto"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

//go:generate counterfeiter -header ../../../../../../scripts/mock-header.txt -o ../../../../../../internal/view/mock/kms_config.go -fake-name KMSConfig . Config

// Config is the configuration a Driver reads.
//
// Implemented by FSC only; methods may be added in minor releases.
type Config interface {
	// GetPath returns the path the key names, resolved relative to the configuration file.
	GetPath(key string) string
	// GetStringSlice returns the value of the key as a slice of strings.
	GetStringSlice(key string) []string
	// TranslatePath resolves path relative to the configuration file.
	TranslatePath(path string) string
}

// Identity is the node's default identity with its signer and verifier.
type Identity struct {
	// ID is the node's default identity.
	ID view.Identity
	// Signer signs as ID.
	Signer view.Signer
	// Verifier verifies the signatures of ID.
	Verifier view.Verifier
	// Key is the private key of the certificate in ID, for the transports that present that
	// certificate, such as the websocket host. Nil means the transports read the key from
	// fsc.identity.key.file; a driver whose key cannot be read from a file, such as a key in
	// an HSM, sets it.
	Key crypto.Signer
}

// Driver loads the node's default identity and its signer and verifier.
type Driver interface {
	// Load returns the identity, signer and verifier the configuration points at: a non-nil
	// Identity with all three set, or an error.
	Load(ctx context.Context, c Config) (*Identity, error)
}

// Name is the name fsc.identity.type selects a Driver by.
type Name string

// NamedDriver is a Driver with the name the view SDK selects it by, as the view SDK collects
// them in the fsc-kms-drivers dig group.
type NamedDriver = vdriver.NamedDriver[Name, Driver]
