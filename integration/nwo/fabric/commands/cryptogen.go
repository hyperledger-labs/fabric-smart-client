/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package commands

type Generate struct {
	NetworkPrefix string
	Config        string
	Output        string
}

func (c Generate) SessionName() string {
	return c.NetworkPrefix + "-cryptogen-generate"
}

func (c Generate) Args() []string {
	return []string{
		"cryptogen",
		"generate",
		"--config", c.Config,
		"--output", c.Output,
	}
}
