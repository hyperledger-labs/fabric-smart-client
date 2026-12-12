/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstore

import (
	"github.com/hyperledger-labs/fabric-smart-client/internal/storage/sqlbuild"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

// NewBuilder returns an empty statement builder that writes placeholders in style p.
func NewBuilder(p sqlstore.Placeholder) *sqlbuild.Builder {
	if p == sqlstore.QuestionPlaceholder {
		return sqlbuild.NewWith(sqlbuild.Question)
	}
	return sqlbuild.New()
}
