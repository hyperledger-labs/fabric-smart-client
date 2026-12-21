/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package scv2

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	dcli "github.com/moby/moby/client"
	"github.com/onsi/gomega"

	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/chaguar/arma"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/chaguar/network"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/common/docker"
)

const (
	// armaReadyTimeout bounds the start of the Arma container: run_all.sh starts the
	// consenters, batchers, assemblers and routers one role after the other, and gives
	// each role up to 100 s to answer its health endpoint.
	armaReadyTimeout = 5 * time.Minute
	// armaNodeReadyTimeout bounds the restart of one node.
	armaNodeReadyTimeout = 2 * time.Minute
)

// launchArma runs the Arma ordering service in a container of its own, in place of the
// mock orderer, and returns once every node answers its health endpoint. The container
// takes the mock orderer's name and network alias, so committers reach it at the
// endpoints the config block names, and it publishes the router and assembler ports.
func (e *Extension) launchArma() {
	n := e.network
	root := n.Context.RootDir()
	ports := n.ArmaPorts()
	logger.Infof("Run Arma orderer container on ports %v", ports)

	start := time.Now()
	logs := e.startContainer(e.ordererContainerName(), &container.Config{Image: n.ArmaImage},
		[]string{network.OrdererHost}, ports,
		[]mount.Mount{
			// The local configurations name the crypto and the config block by their path
			// on this machine.
			{Type: mount.TypeBind, Source: root, Target: root, ReadOnly: true},
			// Finding them here, the image starts the nodes from them rather than
			// generating a network of its own.
			{Type: mount.TypeBind, Source: n.ArmaConfigDir(), Target: arma.ContainerConfigDir, ReadOnly: true},
		})
	e.waitArmaHealthy(logs)
	logger.Infof("Arma orderer ready in %s", time.Since(start).Round(time.Second))
}

// waitArmaHealthy waits until the image's health check, which asks every node of every
// party for its health, reports the container healthy. The test fails if that does not
// happen within armaReadyTimeout or the container's main process exits first.
func (e *Extension) waitArmaHealthy(logs context.Context) {
	d, err := docker.GetInstance()
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	ctx, cancel := context.WithTimeout(context.Background(), armaReadyTimeout)
	defer cancel()

	gomega.Eventually(func(g gomega.Gomega) {
		if logs.Err() != nil {
			gomega.StopTrying("the Arma container exited").Now()
		}
		inspect, err := d.Client.ContainerInspect(ctx, e.ordererContainerName(), dcli.ContainerInspectOptions{})
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(inspect.Container.State.Health).NotTo(gomega.BeNil(), "the Arma image has no health check")
		g.Expect(inspect.Container.State.Health.Status).To(gomega.Equal(container.Healthy))
	}).WithTimeout(armaReadyTimeout).WithPolling(time.Second).Should(gomega.Succeed())
}

// armaNode checks that the network orders through Arma and that party and role name
// one of its nodes, and returns the container that runs it.
func (e *Extension) armaNode(party int, role arma.Role) string {
	gomega.Expect(e.network.ArmaImage).NotTo(gomega.BeEmpty(), "the network orders through the mock orderer, not Arma")
	gomega.Expect(party).To(gomega.BeNumerically(">=", 1), "Arma parties count from one")
	gomega.Expect(party).To(gomega.BeNumerically("<=", len(e.network.Orderers)), "the network has %d Arma parties", len(e.network.Orderers))
	gomega.Expect(slices.Contains(arma.Roles(), role)).To(gomega.BeTrue(), "unknown Arma role [%s]", role)
	return e.ordererContainerName()
}

// armaPattern matches the process of the node in pgrep and pkill. The brackets keep it
// from matching the shell that runs pgrep or pkill, and the anchor from matching a
// longer command line.
func armaPattern(party int, role arma.Role) string {
	line := arma.CommandLine(party, role)
	return "[" + line[:1] + "]" + regexp.QuoteMeta(line[1:]) + "$"
}

func armaExec(container, script string) {
	d, err := docker.GetInstance()
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	gomega.Expect(d.Exec(container, "sh", "-c", script)).To(gomega.Succeed())
}

// StopOrdererParty stops the role's node of party, with SIGTERM, and returns once it has
// exited. The other nodes, and the container, keep running. The test fails if the
// network does not order through Arma or the node is not running.
func (e *Extension) StopOrdererParty(party int, role arma.Role) {
	c, p := e.armaNode(party, role), armaPattern(party, role)
	armaExec(c, fmt.Sprintf(`pkill -f '%[1]s' && while pgrep -f '%[1]s' >/dev/null; do sleep 0.1; done`, p))
}

// StartOrdererParty starts the role's node of party, stopped by StopOrdererParty, with the
// command line run_all.sh started it with, and returns once it answers its health
// endpoint. The node resumes from its ledger in the container. It does nothing if the
// node is running.
func (e *Extension) StartOrdererParty(party int, role arma.Role) {
	c, p := e.armaNode(party, role), armaPattern(party, role)
	// The node writes to the container's output, which nwo forwards.
	armaExec(c, fmt.Sprintf(`pgrep -f '%s' >/dev/null || %s >/proc/1/fd/1 2>&1 &`, p, arma.CommandLine(party, role)))

	port := arma.OperationsPort(e.network.ArmaParties()[party-1].Nodes[role].Port)
	d, err := docker.GetInstance()
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	gomega.Eventually(func() error {
		return d.Exec(c, "curl", "-sf", "-m", "2", fmt.Sprintf("http://127.0.0.1:%d/healthz", port))
	}).WithTimeout(armaNodeReadyTimeout).WithPolling(time.Second).Should(gomega.Succeed(),
		"the %s of party %d did not become healthy", role, party)
}

// PauseOrdererParty suspends the role's node of party with SIGSTOP and returns once it is
// stopped. Its connections stay open and its port accepts connections, but it answers
// nothing, as a hung node would. The test fails if the node is not running.
func (e *Extension) PauseOrdererParty(party int, role arma.Role) {
	c, p := e.armaNode(party, role), armaPattern(party, role)
	armaExec(c, fmt.Sprintf(`pkill -STOP -f '%[1]s' && until ps -o stat= -p "$(pgrep -f '%[1]s')" | grep -q T; do sleep 0.1; done`, p))
}

// ResumeOrdererParty resumes the role's node of party, suspended by PauseOrdererParty, and
// returns once it runs. It does nothing to a running node.
func (e *Extension) ResumeOrdererParty(party int, role arma.Role) {
	c, p := e.armaNode(party, role), armaPattern(party, role)
	armaExec(c, fmt.Sprintf(`pkill -CONT -f '%[1]s' && while ps -o stat= -p "$(pgrep -f '%[1]s')" | grep -q T; do sleep 0.1; done`, p))
}

// ansiEscape matches the colour codes the Arma nodes put around the level and function name
// of a log line.
var ansiEscape = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// consenterCommitted returns the pattern of the line the consenter of party logs when it has
// collected the commits of a decision, which it does only for a proposal it received. It
// matches the line without its colour codes.
func consenterCommitted(party int) *regexp.Regexp {
	return regexp.MustCompile(fmt.Sprintf(`\[Consensus%[1]d\] processCommits -> %[1]d collected`, party))
}

// ConsenterCommittedSince reports whether the consenter of party has committed a decision
// since the time since, which shows that the leader reaches it. A restarted consenter can
// be healthy and caught up on blocks while the leader still sends to its old, broken
// stream; it takes part in consensus only from the first decision it commits. The test
// fails if the network does not order through Arma.
func (e *Extension) ConsenterCommittedSince(party int, since time.Time) bool {
	c := e.armaNode(party, arma.RoleConsenter)
	d, err := docker.GetInstance()
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	logs, err := d.Client.ContainerLogs(ctx, c, dcli.ContainerLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Since:      fmt.Sprintf("%d.%09d", since.Unix(), since.Nanosecond()),
	})
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	defer func() { _ = logs.Close() }()
	raw, err := io.ReadAll(logs)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	return consenterCommitted(party).Match(ansiEscape.ReplaceAll(raw, nil))
}

// dataBlockSource matches the line a sidecar logs each time it picks the Arma party it
// pulls blocks from; it pulls only headers from the others.
var dataBlockSource = regexp.MustCompile(`Using party ID \[(\d+)\] as the data block source`)

// DataBlockSource returns the Arma party the sidecar of the committer named name pulls
// blocks from, the one it picked last. The test fails if the sidecar has not picked one.
func (e *Extension) DataBlockSource(name string) int {
	gomega.Expect(e.network.ArmaImage).NotTo(gomega.BeEmpty(), "the network orders through the mock orderer, not Arma")
	c := e.committersNamed(name)[0]
	d, err := docker.GetInstance()
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	logs, err := d.Client.ContainerLogs(ctx, c.containerName(), dcli.ContainerLogsOptions{ShowStdout: true, ShowStderr: true})
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	defer func() { _ = logs.Close() }()
	raw, err := io.ReadAll(logs)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())

	picks := dataBlockSource.FindAllSubmatch(raw, -1)
	gomega.Expect(picks).NotTo(gomega.BeEmpty(), "the sidecar of [%s] has picked no data block source", name)
	party, err := strconv.Atoi(string(picks[len(picks)-1][1]))
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	return party
}
