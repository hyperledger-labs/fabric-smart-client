/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package idemix

import (
	msppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"
)

// Role : Represents a IdemixRole
type Role int32

// The expected roles are 4; We can combine them using a bitmask
const (
	MEMBER Role = 1
	ADMIN  Role = 2
	CLIENT Role = 4
	PEER   Role = 8
	// Next role values: 16, 32, 64 ...
)

func (r Role) getValue() int {
	return int(r)
}

// CheckRole Prove that the desired role is contained or not in the bitmask
func CheckRole(bitmask int, role Role) bool {
	return (bitmask & role.getValue()) == role.getValue()
}

// GetIdemixRoleFromMSPRole gets a MSP Role type and returns the integer value
func GetIdemixRoleFromMSPRole(role *msppb.MSPRole) int {
	switch role.GetRole() {
	case msppb.MSPRole_ADMIN:
		return ADMIN.getValue()
	case msppb.MSPRole_CLIENT:
		return CLIENT.getValue()
	case msppb.MSPRole_MEMBER:
		return MEMBER.getValue()
	case msppb.MSPRole_PEER:
		return PEER.getValue()
	default:
		return MEMBER.getValue()
	}
}
