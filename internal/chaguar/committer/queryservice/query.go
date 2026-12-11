/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package queryservice

import (
	"context"
	"sync"
	"time"

	"github.com/Chaguar/common/api/applicationpb"
	"github.com/Chaguar/common/api/committerpb"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/committer/config"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	queryserviceapi "github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/queryservice"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

var (
	logger = logging.MustGetLogger()

	ErrInvalidQueryInput = errors.New("invalid query input")
)

type RemoteQueryService struct {
	// newClient returns the stub for one attempt and its connection, avoiding the connection
	// skip. It is called per attempt, so each attempt can land on a different
	// endpoint (see config.ClientProvider).
	newClient func(skip *grpc.ClientConn) (committerpb.QueryServiceClient, *grpc.ClientConn, error)
	config    *config.Config
	newConn   func(endpoint string) *connstate.Tracker

	connMu       sync.Mutex
	conn         *connstate.Tracker // tracker of connEndpoint, nil until the first answer
	connEndpoint string
}

// NewRemoteQueryService returns a query service that calls clientFactory for the stub of
// every attempt and the connection it is bound to, and returns its error unchanged when it
// fails. A query that finds its endpoint unavailable is retried once on a new client, for
// which clientFactory receives the unavailable connection as skip and should return a client
// for another endpoint if one exists; the first attempt passes a nil skip. The retry
// exists because a connection whose server has gone away looks healthy until a call on it
// fails, so the first call after an outage can land on it.
//
// The outcome of each query is reported to the tracker newConn returns for the endpoint that
// served it, named by its connection's target: connected when the query service answers, including with an error, and
// reconnecting when it is unavailable. A query that times out or whose context is cancelled
// does not change the state.
// newConn is called when an endpoint answers and it is not the one currently tracked, so a
// series exists only once its endpoint has been reached, and a query service that is unused
// or never reached reports nothing. When a different endpoint answers, as after a failover,
// the previous endpoint is reported disconnected. A nil newConn reports nothing.
func NewRemoteQueryService(cfg *config.Config, clientFactory func(skip *grpc.ClientConn) (committerpb.QueryServiceClient, *grpc.ClientConn, error), newConn func(endpoint string) *connstate.Tracker) *RemoteQueryService {
	return &RemoteQueryService{
		newClient: clientFactory,
		config:    cfg,
		newConn:   newConn,
	}
}

// report records the connection state implied by the error of a query served by endpoint.
// As in the delivery service, the series follows the endpoint: when a different endpoint
// answers, the previous one is reported disconnected and the new one gets its own series.
func (s *RemoteQueryService) report(endpoint string, err error) {
	s.connMu.Lock()
	defer s.connMu.Unlock()
	switch status.Code(err) {
	case codes.Unavailable:
		if endpoint == s.connEndpoint {
			s.conn.Set(connstate.Reconnecting) // no-op until the first answer
		}
	case codes.DeadlineExceeded, codes.Canceled:
		// A slow answer or a caller that gave up says nothing about the connection.
	default:
		if s.conn == nil || endpoint != s.connEndpoint {
			s.conn.Set(connstate.Disconnected) // nil-safe
			if s.newConn != nil {
				s.conn = s.newConn(endpoint)
			}
			s.connEndpoint = endpoint
		}
		s.conn.Set(connstate.Connected)
	}
}

func (s *RemoteQueryService) GetState(ctx context.Context, ns vstore.Namespace, key vstore.PKey) (*fdriver.VaultValue, error) {
	if len(ns) == 0 || len(key) == 0 {
		return nil, ErrInvalidQueryInput
	}

	m := map[vstore.Namespace][]vstore.PKey{
		ns: {key},
	}

	logger.Debugf("QS GetState %v %v", ns, key)
	res, err := s.GetStates(ctx, m)
	if err != nil {
		return nil, errors.Wrap(err, "get states")
	}

	// ensure that ns exists
	if _, ok := res[ns]; !ok {
		return nil, nil
	}

	// key does not exist
	r, ok := res[ns][key]
	if !ok {
		return nil, nil
	}

	return &r, nil
}

func (s *RemoteQueryService) GetStates(ctx context.Context, m map[vstore.Namespace][]vstore.PKey) (map[vstore.Namespace]map[vstore.PKey]fdriver.VaultValue, error) {
	return s.query(ctx, m)
}

func (s *RemoteQueryService) GetTransactionStatus(ctx context.Context, txID string) (int32, error) {
	now := time.Now()
	res, err := call(ctx, s, func(ctx context.Context, c committerpb.QueryServiceClient) (*committerpb.TxStatusResponse, error) {
		return c.GetTransactionStatus(ctx, &committerpb.TxStatusQuery{TxIds: []string{txID}})
	})
	if err != nil {
		return 0, errors.Wrap(err, "query transaction status")
	}
	logger.Debugf("QS GetTransactionStatus: got response in %v", time.Since(now))
	if len(res.Statuses) == 0 {
		return 0, errors.Errorf("QS GetTransactionStatus: no statuses for tx %s", txID)
	}
	return int32(res.Statuses[0].Status), nil
}

// GetTransactionStatuses resolves the status of many transactions in one query,
// keyed by transaction ID. Duplicate input IDs are collapsed before querying.
// Unlike GetTransactionStatus, which returns an error for a transaction unknown
// to the committer, unknown transactions are omitted from the result so callers
// can treat a missing entry as "not final yet".
func (s *RemoteQueryService) GetTransactionStatuses(ctx context.Context, txIDs []string) (map[string]int32, error) {
	if len(txIDs) == 0 {
		return map[string]int32{}, nil
	}

	seen := make(map[string]struct{}, len(txIDs))
	unique := make([]string, 0, len(txIDs))
	for _, txID := range txIDs {
		if _, ok := seen[txID]; ok {
			continue
		}
		seen[txID] = struct{}{}
		unique = append(unique, txID)
	}

	now := time.Now()
	res, err := call(ctx, s, func(ctx context.Context, c committerpb.QueryServiceClient) (*committerpb.TxStatusResponse, error) {
		return c.GetTransactionStatus(ctx, &committerpb.TxStatusQuery{TxIds: unique})
	})
	if err != nil {
		return nil, errors.Wrap(err, "query transaction statuses")
	}
	logger.Debugf("QS GetTransactionStatuses: %d ids -> %d statuses in %v", len(unique), len(res.GetStatuses()), time.Since(now))

	out := make(map[string]int32, len(res.GetStatuses()))
	for _, st := range res.GetStatuses() {
		if ref := st.GetRef(); ref != nil {
			out[ref.GetTxId()] = int32(st.GetStatus())
		}
	}
	return out, nil
}

// GetConfigTransaction returns the envelope and version of the most recent config transaction
func (s *RemoteQueryService) GetConfigTransaction(ctx context.Context) (*queryserviceapi.ConfigTransactionInfo, error) {
	now := time.Now()
	res, err := call(ctx, s, func(ctx context.Context, c committerpb.QueryServiceClient) (*applicationpb.ConfigTransaction, error) {
		return c.GetConfigTransaction(ctx, &emptypb.Empty{})
	})
	if err != nil {
		return nil, errors.Wrap(err, "get config transaction")
	}
	logger.Debugf("QS GetConfigTransaction: got response in %v", time.Since(now))

	// Unmarshal the envelope bytes into the protobuf structure
	envelope := &cb.Envelope{}
	if err := proto.Unmarshal(res.GetEnvelope(), envelope); err != nil {
		return nil, errors.Wrap(err, "unmarshal envelope")
	}

	return &queryserviceapi.ConfigTransactionInfo{
		Envelope: envelope,
		Version:  res.GetVersion(),
	}, nil
}

// GetNamespacePolicies returns the endorsement policies currently registered
// for every namespace, together with their version.
func (s *RemoteQueryService) GetNamespacePolicies(ctx context.Context) (*applicationpb.NamespacePolicies, error) {
	now := time.Now()
	res, err := call(ctx, s, func(ctx context.Context, c committerpb.QueryServiceClient) (*applicationpb.NamespacePolicies, error) {
		return c.GetNamespacePolicies(ctx, &emptypb.Empty{})
	})
	if err != nil {
		return nil, errors.Wrap(err, "get namespace policies")
	}
	logger.Debugf("QS GetNamespacePolicies: got %d policies in %v", len(res.GetPolicies()), time.Since(now))

	return res, nil
}

func (s *RemoteQueryService) query(ctx context.Context, m map[vstore.Namespace][]vstore.PKey) (map[vstore.Namespace]map[vstore.PKey]fdriver.VaultValue, error) {
	logger.Debugf("QS GetState: query input %v", m)

	q, err := createQuery(m)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	res, err := call(ctx, s, func(ctx context.Context, c committerpb.QueryServiceClient) (*committerpb.Rows, error) {
		return c.GetRows(ctx, q)
	})
	if err != nil {
		return nil, errors.Wrap(err, "query get rows")
	}
	logger.Debugf("QS GetState: got response in %v", time.Since(now))

	result := createResult(res)
	logger.Debugf("QS GetState: res: %v", result)
	return result, nil
}

// createQuery converts an input map into a `protoqueryservice.Query`.
// It returns a `ErrInvalidQueryInput` error if the input is invalid, in particular, if the input is empty
// of a namespace does not contain any keys.
func createQuery(m map[vstore.Namespace][]vstore.PKey) (*committerpb.Query, error) {
	if len(m) == 0 {
		return nil, ErrInvalidQueryInput
	}

	namespaces := make([]*committerpb.QueryNamespace, 0, len(m))
	for nsName, keys := range m {
		if len(nsName) == 0 {
			return nil, ErrInvalidQueryInput
		}

		// if there is a namespace defined but not keys, we through an error
		if len(keys) == 0 {
			return nil, ErrInvalidQueryInput
		}

		nsKeys := make([][]byte, 0, len(keys))
		for _, k := range keys {
			if len(k) == 0 {
				return nil, ErrInvalidQueryInput
			}
			nsKeys = append(nsKeys, []byte(k))
		}

		namespaces = append(namespaces, &committerpb.QueryNamespace{NsId: nsName, Keys: nsKeys})
	}

	return &committerpb.Query{Namespaces: namespaces}, nil
}

// createResult converts a response (`protoqueryservice.Rows`) into a 2-dim map data structure.
// If the response (rows) is empty, createResult returns an empty map.
func createResult(res *committerpb.Rows) map[vstore.Namespace]map[vstore.PKey]fdriver.VaultValue {
	result := make(map[vstore.Namespace]map[vstore.PKey]fdriver.VaultValue, len(res.GetNamespaces()))

	for _, r := range res.GetNamespaces() {
		result[r.GetNsId()] = make(map[vstore.PKey]fdriver.VaultValue, len(r.GetRows()))
		for _, item := range r.GetRows() {
			key := vstore.PKey(item.GetKey())
			result[r.GetNsId()][key] = fdriver.VaultValue{
				Raw:     item.GetValue(),
				Version: protowire.AppendVarint(nil, item.GetVersion()),
			}
		}
	}

	return result
}

// call runs rpc on a freshly picked client under ctx and its own RequestTimeout. If the
// endpoint turns out to be unavailable, it runs rpc once more on a client that skips that
// connection.
func call[T any](ctx context.Context, s *RemoteQueryService, rpc func(context.Context, committerpb.QueryServiceClient) (T, error)) (T, error) {
	var zero T
	var err error
	var conn *grpc.ClientConn
	for range 2 {
		var client committerpb.QueryServiceClient
		// conn is nil on the first attempt and the unavailable one on the retry.
		if client, conn, err = s.newClient(conn); err != nil {
			return zero, err
		}
		attemptCtx, cancel := context.WithTimeout(ctx, s.config.RequestTimeout) // own deadline per attempt
		res, rpcErr := rpc(attemptCtx, client)
		cancel() // not deferred: released before the next attempt
		s.report(conn.Target(), rpcErr)
		if status.Code(rpcErr) != codes.Unavailable {
			return res, rpcErr
		}
		err = rpcErr
	}
	return zero, err
}
