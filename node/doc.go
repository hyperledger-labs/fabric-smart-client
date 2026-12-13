/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package node runs a Fabric Smart Client node: a [Node] loads the
// configuration at a path, installs the SDKs added with [Node.InstallSDK] in
// order, starts them, and stops them in reverse order. [Node.Migrate] prepares,
// or with migrate.WithCheckOnly checks, the schema of the stores without
// starting the node. The cobra commands of a node binary are in the cli
// subpackage.
package node
