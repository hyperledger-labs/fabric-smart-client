/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package security

// SetEndpointRejections makes service, an endpoint service of platform/view/services/endpoint,
// report the bindings it refuses and the conflicting ones to rj. The endpoint package sets it,
// so that the view SDK wires the counter without that package exporting a setter that names
// this internal type.
var SetEndpointRejections func(service any, rj *Rejections)
