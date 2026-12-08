/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlbuild

import "strconv"

// Paging is the contribution a pagination makes to a SELECT statement.
//
// The zero value contributes nothing, which is why Limit is a pointer rather
// than an int with a sentinel: forgetting to set it yields an unpaginated read
// rather than a silently empty result set. LIMIT 0 stays expressible as new(0),
// because it is a meaningful query that returns no rows.
type Paging struct {
	// Limit caps the rows returned. A nil Limit — or one pointing at a negative
	// value — writes no LIMIT clause.
	Limit *int
	// Offset is the number of rows to skip. It is written only when Limit is
	// set and Offset is positive.
	Offset int
}

// WritePaging appends the LIMIT and OFFSET clauses p calls for. LIMIT and OFFSET are written as literals rather than parameters,
// so they do not appear in the parameters [Builder.Build] returns.
func (b *Builder) WritePaging(p Paging) *Builder {
	if p.Limit == nil || *p.Limit < 0 {
		return b
	}
	b.WriteString(" LIMIT ").WriteString(strconv.Itoa(*p.Limit))
	if p.Offset > 0 {
		b.WriteString(" OFFSET ").WriteString(strconv.Itoa(p.Offset))
	}
	return b
}
