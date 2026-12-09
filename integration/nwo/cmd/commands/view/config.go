/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package view

import (
	"os"
	"slices"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

// SignerConfig defines the configuration of a signer.
type SignerConfig struct {
	MSPID        string
	IdentityPath string
	KeyPath      string
}

// TLSConfig defines the configuration of a TLS client.
type TLSConfig struct {
	CertPath       string
	KeyPath        string
	PeerCACertPath string
	Timeout        time.Duration
}

// Config aggregates configuration of TLS and signing.
type Config struct {
	Version      int
	Address      string
	TLSConfig    TLSConfig
	SignerConfig SignerConfig
}

// ConfigFromFile loads the given file and converts it to a Config.
func ConfigFromFile(file string) (Config, error) {
	configData, err := os.ReadFile(file)
	if err != nil {
		return Config{}, errors.Wrapf(err, "failed to read [%s]", file)
	}
	config := Config{}

	if err := yaml.Unmarshal(configData, &config); err != nil {
		return Config{}, errors.Errorf("error unmarshalling YAML file %s: %s", file, err)
	}

	return config, validateConfig(config)
}

// ToFile writes the config into a file.
func (c Config) ToFile(file string) error {
	if err := validateConfig(c); err != nil {
		return errors.Wrap(err, "config isn't valid")
	}
	b, _ := yaml.Marshal(c)
	if err := os.WriteFile(file, b, 0o600); err != nil {
		return errors.Errorf("failed writing file %s: %v", file, err)
	}
	return nil
}

func validateConfig(conf Config) error {
	nonEmptyStrings := []string{
		conf.SignerConfig.IdentityPath,
		conf.SignerConfig.KeyPath,
	}

	if slices.Contains(nonEmptyStrings, "") {
		return errors.New("empty string that is mandatory")
	}
	return nil
}
