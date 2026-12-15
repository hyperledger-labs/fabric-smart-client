/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package commands

type NodeStart struct {
	NetworkPrefix string
	PeerID        string
	DevMode       bool
}

func (n NodeStart) SessionName() string {
	return n.NetworkPrefix + "-" + n.PeerID
}

func (n NodeStart) Args() []string {
	args := []string{"node", "start"}
	if n.DevMode {
		args = append(args, "--peer-chaincodedev")
	}
	return args
}

type ChannelCreate struct {
	NetworkPrefix string
	ChannelID     string
	Orderer       string
	File          string
	OutputBlock   string
	ClientAuth    bool
}

func (c ChannelCreate) SessionName() string {
	return c.NetworkPrefix + "-peer-channel-create"
}

func (c ChannelCreate) Args() []string {
	args := []string{
		"channel", "create",
		"--channelID", c.ChannelID,
		"--orderer", c.Orderer,
		"--file", c.File,
		"--outputBlock", c.OutputBlock,
		"--timeout", "15s",
	}
	if c.ClientAuth {
		args = append(args, "--clientauth")
	}
	return args
}

type ChannelJoin struct {
	NetworkPrefix string
	BlockPath     string
	ClientAuth    bool
}

func (c ChannelJoin) SessionName() string {
	return c.NetworkPrefix + "-peer-channel-join"
}

func (c ChannelJoin) Args() []string {
	args := []string{
		"channel", "join",
		"-b", c.BlockPath,
	}
	if c.ClientAuth {
		args = append(args, "--clientauth")
	}
	return args
}

type ChannelFetch struct {
	NetworkPrefix string
	ChannelID     string
	Block         string
	Orderer       string
	OutputFile    string
	ClientAuth    bool
}

func (c ChannelFetch) SessionName() string {
	return c.NetworkPrefix + "-peer-channel-fetch"
}

func (c ChannelFetch) Args() []string {
	args := []string{
		"channel", "fetch", c.Block,
	}
	if c.ChannelID != "" {
		args = append(args, "--channelID", c.ChannelID)
	}
	if c.Orderer != "" {
		args = append(args, "--orderer", c.Orderer)
	}
	if c.OutputFile != "" {
		args = append(args, c.OutputFile)
	}
	if c.ClientAuth {
		args = append(args, "--clientauth")
	}

	return args
}

type ChaincodeInstall struct {
	NetworkPrefix string
	PackageFile   string
	PeerAddresses []string
	ClientAuth    bool
}

func (c ChaincodeInstall) SessionName() string {
	return c.NetworkPrefix + "-peer-lifecycle-chaincode-install"
}

func (c ChaincodeInstall) Args() []string {
	args := []string{
		"lifecycle", "chaincode", "install",
		c.PackageFile,
	}

	for _, p := range c.PeerAddresses {
		args = append(args, "--peerAddresses", p)
	}
	if c.ClientAuth {
		args = append(args, "--clientauth")
	}

	return args
}

type ChaincodeApproveForMyOrg struct {
	NetworkPrefix       string
	ChannelID           string
	Orderer             string
	Name                string
	Version             string
	PackageID           string
	Sequence            string
	EndorsementPlugin   string
	ValidationPlugin    string
	SignaturePolicy     string
	ChannelConfigPolicy string
	InitRequired        bool
	CollectionsConfig   string
	PeerAddresses       []string
	WaitForEvent        bool
	ClientAuth          bool
}

func (c ChaincodeApproveForMyOrg) SessionName() string {
	return c.NetworkPrefix + "-peer-lifecycle-chaincode-approveformyorg"
}

func (c ChaincodeApproveForMyOrg) Args() []string {
	args := []string{
		"lifecycle", "chaincode", "approveformyorg",
		"--channelID", c.ChannelID,
		"--orderer", c.Orderer,
		"--name", c.Name,
		"--version", c.Version,
		"--package-id", c.PackageID,
		"--sequence", c.Sequence,
		"--endorsement-plugin", c.EndorsementPlugin,
		"--validation-plugin", c.ValidationPlugin,
		"--signature-policy", c.SignaturePolicy,
		"--channel-config-policy", c.ChannelConfigPolicy,
	}

	if c.InitRequired {
		args = append(args, "--init-required")
	}

	if c.CollectionsConfig != "" {
		args = append(args, "--collections-config", c.CollectionsConfig)
	}

	if c.ClientAuth {
		args = append(args, "--clientauth")
	}

	for _, p := range c.PeerAddresses {
		args = append(args, "--peerAddresses", p)
	}

	return args
}

type ChaincodeCheckCommitReadiness struct {
	NetworkPrefix       string
	ChannelID           string
	Name                string
	Version             string
	Sequence            string
	EndorsementPlugin   string
	ValidationPlugin    string
	SignaturePolicy     string
	ChannelConfigPolicy string
	InitRequired        bool
	CollectionsConfig   string
	PeerAddresses       []string
	ClientAuth          bool
}

func (c ChaincodeCheckCommitReadiness) SessionName() string {
	return c.NetworkPrefix + "-peer-lifecycle-chaincode-checkcommitreadiness"
}

func (c ChaincodeCheckCommitReadiness) Args() []string {
	args := []string{
		"lifecycle", "chaincode", "checkcommitreadiness",
		"--channelID", c.ChannelID,
		"--name", c.Name,
		"--version", c.Version,
		"--sequence", c.Sequence,
		"--endorsement-plugin", c.EndorsementPlugin,
		"--validation-plugin", c.ValidationPlugin,
		"--signature-policy", c.SignaturePolicy,
		"--channel-config-policy", c.ChannelConfigPolicy,
		"--output", "json",
	}

	if c.InitRequired {
		args = append(args, "--init-required")
	}

	if c.CollectionsConfig != "" {
		args = append(args, "--collections-config", c.CollectionsConfig)
	}

	for _, p := range c.PeerAddresses {
		args = append(args, "--peerAddresses", p)
	}

	if c.ClientAuth {
		args = append(args, "--clientauth")
	}
	return args
}

type ChaincodeCommit struct {
	NetworkPrefix       string
	ChannelID           string
	Orderer             string
	Name                string
	Version             string
	Sequence            string
	EndorsementPlugin   string
	ValidationPlugin    string
	SignaturePolicy     string
	ChannelConfigPolicy string
	InitRequired        bool
	CollectionsConfig   string
	PeerAddresses       []string
	WaitForEvent        bool
	ClientAuth          bool
}

func (c ChaincodeCommit) SessionName() string {
	return c.NetworkPrefix + "-peer-lifecycle-chaincode-commit"
}

func (c ChaincodeCommit) Args() []string {
	args := []string{
		"lifecycle", "chaincode", "commit",
		"--channelID", c.ChannelID,
		"--orderer", c.Orderer,
		"--name", c.Name,
		"--version", c.Version,
		"--sequence", c.Sequence,
		"--endorsement-plugin", c.EndorsementPlugin,
		"--validation-plugin", c.ValidationPlugin,
		"--signature-policy", c.SignaturePolicy,
		"--channel-config-policy", c.ChannelConfigPolicy,
	}
	if c.InitRequired {
		args = append(args, "--init-required")
	}
	for _, p := range c.PeerAddresses {
		args = append(args, "--peerAddresses", p)
	}
	if c.CollectionsConfig != "" {
		args = append(args, "--collections-config", c.CollectionsConfig)
	}
	if c.ClientAuth {
		args = append(args, "--clientauth")
	}
	return args
}

type ChaincodeQueryInstalled struct {
	NetworkPrefix string
	ClientAuth    bool
}

func (c ChaincodeQueryInstalled) SessionName() string {
	return c.NetworkPrefix + "-peer-lifecycle-chaincode-queryinstalled"
}

func (c ChaincodeQueryInstalled) Args() []string {
	args := []string{
		"lifecycle", "chaincode", "queryinstalled",
		"--output", "json",
	}
	if c.ClientAuth {
		args = append(args, "--clientauth")
	}
	return args
}

type ChaincodeListCommitted struct {
	NetworkPrefix string
	ChannelID     string
	Name          string
	ClientAuth    bool
}

func (c ChaincodeListCommitted) SessionName() string {
	return c.NetworkPrefix + "-peer-lifecycle-chaincode-querycommitted"
}

func (c ChaincodeListCommitted) Args() []string {
	args := []string{
		"lifecycle", "chaincode", "querycommitted",
		"--channelID", c.ChannelID,
		"--name", c.Name,
		"--output", "json",
	}
	if c.ClientAuth {
		args = append(args, "--clientauth")
	}
	return args
}

type ChaincodeInvoke struct {
	NetworkPrefix string
	ChannelID     string
	Orderer       string
	Name          string
	Ctor          string
	Transient     string
	PeerAddresses []string
	WaitForEvent  bool
	IsInit        bool
	ClientAuth    bool
}

func (c ChaincodeInvoke) SessionName() string {
	return c.NetworkPrefix + "-peer-chaincode-invoke"
}

func (c ChaincodeInvoke) Args() []string {
	args := []string{
		"chaincode", "invoke",
		"--channelID", c.ChannelID,
		"--orderer", c.Orderer,
		"--name", c.Name,
		"--ctor", c.Ctor,
	}

	if c.Transient != "" {
		args = append(args, "--transient", c.Transient)
	}
	for _, p := range c.PeerAddresses {
		args = append(args, "--peerAddresses", p)
	}
	if c.WaitForEvent {
		args = append(args, "--waitForEvent")
	}
	if c.IsInit {
		args = append(args, "--isInit")
	}
	if c.ClientAuth {
		args = append(args, "--clientauth")
	}
	return args
}

type SignConfigTx struct {
	NetworkPrefix string
	File          string
	ClientAuth    bool
}

func (s SignConfigTx) SessionName() string {
	return s.NetworkPrefix + "-peer-channel-signconfigtx"
}

func (s SignConfigTx) Args() []string {
	args := []string{
		"channel", "signconfigtx",
		"--file", s.File,
	}
	if s.ClientAuth {
		args = append(args, "--clientauth")
	}
	return args
}

type ChannelUpdate struct {
	NetworkPrefix string
	ChannelID     string
	Orderer       string
	File          string
	ClientAuth    bool
}

func (c ChannelUpdate) SessionName() string {
	return c.NetworkPrefix + "-peer-channel-update"
}

func (c ChannelUpdate) Args() []string {
	args := []string{
		"channel", "update",
		"--channelID", c.ChannelID,
		"--orderer", c.Orderer,
		"--file", c.File,
	}
	if c.ClientAuth {
		args = append(args, "--clientauth")
	}
	return args
}
