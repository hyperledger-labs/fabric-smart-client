/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package scv2

import (
	"cmp"
	"path"
	"sort"
)

// DefaultCommitterImage is the image nwo runs for the committer and orderer containers
// unless WithCommitterImage sets another one.
const DefaultCommitterImage = "ghcr.io/chaguar/committer-test-node:1.0.8"

// DefaultArmaImage is the image nwo runs for the Arma orderer's container unless
// WithArmaImage sets another one. The orderer and the committer are released apart,
// so the pin follows the common version rather than the release number: this orderer
// is built against the same fabric-x-common as DefaultCommitterImage and the configtx
// tools, which is what lets the three read one another's config block.
const DefaultArmaImage = "ghcr.io/chaguar/orderer-test-node:1.0.12"

type containerConfig struct {
	ChannelName           string
	SidecarMSPDir         string
	SidecarMSPID          string
	SidecarServerEndpoint string
	QueryServerEndpoint   string
	OrdererServerEndpoint string
	TLSEnabled            bool
	CertsBundle           string
	SidecarTLSDir         string
	OrdererTLSDir         string
	// OrdererYAML is the value of SC_ORDERER_YAML, see ordererYAML; empty leaves it unset.
	OrdererYAML     string
	Image           string
	EnvVarOverrides map[string]string
}

func containerImage(cfg containerConfig) string {
	return cmp.Or(cfg.Image, DefaultCommitterImage)
}

// containerCmd returns the command that runs the image's run script for the
// given operations, such as "db", "orderer", and "committer".
func containerCmd(cfg containerConfig, ops ...string) []string {
	cmd := append([]string{"run"}, ops...)

	if !cfg.TLSEnabled {
		cmd = append(cmd, "--insecure")
	}

	return cmd
}

// containerGenesisBlockPath is where the containers find the config block of the channel.
const containerGenesisBlockPath = "/root/artifacts/config-block.pb.bin"

// ordererLogFormat is the log line format of the mock orderer.
const ordererLogFormat = "%{color}%{time:2006-01-02 15:04:05.000 MST} [%{module}] %{shortfunc} -> %{level:.4s}%{color:reset} %{message}"

func containerEnvVars(cfg containerConfig) []string {
	env := map[string]string{
		"SC_SIDECAR_LOGGING_LOGSPEC":               "info:grpc=error",
		"SC_SIDECAR_ORDERER_CHANNEL_ID":            cfg.ChannelName,
		"SC_SIDECAR_ORDERER_SIGNED_ENVELOPES":      "true",
		"SC_SIDECAR_ORDERER_IDENTITY_MSP_ID":       cfg.SidecarMSPID,
		"SC_SIDECAR_ORDERER_IDENTITY_MSP_DIR":      cfg.SidecarMSPDir,
		"SC_SIDECAR_SERVER_ENDPOINT":               cfg.SidecarServerEndpoint,
		"SC_SIDECAR_SERVER_MAX_CONCURRENT_STREAMS": "0",
		"SC_QUERY_SERVER_ENDPOINT":                 cfg.QueryServerEndpoint,
		"SC_QUERY_SERVER_MAX_CONCURRENT_STREAMS":   "0",
		"SC_QUERY_LOGGING_LOGSPEC":                 "info:grpc=error",
		"SC_COORDINATOR_LOGGING_LOGSPEC":           "info:grpc=error",
		"SC_ORDERER_LOGGING_LOGSPEC":               "info:grpc=error",
		"SC_ORDERER_LOGGING_FORMAT":                ordererLogFormat,
		"SC_ORDERER_BLOCK_SIZE":                    "1",
		"SC_ORDERER_BLOCK_TIMEOUT":                 "30s",
		// How many blocks the mock orderer keeps for delivery. It is large so that a committer
		// that is down while another keeps consuming still finds its blocks when it restarts:
		// the mock orderer drops the oldest blocks once it holds that many.
		"SC_ORDERER_OUT_BLOCK_CAPACITY": "100000",
		"SC_ORDERER_SEND_GENESIS_BLOCK": "true",
		"SC_ORDERER_GENESIS_BLOCK_PATH": containerGenesisBlockPath,
		"SC_ORDERER_SERVER_ENDPOINT":    cfg.OrdererServerEndpoint,
		"SC_VC_LOGGING_LOGSPEC":         "info:grpc=error",
		"SC_VERIFIER_LOGGING_LOGSPEC":   "info:grpc=error",
	}
	if cfg.TLSEnabled {
		addTLSEnvGroup(env, "SC_SIDECAR_SERVER", cfg.SidecarTLSDir, cfg.CertsBundle)
		addTLSEnvGroup(env, "SC_SIDECAR_ORDERER", cfg.SidecarTLSDir, cfg.CertsBundle)
		addTLSEnvGroup(env, "SC_QUERY_SERVER", cfg.SidecarTLSDir, cfg.CertsBundle)
		addTLSEnvGroup(env, "SC_ORDERER_SERVER", cfg.OrdererTLSDir, cfg.CertsBundle)
	}
	if cfg.OrdererYAML != "" {
		env["SC_ORDERER_YAML"] = cfg.OrdererYAML
	}

	// Apply overrides: empty string removes the default; non-empty overrides or adds.
	for k, v := range cfg.EnvVarOverrides {
		if v == "" {
			delete(env, k)
		} else {
			env[k] = v
		}
	}

	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	result := make([]string, 0, len(env))
	for _, k := range keys {
		result = append(result, k+"="+env[k])
	}
	return result
}

func addTLSEnvGroup(env map[string]string, prefix, certDir, caBundle string) {
	env[prefix+"_TLS_MODE"] = "mtls"
	env[prefix+"_TLS_CERT_PATH"] = path.Join(certDir, "server.crt")
	env[prefix+"_TLS_KEY_PATH"] = path.Join(certDir, "server.key")
	env[prefix+"_TLS_CA_CERT_PATHS"] = caBundle
}
