/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package sqlstore holds the SQL key-value store the dialect drivers build, written
// once for every dialect and parameterised by its placeholder style, and NewBuilder,
// which the SQL stores use to write their statements in that style.
package sqlstore
