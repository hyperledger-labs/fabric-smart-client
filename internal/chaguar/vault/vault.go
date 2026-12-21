/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault

import (
	"bytes"
	"context"
	"crypto/sha256"
	"maps"
	"slices"
	"sync"
	"unsafe"

	"github.com/Chaguar/common/api/committerpb"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rwset"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/queryservice"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

const (
	metaNamespace = "_meta"
)

// Vault implements the fdriver.Vault interface for Chaguar. It reads state and transaction
// statuses from the committer's query service; Chaguar has no local commit pipeline.
type Vault struct {
	queryService queryservice.QueryService // Remote query service for state and status queries
	mds          fdriver.MetadataService   // Field-mapping (hash-hiding) metadata store
	marshaller   *Marshaller               // Marshaller for RWSet serialization
}

// NewVault creates a new Vault instance with the given QueryService and MetadataService.
// The vault uses the query service for all remote state queries and transaction status
// lookups, and the metadata service to resolve hash-hiding field mappings on a metadata miss.
//
// Parameters:
//   - qs: QueryService instance for remote queries
//   - mds: MetadataService backing the (ns,key,digest) field-mapping store (may be nil in tests)
//
// Returns:
//   - *Vault: A new vault instance ready for use
func NewVault(qs queryservice.QueryService, mds fdriver.MetadataService) *Vault {
	return &Vault{
		queryService: qs,
		mds:          mds,
		marshaller:   NewMarshaller(),
	}
}

// queryExecutor wraps the QueryService to implement the fdriver.QueryExecutor interface.
// It delegates all state queries to the remote QueryService.
type queryExecutor struct {
	qs queryservice.QueryService // Remote query service
}

// GetState retrieves the state for a specific namespace and key from the remote QueryService.
// Returns nil if the key does not exist.
func (qe *queryExecutor) GetState(ctx context.Context, namespace vstore.Namespace, key vstore.PKey) (*fdriver.VaultRead, error) {
	vaultValue, err := qe.qs.GetState(ctx, namespace, key)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to get state for namespace=%s, key=%s", namespace, key)
	}
	if vaultValue == nil {
		return nil, nil
	}
	return &fdriver.VaultRead{
		Key:     key,
		Raw:     vaultValue.Raw,
		Version: vaultValue.Version,
	}, nil
}

// GetStateMetadata retrieves metadata for a specific namespace and key.
// Since QueryService doesn't support direct metadata queries, this returns empty metadata
// and the version from the state value.
func (qe *queryExecutor) GetStateMetadata(ctx context.Context, namespace vstore.Namespace, key vstore.PKey) (vstore.Metadata, fdriver.RawVersion, error) {
	// QueryService doesn't support metadata queries directly
	// Return empty metadata and version from state
	vaultValue, err := qe.qs.GetState(ctx, namespace, key)
	if err != nil {
		return nil, nil, errors.Wrapf(err, "failed to get state metadata for namespace=%s, key=%s", namespace, key)
	}
	if vaultValue == nil {
		return nil, nil, nil
	}
	return nil, vaultValue.Version, nil
}

// GetStateRange always returns an error: the committer's query service reads
// states by key only. docs/platform/chaguar/README.md describes how an
// application lists states without range queries.
func (*queryExecutor) GetStateRange(_ context.Context, _ vstore.Namespace, _ vstore.KeyRange) (fdriver.VersionedResultsIterator, error) {
	return nil, errors.New("GetStateRange not supported by VaultX QueryService")
}

// Done performs cleanup for the query executor. Currently a no-op as no cleanup is needed.
func (*queryExecutor) Done() error {
	// No cleanup needed for query executor
	return nil
}

// NewQueryExecutor creates a new query executor that wraps the QueryService.
// The executor can be used to query state from the remote service.
func (v *Vault) NewQueryExecutor(context.Context) (fdriver.QueryExecutor, error) {
	return &queryExecutor{qs: v.queryService}, nil
}

// rwSetWrapper wraps a ReadWriteSet to implement the fdriver.RWSet interface.
// It provides read/write operations with QueryService integration for state queries.
//
// Concurrency: every method is race-free — the mutex guards all shared state, so
// concurrent calls cannot corrupt the RWSet or trip the race detector. That is weaker
// than atomicity: methods that consult the RWSet, query the network, and then mutate
// (notably GetState) release the lock in between, so a concurrent SetState on the same
// key can interleave. See GetState for what that produces. Callers that need a coherent
// simulation must not mutate one RWSet from multiple goroutines.
type rwSetWrapper struct {
	txID fdriver.TxID        // Transaction ID
	rws  *rwset.ReadWriteSet // Underlying read-write set
	v    *Vault              // Parent vault for accessing query service

	mu sync.Mutex // Protects rws, nsVersions and cachedBytes
	// nsVersions holds the _meta version pinned for each namespace at the moment it first
	// entered the RWSet, alongside the key read versions captured by GetState. Together
	// they form one simulation snapshot.
	nsVersions  map[vstore.Namespace]fdriver.RawVersion
	cachedBytes []byte // Memoized serialization; Bytes() is pure, so this is only an optimization
}

// pinNamespace resolves and records the version of ns unless it is already pinned.
// The first pin wins: a namespace's version is fixed at first touch and never revised,
// so repeated serializations of the same RWSet agree.
//
// The version is read from _meta at the moment the namespace enters the RWSet, exactly
// as GetState reads a key's version when it enters the read set. Nothing is cached
// between RWSets, so a namespace policy update is picked up by the next transaction.
//
// The lookup runs without holding r.mu, so a slow query service cannot stall unrelated
// operations on this RWSet.
func (r *rwSetWrapper) pinNamespace(ctx context.Context, ns vstore.Namespace) error {
	r.mu.Lock()
	_, pinned := r.nsVersions[ns]
	r.mu.Unlock()
	if pinned {
		return nil
	}

	version, err := r.v.namespaceVersion(ctx, ns)
	if err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.pinNamespaceVersionLocked(ns, version)
	return nil
}

// pinNamespaceVersionLocked records version for ns unless a version is already pinned.
func (r *rwSetWrapper) pinNamespaceVersionLocked(ns vstore.Namespace, version fdriver.RawVersion) {
	if _, pinned := r.nsVersions[ns]; !pinned {
		r.nsVersions[ns] = version
	}
}

// namespaceVersion reads the version of ns from the _meta namespace. A namespace with no
// _meta entry is reported as version 0, matching how an unregistered namespace has always
// been serialized.
func (v *Vault) namespaceVersion(ctx context.Context, ns vstore.Namespace) (fdriver.RawVersion, error) {
	states, err := v.queryService.GetStates(ctx, map[vstore.Namespace][]vstore.PKey{
		metaNamespace: {ns},
	})
	if err != nil {
		return nil, errors.Wrapf(err, "failed to query %s version for namespace %s", metaNamespace, ns)
	}
	if state, ok := states[metaNamespace][ns]; ok {
		return state.Version, nil
	}
	return MarshalVersion(0), nil
}

// IsClosed returns whether this RWSet has been closed. Always returns false
// as RWSets in this implementation are not explicitly closed.
func (*rwSetWrapper) IsClosed() bool {
	return false
}

// AddReadAt adds a read dependency for the given namespace, key, and version to the read set.
func (r *rwSetWrapper) AddReadAt(ctx context.Context, ns vstore.Namespace, key string, version fdriver.RawVersion) error {
	if err := r.pinNamespace(ctx, ns); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rws.ReadSet.Add(ns, key, version)
	r.cachedBytes = nil
	return nil
}

// SetState sets the value for the given namespace and key in the write set.
func (r *rwSetWrapper) SetState(ctx context.Context, namespace vstore.Namespace, key vstore.PKey, value vstore.RawValue) error {
	if err := r.pinNamespace(ctx, namespace); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	err := r.rws.WriteSet.Add(namespace, key, value)
	r.cachedBytes = nil
	return err
}

// stateOpt returns the single option of opts, or FromBoth if there is none.
func stateOpt(opts []fdriver.GetStateOpt) (fdriver.GetStateOpt, error) {
	switch len(opts) {
	case 0:
		return fdriver.FromBoth, nil
	case 1:
		switch opts[0] {
		case fdriver.FromStorage, fdriver.FromIntermediate, fdriver.FromBoth:
			return opts[0], nil
		}
		return 0, errors.Errorf("invalid get option [%v]", opts[0])
	default:
		return 0, errors.Errorf("a single getoption is supported, %d provided", len(opts))
	}
}

// GetState retrieves the state for a given namespace and key. With no option or
// FromBoth it checks the local write set first and then queries the remote storage;
// FromIntermediate reads only the write set, FromStorage only the remote storage. It
// returns an error for more than one option.
//
// The write-set check, the remote query and the read-set update are three separate
// critical sections, not one atomic operation. A SetState for the same key that lands in
// between makes this method record a read even though the key is now locally written, and
// Marshal turns a key that is both read and written into a ReadWrite — a version-
// conditional write the caller never asked for, which the committer invalidates on any
// concurrent ledger update. Do not simulate one RWSet from multiple goroutines.
//
// A key that does not exist is recorded as a read with a nil version, which requires the
// key to still be absent when the transaction commits. Without it, a transaction that
// checks a key is free before creating it could not detect a concurrent creation.
//
// A key already in the read set must still be at the recorded version, or still be absent
// if it was absent then. If a commit changed it since, GetState returns an error: the
// caller acted on the earlier value, and replacing the recorded version would let a
// simulation built on stale data pass the committer's version check.
func (r *rwSetWrapper) GetState(ctx context.Context, namespace vstore.Namespace, key vstore.PKey, opts ...fdriver.GetStateOpt) (vstore.RawValue, error) {
	opt, err := stateOpt(opts)
	if err != nil {
		return nil, err
	}
	if opt != fdriver.FromStorage {
		r.mu.Lock()
		val, exists := r.rws.Writes[namespace][key]
		r.mu.Unlock()
		if exists {
			return val, nil
		}
	}
	if opt == fdriver.FromIntermediate {
		return nil, nil
	}

	// Query from storage via QueryService
	vaultValue, err := r.v.queryService.GetState(ctx, namespace, key)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to get state for namespace=%s, key=%s", namespace, key)
	}
	var value vstore.RawValue
	var version fdriver.RawVersion // nil for a key that does not exist
	if vaultValue != nil {
		value, version = vaultValue.Raw, vaultValue.Version
	}

	// Add to read set, pinning the namespace version alongside the key's read version.
	if err := r.pinNamespace(ctx, namespace); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if recorded, ok := r.rws.ReadSet.Get(namespace, key); ok {
		if !bytes.Equal(recorded, version) {
			return nil, errors.Errorf("invalid read [%s:%s]: previously read at version [%x], now at version [%x]", namespace, key, recorded, version)
		}
		return value, nil
	}
	r.rws.ReadSet.Add(namespace, key, version)
	r.cachedBytes = nil

	return value, nil
}

// GetDirectState accesses the state directly from the QueryService without checking the RWSet.
// This allows accessing the query executor while having an RWSet open, avoiding nested locks.
func (r *rwSetWrapper) GetDirectState(ctx context.Context, namespace vstore.Namespace, key vstore.PKey) (vstore.RawValue, error) {
	vaultValue, err := r.v.queryService.GetState(ctx, namespace, key)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to get direct state for namespace=%s, key=%s", namespace, key)
	}
	if vaultValue == nil {
		return nil, nil
	}
	return vaultValue.Raw, nil
}

// DeleteState marks a key for deletion by adding a nil value to the write set.
func (r *rwSetWrapper) DeleteState(ctx context.Context, namespace vstore.Namespace, key vstore.PKey) error {
	if err := r.pinNamespace(ctx, namespace); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	err := r.rws.WriteSet.Add(namespace, key, nil)
	r.cachedBytes = nil
	return err
}

// GetStateMetadata retrieves metadata for a given namespace and key. It reads
// the local metadata writes and the field-mapping store as GetState reads the
// write set and the remote storage, and returns nil if neither has it.
func (r *rwSetWrapper) GetStateMetadata(ctx context.Context, namespace vstore.Namespace, key vstore.PKey, opts ...fdriver.GetStateOpt) (vstore.Metadata, error) {
	opt, err := stateOpt(opts)
	if err != nil {
		return nil, err
	}
	if opt != fdriver.FromStorage {
		r.mu.Lock()
		meta, exists := r.rws.MetaWrites[namespace][key]
		r.mu.Unlock()
		if exists {
			return meta, nil
		}
	}
	if opt == fdriver.FromIntermediate || r.v.mds == nil {
		return nil, nil
	}

	// Fall back to the hash-hiding field-mapping store: resolve the committed on-ledger
	// value, key by its sha256 digest, and return the stored {fieldMappingKey: mapping}
	// so getFieldMapping finds meta[fieldMappingKey] exactly as on Fabric.
	committed, err := r.v.queryService.GetState(ctx, namespace, key)
	if err != nil {
		return nil, errors.Wrapf(err, "failed getting committed state for namespace=%s, key=%s", namespace, key)
	}
	if committed == nil || len(committed.Raw) == 0 {
		return nil, nil
	}
	// Transaction.persistFieldMappings in internal/chaguar/transaction stores the
	// mapping under the same SHA-256. Changing the hash orphans the stored rows
	// unless a migration rewrites them.
	digest := sha256.Sum256(committed.Raw)
	// GetFieldMapping returns an error both on a genuine failure and on a miss (the
	// underlying KVS read returns no row and unmarshalling the empty result fails) -
	// see the comment on mds.GetFieldMapping. Callers must treat any error here as "no
	// mapping", matching mds.LoadTransient's identical miss behaviour.
	fm, err := r.v.mds.GetFieldMapping(ctx, namespace, key, digest[:])
	if err != nil {
		logger.Debugf("no field mapping for namespace=%s, key=%s: %s", namespace, key, err)
		return nil, nil
	}
	if len(fm) == 0 {
		return nil, nil
	}
	return vstore.Metadata(fm), nil
}

// SetStateMetadata sets metadata for a given namespace and key in the metadata write set.
func (r *rwSetWrapper) SetStateMetadata(ctx context.Context, namespace vstore.Namespace, key vstore.PKey, metadata vstore.Metadata) error {
	if err := r.pinNamespace(ctx, namespace); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	err := r.rws.MetaWriteSet.Add(namespace, key, metadata)
	r.cachedBytes = nil
	return err
}

// GetReadKeyAt returns the key of the i-th read in the specified namespace.
// Returns an error if the index is out of bounds.
func (r *rwSetWrapper) GetReadKeyAt(ns vstore.Namespace, i int) (vstore.PKey, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key, ok := r.rws.ReadSet.GetAt(ns, i)
	if !ok {
		return "", errors.Errorf("index %d out of bounds for namespace %s", i, ns)
	}
	return key, nil
}

// GetReadVersion returns the version at which the key is read in the specified namespace.
// Returns an error if the key is not read.
func (r *rwSetWrapper) GetReadVersion(ns vstore.Namespace, key vstore.PKey) (fdriver.RawVersion, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	version, ok := r.rws.ReadSet.Get(ns, key)
	if !ok {
		return nil, errors.Errorf("no read of key %s for namespace %s", key, ns)
	}
	return version, nil
}

// GetReadAt returns the i-th read (key, value) in the specified namespace.
// The value is loaded from the QueryService. Returns an error if the index is out of bounds,
// if the value cannot be retrieved, or if the committed version of the key differs from the
// version of the read.
func (r *rwSetWrapper) GetReadAt(ctx context.Context, ns vstore.Namespace, i int) (vstore.PKey, vstore.RawValue, error) {
	key, err := r.GetReadKeyAt(ns, i)
	if err != nil {
		return "", nil, err
	}

	vaultValue, err := r.v.queryService.GetState(ctx, ns, key)
	if err != nil {
		return "", nil, errors.Wrapf(err, "failed to get read at index %d for namespace=%s", i, ns)
	}
	var value vstore.RawValue
	var version fdriver.RawVersion // nil for a key that does not exist
	if vaultValue != nil {
		value, version = vaultValue.Raw, vaultValue.Version
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if recorded, _ := r.rws.ReadSet.Get(ns, key); !bytes.Equal(recorded, version) {
		return "", nil, errors.Errorf("invalid read [%s:%s]: read at version [%x], committed at version [%x]", ns, key, recorded, version)
	}
	return key, value, nil
}

// GetWriteAt returns the i-th write (key, value) in the specified namespace.
// Returns an error if the index is out of bounds.
func (r *rwSetWrapper) GetWriteAt(ns vstore.Namespace, i int) (vstore.PKey, vstore.RawValue, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key, ok := r.rws.WriteSet.GetAt(ns, i)
	if !ok {
		return "", nil, errors.Errorf("index %d out of bounds for namespace %s", i, ns)
	}
	value := r.rws.Writes[ns][key]
	return key, value, nil
}

// NumReads returns the number of reads in the specified namespace.
func (r *rwSetWrapper) NumReads(ns vstore.Namespace) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.rws.Reads[ns])
}

// NumWrites returns the number of writes in the specified namespace.
func (r *rwSetWrapper) NumWrites(ns vstore.Namespace) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.rws.Writes[ns])
}

// Namespaces returns all namespace labels present in this RWSet (reads, writes, or metadata).
func (r *rwSetWrapper) Namespaces() []vstore.Namespace {
	r.mu.Lock()
	defer r.mu.Unlock()

	nss := make(map[vstore.Namespace]struct{})
	for ns := range r.rws.Reads {
		nss[ns] = struct{}{}
	}
	for ns := range r.rws.Writes {
		nss[ns] = struct{}{}
	}
	for ns := range r.rws.MetaWrites {
		nss[ns] = struct{}{}
	}
	return slices.Collect(maps.Keys(nss))
}

// Bytes serializes this RWSet to bytes in Chaguar protobuf format.
//
// Serialization is a pure function of RWSet state: namespace versions were resolved when
// each namespace was first touched, so Bytes() performs no network I/O and repeated calls
// return identical bytes. That matters because the endorsement digest covers NsVersion,
// and the endorsement flow serializes the same RWSet once per endorsing party.
//
// The result is memoized. The inputs cannot change, so the memoized bytes are the same as a
// fresh serialization.
func (r *rwSetWrapper) Bytes() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.cachedBytes == nil {
		// Marshal rejects a namespace missing from nsVersions, which would mean a code path
		// mutated the RWSet without pinning a version for it.
		raw, err := r.v.marshaller.Marshal(r.txID, r.rws, r.nsVersions)
		if err != nil {
			return nil, err
		}
		r.cachedBytes = raw
	}

	return bytes.Clone(r.cachedBytes), nil
}

// Done is a no-op. The vault does not retain the ReadWriteSet.
func (*rwSetWrapper) Done() {
}

// Equals compares this RWSet with another RWSet for equality: reads, writes, metadata
// writes, and the pinned version of every namespace with reads or writes. Those versions
// are serialized as NsVersion and covered by the endorsement digest, so two RWSets that
// differ only there produce different transactions.
// If namespaces are specified, only those namespaces are compared.
// Returns an error if the RWSets are not equal or if the input is not an *rwSetWrapper.
func (r *rwSetWrapper) Equals(rws any, nss ...vstore.Namespace) error {
	other, ok := rws.(*rwSetWrapper)
	if !ok {
		return errors.Errorf("expected *rwSetWrapper, got %T", rws)
	}

	switch {
	case r == other:
		r.mu.Lock()
		defer r.mu.Unlock()
	case uintptr(unsafe.Pointer(r)) < uintptr(unsafe.Pointer(other)): //nolint:gosec // G103: pointer-address comparison for deterministic lock ordering
		r.mu.Lock()
		defer r.mu.Unlock()
		other.mu.Lock()
		defer other.mu.Unlock()
	default:
		other.mu.Lock()
		defer other.mu.Unlock()
		r.mu.Lock()
		defer r.mu.Unlock()
	}

	if err := r.rws.Reads.Equals(other.rws.Reads, nss...); err != nil {
		return errors.Wrap(err, "reads do not match")
	}
	if err := r.rws.Writes.Equals(other.rws.Writes, nss...); err != nil {
		return errors.Wrap(err, "writes do not match")
	}
	if err := r.rws.MetaWrites.Equals(other.rws.MetaWrites, nss...); err != nil {
		return errors.Wrap(err, "meta writes do not match")
	}
	// Only namespaces with reads or writes are serialized with an NsVersion. Reads and writes
	// matched above, so both RWSets hold the same such namespaces.
	serialized := slices.Concat(slices.Collect(maps.Keys(r.rws.Reads)), slices.Collect(maps.Keys(r.rws.Writes)))
	for _, ns := range serialized {
		if len(nss) > 0 && !slices.Contains(nss, ns) {
			continue
		}
		if v1, v2 := r.nsVersions[ns], other.nsVersions[ns]; !bytes.Equal(v1, v2) {
			return errors.Errorf("namespace version for [%s] does not match [%x]!=[%x]", ns, v1, v2)
		}
	}
	return nil
}

// NewRWSet creates a new empty RWSet for the given transaction ID.
// The returned wrapper owns the ReadWriteSet; the vault does not retain a reference to it.
func (v *Vault) NewRWSet(_ context.Context, txID fdriver.TxID) (fdriver.RWSet, error) {
	rws := rwset.EmptyRWSet()
	return &rwSetWrapper{
		txID:       txID,
		rws:        &rws,
		v:          v,
		nsVersions: make(map[vstore.Namespace]fdriver.RawVersion),
	}, nil
}

// NewRWSetFromBytes creates a new RWSet by deserializing it from bytes.
// The returned wrapper owns the ReadWriteSet; the vault does not retain a reference to it.
// Namespace versions are taken from the serialized transaction, so re-serializing the
// result reproduces the bytes it was built from — which is what lets an endorser sign
// over the same digest the proposer produced.
func (v *Vault) NewRWSetFromBytes(_ context.Context, txID fdriver.TxID, rwset []byte) (fdriver.RWSet, error) {
	rws, nsVersions, err := v.marshaller.RWSetFromBytes(rwset)
	if err != nil {
		return nil, errors.Wrap(err, "failed to unmarshal rwset")
	}
	return &rwSetWrapper{
		txID:       txID,
		rws:        rws,
		v:          v,
		nsVersions: nsVersions,
	}, nil
}

// Status returns the validation status of a single transaction. It delegates to Statuses so that
// the two methods answer the same question the same way: a txID the committer does not yet know is
// reported as Unknown ("not final yet") rather than as an error, which matters for callers polling
// an in-flight transaction through the public vault facade (platform/fabric/vault.go).
func (v *Vault) Status(ctx context.Context, txID fdriver.TxID) (fdriver.ValidationCode, string, error) {
	statuses, err := v.Statuses(ctx, txID)
	if err != nil {
		return fdriver.Unknown, "", errors.Wrapf(err, "failed to get transaction status for txID=%s", txID)
	}
	return statuses[0].ValidationCode, statuses[0].Message, nil
}

// Statuses returns the validation statuses for multiple transactions, resolving them from the
// remote QueryService in a single batched query. A txID that the committer does not know
// is omitted from the batched result and is reported here as Unknown
// ("not final yet"). The result preserves the order of the input txIDs. The message of a
// known transaction is the name of the committer's status, for instance ABORTED_MVCC_CONFLICT.
//
// The committer stores one status per txID, that of the first envelope carrying it, and never
// stores REJECTED_DUPLICATE_TX_ID, so a later copy of a transaction does not change its status.
func (v *Vault) Statuses(ctx context.Context, txIDs ...fdriver.TxID) ([]fdriver.TxValidationStatus, error) {
	codes, err := v.queryService.GetTransactionStatuses(ctx, txIDs)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get transaction statuses")
	}

	statuses := make([]fdriver.TxValidationStatus, len(txIDs))
	for i, txID := range txIDs {
		statuses[i] = fdriver.TxValidationStatus{
			TxID:           txID,
			ValidationCode: fdriver.Unknown, // omitted from the batched result => not final yet
		}
		if statusCode, ok := codes[txID]; ok {
			statuses[i].ValidationCode = v.mapStatusToValidationCode(statusCode)
			statuses[i].Message = committerpb.Status(statusCode).String()
		}
	}
	return statuses, nil
}

// InspectRWSet creates an ephemeral RWSet from bytes for inspection purposes.
// If namespaces are specified, only those namespaces will be included.
// The RWSet is not stored locally (ephemeral).
func (v *Vault) InspectRWSet(_ context.Context, rwset []byte, namespaces ...vstore.Namespace) (fdriver.RWSet, error) {
	rws, nsVersions, err := v.marshaller.RWSetFromBytes(rwset, namespaces...)
	if err != nil {
		return nil, errors.Wrap(err, "failed to unmarshal rwset for inspection")
	}

	// Return ephemeral RWSet (not stored in local map)
	return &rwSetWrapper{
		txID:       "", // Empty txID for ephemeral rwset
		rws:        rws,
		v:          v,
		nsVersions: nsVersions,
	}, nil
}

// Close is a no-op. The vault holds no per-transaction state to release.
func (*Vault) Close() error {
	return nil
}

// mapStatusToValidationCode converts a committerpb.Status code to a fdriver.ValidationCode.
// Maps COMMITTED to Valid, STATUS_UNSPECIFIED to Unknown, and all others to Invalid.
func (*Vault) mapStatusToValidationCode(statusCode int32) fdriver.ValidationCode {
	// Map committerpb.Status to fdriver.ValidationCode
	switch committerpb.Status(statusCode) {
	case committerpb.Status_COMMITTED:
		return fdriver.Valid
	case committerpb.Status_STATUS_UNSPECIFIED:
		return fdriver.Unknown
	default:
		return fdriver.Invalid
	}
}
