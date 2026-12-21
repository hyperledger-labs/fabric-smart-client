/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Copied from Panurus integration/nwo/token/evm/besu.go at f144b2b7f044dd0e6aa745b08cbc6569975bbb02, modified.

package evm

import (
	"archive/tar"
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/moby/moby/api/types/container"
	dcli "github.com/moby/moby/client"

	"github.com/hyperledger-labs/fabric-smart-client/examples/evmiou/evm/client"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/common/docker"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
)

var logger = logging.MustGetLogger()

// DefaultBesuImage is the image StartBesu boots.
const DefaultBesuImage = "docker.io/hyperledger/besu:26.11.3"

// DefaultChainID is the chain ID of the development chain StartBesu boots.
const DefaultChainID int64 = 1337

// The development chain is a single-validator QBFT network that produces a block every second.
// Its genesis, with chain ID DefaultChainID, pre-funds the account of DevFundedKey with 200 ether
// and names the validator whose key besuValidatorKey holds. Both were made with
//
//	besu operator generate-blockchain-config --config-file=<config> --to=<dir>
//
// from a config with that chain ID, the alloc, London to Cancun at genesis and a QBFT block
// period of one second. A new genesis needs a new validator key: the genesis names the validator.
var (
	//go:embed besu/genesis.json
	besuGenesis []byte
	//go:embed besu/validator.key
	besuValidatorKey []byte
)

// besuConfigDir is the directory of the container that holds the genesis and the validator key,
// besuConfigName under besuConfigParent.
const (
	besuConfigParent = "/opt"
	besuConfigName   = "besu-dev"
	besuConfigDir    = besuConfigParent + "/" + besuConfigName
)

// besuReadyTimeout bounds how long StartBesu waits for the node to answer eth_chainId.
const besuReadyTimeout = 2 * time.Minute

// BesuConfig describes the Besu node of the development chain to boot.
type BesuConfig struct {
	// Name is the container name.
	Name string
	// Port is the host port the JSON-RPC endpoint is published on; Besu listens on it too, so no
	// host/container port translation is needed.
	Port uint16
}

// Besu is a running Besu node of the development chain.
type Besu struct {
	containerID string
	endpoint    string
}

// Endpoint returns the node's JSON-RPC URL as reachable from the host.
func (b *Besu) Endpoint() string { return b.endpoint }

// StartBesu boots a Besu node on the development chain (a block every second, the account of
// DevFundedKey pre-funded) and waits until it answers eth_chainId.
func StartBesu(ctx context.Context, cfg BesuConfig) (*Besu, error) {
	if cfg.Port == 0 {
		return nil, errors.New("evm nwo: no host port assigned for besu")
	}
	image := DefaultBesuImage

	d, err := docker.GetInstance()
	if err != nil {
		return nil, errors.Wrap(err, "evm nwo: docker is not available")
	}
	if err := d.CheckImagesExist(image); err != nil { //nolint:contextcheck // CheckImagesExist takes no context; shared docker helper, every caller is in the same position
		return nil, errors.Wrapf(err, "evm nwo: the besu image [%s] is missing; pull it first", image)
	}

	config, err := besuConfigArchive()
	if err != nil {
		return nil, err
	}

	resp, err := d.Client.ContainerCreate(ctx, dcli.ContainerCreateOptions{
		Name: cfg.Name,
		Config: &container.Config{
			Image:        image,
			Tty:          true,
			AttachStdout: true,
			AttachStderr: true,
			ExposedPorts: docker.PortSet(int(cfg.Port)),
			Cmd:          besuArgs(cfg.Port),
		},
		HostConfig: &container.HostConfig{
			PortBindings: docker.PortBindings(int(cfg.Port)),
		},
	})
	if err != nil {
		return nil, errors.Wrap(err, "evm nwo: failed to create the besu container")
	}

	if _, err := d.Client.CopyToContainer(ctx, resp.ID, dcli.CopyToContainerOptions{DestinationPath: besuConfigParent, Content: config}); err != nil {
		_, _ = d.Client.ContainerRemove(ctx, resp.ID, dcli.ContainerRemoveOptions{Force: true})
		return nil, errors.Wrap(err, "evm nwo: failed to copy the besu genesis into the container")
	}

	if _, err := d.Client.ContainerStart(ctx, resp.ID, dcli.ContainerStartOptions{}); err != nil {
		return nil, errors.Wrap(err, "evm nwo: failed to start the besu container")
	}

	if err := docker.StartLogs(d.Client, resp.ID, "besu."+resp.ID[:8]); err != nil { //nolint:contextcheck // StartLogs takes no context; shared docker helper, every caller is in the same position
		// Logs are diagnostics; losing them must not fail the network.
		logger.Warnf("evm nwo: could not stream besu logs: %s", err)
	}

	node := &Besu{containerID: resp.ID, endpoint: "http://127.0.0.1:" + strconv.Itoa(int(cfg.Port))}
	if err := node.waitReady(ctx); err != nil {
		_, _ = d.Client.ContainerRemove(ctx, node.containerID, dcli.ContainerRemoveOptions{Force: true})

		return nil, err
	}
	logger.Infof("evm nwo: besu is up at %s", node.endpoint)

	return node, nil
}

// Stop removes the container. It is safe to call on a nil Besu.
func (b *Besu) Stop(ctx context.Context) error {
	if b == nil || b.containerID == "" {
		return nil
	}
	d, err := docker.GetInstance()
	if err != nil {
		return errors.Wrap(err, "evm nwo: docker is not available")
	}
	if _, err := d.Client.ContainerRemove(ctx, b.containerID, dcli.ContainerRemoveOptions{Force: true}); err != nil {
		return errors.Wrap(err, "evm nwo: failed to remove the besu container")
	}

	return nil
}

// besuConfigArchive returns a tar archive of the directory besuConfigDir, holding the genesis and
// the validator key, for CopyToContainer to extract under besuConfigParent.
func besuConfigArchive() (*bytes.Buffer, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: besuConfigName + "/", Mode: 0o755}); err != nil {
		return nil, errors.Wrap(err, "evm nwo: failed to archive the besu configuration")
	}
	for name, content := range map[string][]byte{"genesis.json": besuGenesis, "key": besuValidatorKey} {
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: besuConfigName + "/" + name, Mode: 0o644, Size: int64(len(content))}); err != nil {
			return nil, errors.Wrap(err, "evm nwo: failed to archive the besu configuration")
		}
		if _, err := tw.Write(content); err != nil {
			return nil, errors.Wrap(err, "evm nwo: failed to archive the besu configuration")
		}
	}
	if err := tw.Close(); err != nil {
		return nil, errors.Wrap(err, "evm nwo: failed to archive the besu configuration")
	}
	return &buf, nil
}

// besuArgs builds the command line of the development chain's only validator: the genesis and
// key in besuConfigDir, no peer discovery, and JSON-RPC open on port.
func besuArgs(port uint16) []string {
	return []string{
		"--genesis-file=" + besuConfigDir + "/genesis.json",
		"--node-private-key-file=" + besuConfigDir + "/key",
		"--discovery-enabled=false",
		"--min-gas-price=0",
		"--rpc-http-enabled",
		"--rpc-http-host=0.0.0.0",
		fmt.Sprintf("--rpc-http-port=%d", port),
		"--rpc-http-api=ETH,NET,WEB3,TXPOOL",
		"--rpc-http-cors-origins=all",
		"--host-allowlist=*",
	}
}

// waitReady polls eth_chainId until the node answers, so callers get a node that is actually
// usable rather than one whose container merely started.
func (b *Besu) waitReady(ctx context.Context) error {
	rpc, err := client.NewJSONRPCClient(b.endpoint, &http.Client{Timeout: 2 * time.Second})
	if err != nil {
		return err
	}

	deadline := time.Now().Add(besuReadyTimeout)
	for {
		if err := rpc.Ping(ctx); err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.Errorf("evm nwo: besu did not become ready at %s within %s", b.endpoint, besuReadyTimeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}
