/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package views holds views the integration suites share, such as the finality view.
//
// The Chaguar mixed-version suite (integration/chaguar/mixedversion) runs these views at the
// previous release, next to nodes of the current tree. A change to a view's input or
// behaviour therefore needs a new view name, so that nodes of both releases still agree on
// what each view does.
package views
