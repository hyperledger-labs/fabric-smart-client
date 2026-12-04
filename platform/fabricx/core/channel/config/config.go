/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package config

import (
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
)

//go:generate counterfeiter -header ../../../../../scripts/mock-header.txt -o mock/config_service.go -fake-name ConfigService github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver.ConfigService

const (
	configMonitorKey = "configMonitor"

	// Default configuration values
	defaultPollInterval      = 1 * time.Minute
	defaultMaxRetries        = 5
	defaultInitialRetryDelay = 1 * time.Second
	defaultMaxRetryDelay     = 5 * time.Minute
)

// Config holds the configuration parameters for the ChannelConfigMonitor service
type Config struct {
	// PollInterval is the duration between configuration checks
	PollInterval time.Duration

	// MaxRetries is the maximum number of retry attempts for failed operations
	MaxRetries int

	// InitialRetryDelay is the initial delay before the first retry
	InitialRetryDelay time.Duration

	// MaxRetryDelay is the maximum delay between retries
	MaxRetryDelay time.Duration
}

// NewConfig creates a new Config instance by reading from the provided ConfigService.
// It applies default values for any missing configuration parameters.
// The configService is assumed to be already rooted at the proper configuration location.
func NewConfig(configService driver.ConfigService) (*Config, error) {
	c := &Config{
		PollInterval:      defaultPollInterval,
		MaxRetries:        defaultMaxRetries,
		InitialRetryDelay: defaultInitialRetryDelay,
		MaxRetryDelay:     defaultMaxRetryDelay,
	}

	// Read poll interval if configured
	pollIntervalKey := config.Join(configMonitorKey, "pollInterval")
	if configService.IsSet(pollIntervalKey) {
		c.PollInterval = configService.GetDuration(pollIntervalKey)
	}

	// Read max retries if configured
	maxRetriesKey := config.Join(configMonitorKey, "maxRetries")
	if configService.IsSet(maxRetriesKey) {
		c.MaxRetries = configService.GetInt(maxRetriesKey)
	}

	// Read initial retry delay if configured
	initialRetryDelayKey := config.Join(configMonitorKey, "initialRetryDelay")
	if configService.IsSet(initialRetryDelayKey) {
		c.InitialRetryDelay = configService.GetDuration(initialRetryDelayKey)
	}

	// Read max retry delay if configured
	maxRetryDelayKey := config.Join(configMonitorKey, "maxRetryDelay")
	if configService.IsSet(maxRetryDelayKey) {
		c.MaxRetryDelay = configService.GetDuration(maxRetryDelayKey)
	}

	// Validate configuration
	if err := c.Validate(); err != nil {
		return nil, errors.WithMessage(err, "invalid channel configuration monitor")
	}

	return c, nil
}

// Validate checks that the configuration values are valid
func (c *Config) Validate() error {
	if c.PollInterval <= 0 {
		return errors.Errorf("pollInterval must be positive, got [%v]", c.PollInterval)
	}

	if c.MaxRetries < 0 {
		return errors.Errorf("maxRetries must be non-negative, got %d", c.MaxRetries)
	}

	if c.InitialRetryDelay <= 0 {
		return errors.Errorf("initialRetryDelay must be positive, got [%v]", c.InitialRetryDelay)
	}

	if c.MaxRetryDelay <= 0 {
		return errors.Errorf("maxRetryDelay must be positive, got [%v]", c.MaxRetryDelay)
	}

	if c.InitialRetryDelay > c.MaxRetryDelay {
		return errors.Errorf("initialRetryDelay [%v] must not exceed maxRetryDelay [%v]",
			c.InitialRetryDelay, c.MaxRetryDelay)
	}

	return nil
}
