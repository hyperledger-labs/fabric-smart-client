/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstore

import fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"

// ToEnvelope and ErrRoundTrip expose toEnvelope and errRoundTrip to the external tests,
// which import sqlstoretest and so cannot live in this package.
var (
	ToEnvelope   = toEnvelope
	ErrRoundTrip = errRoundTrip
)

// UpsertStatement is an upsert statement of the state table, for the external tests.
type UpsertStatement struct {
	Query  string
	Params []any
}

// UpsertStatements exposes the upsert statements VaultStore.WriteStates runs, in one statement
// per kind of row.
func (s *VaultStore) UpsertStatements(writes fstore.VaultWrites, metaWrites fstore.VaultMetaWrites) ([]UpsertStatement, error) {
	statements, err := s.upsertStates(writes, metaWrites, maxRowsPerUpsert)
	if err != nil {
		return nil, err
	}
	out := make([]UpsertStatement, len(statements))
	for i, st := range statements {
		out[i] = UpsertStatement{Query: st.query, Params: st.params}
	}
	return out, nil
}
