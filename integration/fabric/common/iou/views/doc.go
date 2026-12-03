/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package views holds the views of the IOU application: a borrower creates and updates an
// IOU with a lender, and an approver endorses it.
//
// The Chaguar mixed-version suite (integration/fabricx/mixedversion) runs these views at the
// previous release, next to nodes of the current tree. A change to a view's input or
// behaviour therefore needs a new view name, so that nodes of both releases still agree on
// what each view does.
package views
