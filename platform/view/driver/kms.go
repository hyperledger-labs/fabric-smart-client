/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import "github.com/hyperledger-labs/fabric-smart-client/platform/view"

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o mock/kms_config_provider.go -fake-name KMSConfigProvider . KMSConfigProvider

// KMSConfigProvider is the configuration a KMSDriver reads.
type KMSConfigProvider interface {
	GetPath(s string) string
	GetStringSlice(key string) []string
	TranslatePath(path string) string
}

// KMSDriverName is the name fsc.identity.type selects a KMSDriver by.
type KMSDriverName string

// NamedKMSDriver is a KMSDriver with the name the view SDK selects it by, as the view SDK
// collects them in the kms-drivers dig group.
type NamedKMSDriver struct {
	Name   KMSDriverName
	Driver KMSDriver
}

// KMSDriver loads the node's default identity and its signer and verifier.
type KMSDriver interface {
	// Load returns the identity, signer and verifier the configuration points at.
	Load(configProvider KMSConfigProvider) (view.Identity, view.Signer, view.Verifier, error)
}
