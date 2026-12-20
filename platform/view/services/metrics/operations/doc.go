/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package operations is the node's operations system: it selects the metrics
// provider from the configuration, registers the /metrics and /logspec
// endpoints on the operations server, and publishes the version gauge.
package operations
