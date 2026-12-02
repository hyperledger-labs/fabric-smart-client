/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fxconfig

import (
	"fmt"
	"os"
	"path"
	"strconv"
	"strings"

	"github.com/onsi/gomega"
)

const (
	FabricBinsPathEnvKey = "FAB_BINS"
	fxconfigCMD          = "fxconfig"

	// BinSubdir is the subdirectory of $FAB_BINS holding the fabric-x tools.
	// They are kept apart from the fabric ones because the two toolchains ship
	// binaries of the same name (configtxgen), and a shared directory means
	// whichever was installed last wins. Keep in sync with FABRIC_X_BINS in the
	// Makefile.
	BinSubdir = "fabric-x"
)

type OrdererConfig struct {
	Address string
}

type NotificationsConfig struct {
	Address string
}

type QueryConfig struct {
	Address string
}

type MSPConfig struct {
	ConfigPath string
	LocalMspID string
}

type TLSConfig struct {
	Enabled        bool
	RootCerts      []string
	ClientKeyPath  string
	ClientCertPath string
}

type NamespaceCommon struct {
	Name    string
	Channel string

	// Policy is the raw fxconfig policy string, for example:
	//   "AND('Org1MSP.member','Org2MSP.member')"
	// or
	//   "threshold:/path/to/policy.pem"
	Policy string

	MSPConfig           MSPConfig
	OrdererConfig       OrdererConfig
	NotificationsConfig NotificationsConfig
	// QueryConfig is the query service fxconfig reads the channel config
	// version from.
	QueryConfig QueryConfig
	TLSConfig   TLSConfig
}

type CreateNamespace struct {
	NamespaceCommon
}

func (n *CreateNamespace) Args() []string {
	return []string{
		"namespace", "create", n.Name,
		"--policy=" + n.Policy,
		"--endorse",
		"--submit",
		"--wait",
	}
}

func (n *NamespaceCommon) Env() []string {
	// msp
	env := []string{
		"FXCONFIG_MSP_LOCALMSPID=" + n.MSPConfig.LocalMspID,
		"FXCONFIG_MSP_CONFIGPATH=" + n.MSPConfig.ConfigPath,
		"FXCONFIG_ORDERER_CHANNEL=" + n.Channel,
		"FXCONFIG_ORDERER_ADDRESS=" + n.OrdererConfig.Address,
		"FXCONFIG_NOTIFICATIONS_ADDRESS=" + n.NotificationsConfig.Address,
		"FXCONFIG_QUERIES_ADDRESS=" + n.QueryConfig.Address,
	}

	// TLS
	if n.TLSConfig.Enabled {
		rootCerts := strings.Join(n.TLSConfig.RootCerts, ",")
		env = append(env,
			"FXCONFIG_TLS_ENABLED=true",
			"FXCONFIG_TLS_CLIENTKEY="+n.TLSConfig.ClientKeyPath,
			"FXCONFIG_TLS_CLIENTCERT="+n.TLSConfig.ClientCertPath,
			"FXCONFIG_TLS_ROOTCERTS="+rootCerts,
		)
	}

	return env
}

func (*CreateNamespace) SessionName() string {
	return fmt.Sprintf("%s-createnamespace", fxconfigCMD)
}

type UpdateNamespace struct {
	NamespaceCommon

	Version int
}

func (n *UpdateNamespace) Args() []string {
	return []string{
		"namespace", "update", n.Name,
		"--version", strconv.Itoa(n.Version),
		"--policy=" + n.Policy,
		"--endorse",
		"--submit",
		"--wait",
	}
}

func (*UpdateNamespace) SessionName() string {
	return fmt.Sprintf("%s-updatenamespace", fxconfigCMD)
}

type ListNamespaces struct {
	QueryConfig QueryConfig
	TLSConfig   TLSConfig
}

func (*ListNamespaces) Args() []string {
	return []string{"namespace", "list"}
}

func (n *ListNamespaces) Env() []string {
	env := []string{"FXCONFIG_QUERIES_ADDRESS=" + n.QueryConfig.Address}
	if n.TLSConfig.Enabled {
		rootCerts := strings.Join(n.TLSConfig.RootCerts, ",")
		env = append(env,
			"FXCONFIG_TLS_ENABLED=true",
			"FXCONFIG_TLS_CLIENTKEY="+n.TLSConfig.ClientKeyPath,
			"FXCONFIG_TLS_CLIENTCERT="+n.TLSConfig.ClientCertPath,
			"FXCONFIG_TLS_ROOTCERTS="+rootCerts,
		)
	}

	return env
}

func (*ListNamespaces) SessionName() string {
	return fmt.Sprintf("%s-listnamespaces", fxconfigCMD)
}

// CMDPath returns the full path of fxconfig at path specified via FabricBinsPathEnvKey.
func CMDPath() string {
	cmdPath := findCmdAtEnv(fxconfigCMD)
	gomega.Expect(cmdPath).NotTo(gomega.Equal(""), "could not find %s in %s directory %s", fxconfigCMD, FabricBinsPathEnvKey, path.Join(os.Getenv(FabricBinsPathEnvKey), BinSubdir))
	return cmdPath
}

func pathExists(path string) bool {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return false
	}
	return true
}

// findCmdAtEnv tries to find cmd in the BinSubdir of the path specified via FabricBinsPathEnvKey
// Returns the full path of cmd if exists; otherwise an empty string
// Example:
//
//	export FAB_BINS=/tmp/fabric/bin/
//	findCmdAtEnv("fxconfig") will return "/tmp/fabric/bin/fabric-x/fxconfig" if exists
func findCmdAtEnv(cmd string) string {
	cmdPath := path.Join(os.Getenv(FabricBinsPathEnvKey), BinSubdir, cmd)
	if !pathExists(cmdPath) {
		// cmd does not exist in folder provided via FabricBinsPathEnvKey
		return ""
	}

	return cmdPath
}
