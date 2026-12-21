/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package commands

type CAKeyGen struct {
	NetworkPrefix string
	Output        string
	// Aries generates the Aries (BBS+) issuer on BLS12_381_BBS instead of the
	// dlog issuer on FP256BN_AMCL.
	Aries bool
}

func (c CAKeyGen) SessionName() string {
	return c.NetworkPrefix + "-idemixgen-ca-key-gen"
}

func (c CAKeyGen) Args() []string {
	return append([]string{
		"ca-keygen",
		"--output", c.Output,
	}, ariesArgs(c.Aries)...)
}

// ariesArgs returns the idemixgen flags that select Aries on BLS12_381_BBS.
func ariesArgs(aries bool) []string {
	if !aries {
		return nil
	}
	return []string{"--aries", "--curve", "BLS12_381_BBS"}
}

type SignerConfig struct {
	NetworkPrefix    string
	CAInput          string
	Output           string
	OrgUnit          string
	Admin            bool
	EnrollmentID     string
	RevocationHandle string
	// Aries matches CAKeyGen.Aries of the issuer in CAInput.
	Aries bool
}

func (c SignerConfig) SessionName() string {
	return c.NetworkPrefix + "idemixgen-signerconfig"
}

func (c SignerConfig) Args() []string {
	args := []string{
		"signerconfig",
		"--ca-input", c.CAInput,
		"--output", c.Output,
	}
	if c.Admin {
		args = append(args, "--admin")
	}
	args = append(args,
		"-u", c.OrgUnit,
		"-e", c.EnrollmentID,
		"-r", c.RevocationHandle,
	)
	return append(args, ariesArgs(c.Aries)...)
}
