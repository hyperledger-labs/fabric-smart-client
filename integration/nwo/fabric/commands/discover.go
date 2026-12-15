/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package commands

type Peers struct {
	NetworkPrefix string
	UserCert      string
	UserKey       string
	MSPID         string
	Server        string
	Channel       string
	ClientCert    string
	ClientKey     string
}

func (p Peers) SessionName() string {
	return p.NetworkPrefix + "-discover-peers"
}

func (p Peers) Args() []string {
	args := []string{
		"--userCert", p.UserCert,
		"--userKey", p.UserKey,
		"--MSP", p.MSPID,
		"peers",
		"--server", p.Server,
		"--channel", p.Channel,
	}
	if p.ClientCert != "" {
		args = append(args, "--tlsCert", p.ClientCert)
	}
	if p.ClientKey != "" {
		args = append(args, "--tlsKey", p.ClientKey)
	}
	return args
}
