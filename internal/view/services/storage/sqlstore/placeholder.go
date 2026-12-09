/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstore

import "github.com/hyperledger-labs/fabric-smart-client/internal/storage/sqlbuild"

// Placeholder is the style in which a store writes the parameter placeholders of the
// statements it builds. A store built with one style runs only on a database that binds
// it.
type Placeholder int

const (
	// DollarPlaceholder writes $1, $2, … in write order. PostgreSQL requires it.
	DollarPlaceholder Placeholder = iota
	// QuestionPlaceholder writes ?, bound by position. SQLite binds a statement with ?
	// placeholders in time linear in its number of parameters, and one with $N
	// placeholders in quadratic time.
	QuestionPlaceholder
)

// newBuilder returns an empty statement builder that writes placeholders in style p.
func newBuilder(p Placeholder) *sqlbuild.Builder {
	if p == QuestionPlaceholder {
		return sqlbuild.NewWith(sqlbuild.Question)
	}
	return sqlbuild.New()
}
