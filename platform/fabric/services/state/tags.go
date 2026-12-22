/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"reflect"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
)

// byteSliceType is []byte. Assignability to it is the precondition for hashing a
// field: reflect.Value.Bytes needs element kind uint8 and reflect.Value.Set needs
// assignability, and only assignability implies both. Checking the element kind alone
// admits []MyByte, which reads fine and then panics in Set.
var byteSliceType = reflect.TypeFor[[]byte]()

// A transaction's transient data carries the field mapping of a state, the
// preimages of its hash-hidden fields and, under "_root_", of the whole state,
// in one of two slots. The write slot holds the mapping of the value the
// transaction writes, and the platforms persist it when the transaction
// commits. The input slot holds the mapping of the value the transaction reads.
// Keeping the two apart lets a transaction read a hash-hidden state and write
// it again.
const (
	writeMappingType = "field_mapping"
	inputMappingType = "input_field_mapping"
)

// setFieldMapping stores mapping in the write slot of key, unless it is empty.
func (n *Namespace) setFieldMapping(namespace, key string, mapping map[string][]byte) error {
	if len(mapping) == 0 {
		logger.Debugf("setting field mapping for [%s:%s], empty, skipping", namespace, key)
		return nil
	}
	return n.setMapping(writeMappingType, namespace, key, mapping)
}

func (n *Namespace) setMapping(objectType, namespace, key string, mapping map[string][]byte) error {
	logger.Debugf("setting %s for [%s:%s]", objectType, namespace, key)
	if mapping == nil {
		mapping = map[string][]byte{} // marshals to {}, not null
	}
	for k, v := range mapping {
		logger.Debugf("setting %s for [%s:%s], entry [%s:%s]", objectType, namespace, key, k, logging.SHA256Base64(v))
	}

	raw, err := json.Marshal(mapping)
	if err != nil {
		return errors.Wrap(err, "failed marshalling mapping")
	}
	k, err := mappingKey(objectType, namespace, key)
	if err != nil {
		return errors.Wrap(err, "failed creating mapping key")
	}
	if err := n.tx.SetTransient(k, raw); err != nil {
		return errors.Wrapf(err, "failed setting %s", objectType)
	}
	logger.Debugf("setting %s for [%s:%s][%s], done", objectType, namespace, key, logging.SHA256Base64(raw))

	return nil
}

// getOutputMapping returns the field mapping of the value a transaction writes
// at key: from the write slot, or else from the metadata the transaction itself
// writes. The vault's metadata belongs to the value on the ledger.
func (n *Namespace) getOutputMapping(ctx context.Context, namespace, key string) (map[string][]byte, error) {
	mapping, err := n.transientMapping(writeMappingType, namespace, key)
	if err != nil || mapping != nil {
		return mapping, err
	}
	return n.storedMapping(ctx, namespace, key, driver.FromIntermediate)
}

// getInputMapping returns the field mapping of the value a transaction reads at
// key: from the input slot or, for a transaction from a sender that predates
// the input slot, from the write slot. Without either, and if lookInVault is
// set, it returns the mapping that the vault holds.
func (n *Namespace) getInputMapping(ctx context.Context, namespace, key string, lookInVault bool) (map[string][]byte, error) {
	for _, objectType := range []string{inputMappingType, writeMappingType} {
		mapping, err := n.transientMapping(objectType, namespace, key)
		if err != nil || mapping != nil {
			return mapping, err
		}
	}
	if !lookInVault {
		return nil, nil
	}
	return n.storedMapping(ctx, namespace, key, driver.FromBoth)
}

// transientMapping returns the mapping in the objectType slot of key, or nil if
// the transaction's transient data has none there.
func (n *Namespace) transientMapping(objectType, namespace, key string) (map[string][]byte, error) {
	k, err := mappingKey(objectType, namespace, key)
	if err != nil {
		return nil, errors.Wrap(err, "failed creating mapping key")
	}
	raw := n.tx.GetTransient(k)
	if len(raw) == 0 {
		return nil, nil
	}
	logger.Debugf("getting %s for [%s:%s], found in transient [%s]", objectType, namespace, key, logging.SHA256Base64(raw))
	return unmarshalMapping(raw)
}

// storedMapping returns the field mapping that the state metadata of key holds,
// where the platforms persist the write slot of a committed transaction.
func (n *Namespace) storedMapping(ctx context.Context, namespace, key string, from driver.GetStateOpt) (map[string][]byte, error) {
	k, err := fieldMappingKey(namespace, key)
	if err != nil {
		return nil, errors.Wrap(err, "failed creating mapping key")
	}
	rws, err := n.tx.RWSet(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "failed getting rw set")
	}
	meta, err := rws.GetStateMetadata(ctx, namespace, key, from)
	if err != nil {
		return nil, errors.Wrap(err, "failed getting metadata")
	}
	if len(meta[k]) == 0 {
		logger.Debugf("getting field mapping for [%s:%s], not found in rws", namespace, key)
		return map[string][]byte{}, nil
	}
	logger.Debugf("getting field mapping for [%s:%s], found in rws [%s]", namespace, key, logging.SHA256Base64(meta[k]))
	return unmarshalMapping(meta[k])
}

// hasHashTag reports whether t is a struct with a field tagged state:"hash".
func hasHashTag(t reflect.Type) bool {
	if t == nil || t.Kind() != reflect.Struct {
		return false
	}
	for field := range t.Fields() {
		if field.Tag.Get("state") == "hash" {
			return true
		}
	}
	return false
}

// nestedHashTag returns the name of a field tagged state:"hash" in a struct that t
// contains, through fields, pointers, slices, arrays and map values, or "" if there
// is none. The fields of t itself are not reported. Unexported and json-ignored
// fields are checked too: JSON skips them, but the Bytes of a Serializable state
// may not.
// ponytail: walks static types only, so a struct held in an interface field is not
// seen; walk values if such states turn up.
func nestedHashTag(t reflect.Type) string {
	seen := map[reflect.Type]bool{}
	var walk func(reflect.Type) string
	walk = func(t reflect.Type) string {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array || t.Kind() == reflect.Map {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct || seen[t] {
			return ""
		}
		seen[t] = true
		for field := range t.Fields() {
			if field.Tag.Get("state") == "hash" {
				return t.String() + "." + field.Name
			}
			if name := walk(field.Type); name != "" {
				return name
			}
		}
		return ""
	}
	if t.Kind() != reflect.Struct {
		return walk(t)
	}
	for field := range t.Fields() {
		if name := walk(field.Type); name != "" {
			return name
		}
	}
	return ""
}

// asPointer returns source as a single pointer to its value, so that methods with
// pointer receivers, such as Bytes, are found: a value is copied into a new
// pointer, and a pointer to a pointer is followed down to the last non-nil one.
func asPointer(source any) any {
	v := reflect.ValueOf(source)
	if !v.IsValid() {
		return source
	}
	if v.Kind() != reflect.Pointer {
		p := reflect.New(v.Type())
		p.Elem().Set(v)
		return p.Interface()
	}
	for v.Elem().Kind() == reflect.Pointer && !v.Elem().IsNil() {
		v = v.Elem()
	}
	return v.Interface()
}

// marshalTags returns the state to encode in place of source and the preimages of
// its hashed fields. A state with no state:"hash" field is returned as a single
// pointer to it (see asPointer); for a struct with such fields, or a pointer to one
// at any depth, it returns a pointer to a JSON copy of source with those fields
// replaced by their hashes. Only the state's own exported fields can be hashed: it
// returns an error if a struct nested in the state has a field tagged
// state:"hash", which would be written in the clear.
func (*Namespace) marshalTags(_ *fabric.RWSet, source any) (any, map[string][]byte, error) {
	t := reflect.TypeOf(source)
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil {
		return source, map[string][]byte{}, nil
	}
	if name := nestedHashTag(t); name != "" {
		return nil, nil, errors.Errorf("state:\"hash\" is supported only on the state's own fields, not on nested field [%s]", name)
	}
	if !hasHashTag(t) {
		return asPointer(source), map[string][]byte{}, nil
	}
	// dest: source -> dest
	dest := reflect.New(t).Interface()
	raw, err := json.Marshal(source)
	if err != nil {
		return nil, nil, err
	}
	err = json.Unmarshal(raw, dest)
	if err != nil {
		return nil, nil, err
	}

	// analyze
	v := reflect.ValueOf(dest).Elem()
	mapping := map[string][]byte{}
	for i := 0; i < t.NumField(); i++ {
		tag, ok := t.Field(i).Tag.Lookup("state")
		if ok {
			if tag == "hash" {
				// todo: sample a nonce and add it to the transient
				// replace the value with the hash
				if !t.Field(i).IsExported() {
					// JSON drops it from the copy, and reflect cannot set it.
					return nil, nil, errors.Errorf("state:\"hash\" is not supported for unexported field [%s]", t.Field(i).Name)
				}
				field := v.Field(i)
				switch field.Kind() {
				case reflect.String:
					// Hash-hiding for string fields is unimplemented: no preimage is
					// retained here, so a reader can neither recover nor verify it (see
					// unmarshalTags). Fail closed rather than emit an unrecoverable,
					// unverifiable hash. Use a []byte field for hash-hiding.
					return nil, nil, errors.Errorf("state:\"hash\" is not supported for string field [%s]; use []byte", t.Field(i).Name)
				case reflect.Slice:
					// See byteSliceType: anything else panics in Bytes or in Set below.
					if !byteSliceType.AssignableTo(field.Type()) {
						return nil, nil, errors.Errorf("state:\"hash\" is not supported for field [%s] of type [%s]; use []byte", t.Field(i).Name, field.Type())
					}
					mapping[t.Field(i).Name] = field.Bytes()

					hash := sha256.New()
					hash.Write(field.Bytes())
					h := hash.Sum(nil)
					logger.Debugf("computing hash [%s] for field [%s]", base64.StdEncoding.EncodeToString(h), t.Field(i).Name)
					field.Set(reflect.ValueOf(h))
				default:
					// Anything else would be silently left unhashed, emitting the value
					// in the clear while the caller believes it is hidden. Fail closed.
					return nil, nil, errors.Errorf("state:\"hash\" is not supported for field [%s] of kind [%s]; use []byte", t.Field(i).Name, field.Kind())
				}
			}
		}
	}
	return dest, mapping, nil
}

func (*Namespace) unmarshalTags(_ *fabric.RWSet, source any, mapping map[string][]byte) error {
	// Only a pointer can receive the decoded fields.
	v := reflect.ValueOf(source)
	if v.Kind() != reflect.Pointer {
		return nil
	}
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}
	t := v.Type()
	if !hasHashTag(t) {
		return nil
	}
	for i := 0; i < t.NumField(); i++ {
		tag, ok := t.Field(i).Tag.Lookup("state")
		if ok {
			if tag == "hash" {
				// reflect cannot set an unexported field. As in the default case below:
				// a preimage means it was hashed and cannot be restored, so fail closed;
				// without one it was skipped by a release that did not hash it, so leave
				// it, or that committed state would become unreadable.
				if !t.Field(i).IsExported() {
					if _, hashed := mapping[t.Field(i).Name]; hashed {
						return errors.Errorf("state:\"hash\" is not supported for unexported field [%s]", t.Field(i).Name)
					}
					continue
				}
				// replace the value with the hash
				field := v.Field(i)
				switch field.Kind() {
				case reflect.String:
					// Mirror marshalTags: string hash-hiding is unimplemented, so there is
					// no preimage to verify. Fail closed so a hashed string can never pass
					// unverified. Use a []byte field for hash-hiding.
					return errors.Errorf("state:\"hash\" is not supported for string field [%s]; use []byte", t.Field(i).Name)
				case reflect.Slice:
					// Mirror marshalTags. Rejecting outright is safe here: marshalTags
					// panicked on these before writing anything, so no committed state can
					// hold one.
					if !byteSliceType.AssignableTo(field.Type()) {
						return errors.Errorf("state:\"hash\" is not supported for field [%s] of type [%s]; use []byte", t.Field(i).Name, field.Type())
					}
					original, ok := mapping[t.Field(i).Name]
					if !ok {
						return errors.Errorf("mapping not found for [%s]", t.Field(i).Name)
					}

					// check hash
					hash := sha256.New()
					hash.Write(original)
					h := hash.Sum(nil)

					logger.Debugf("recomputing hash [%s] for field [%s]", base64.StdEncoding.EncodeToString(h), t.Field(i).Name)

					if !bytes.Equal(h, field.Bytes()) {
						return errors.Errorf("failed checking hash, it does not match [%s][%s!=%s]",
							t.Field(i).Name,
							base64.StdEncoding.EncodeToString(h),
							base64.StdEncoding.EncodeToString(field.Bytes()))
					}

					field.Set(reflect.ValueOf(original))
				default:
					// A preimage means the field was hashed but cannot be verified here, so
					// fail closed. Without one it was written in the clear by a release that
					// skipped this kind silently: pass it through, because rejecting it would
					// make that committed state permanently unreadable. New occurrences are
					// stopped by the matching default in marshalTags.
					if _, hashed := mapping[t.Field(i).Name]; hashed {
						return errors.Errorf("state:\"hash\" is not supported for field [%s] of kind [%s]; use []byte", t.Field(i).Name, field.Kind())
					}
				}
			}
		}
	}
	return nil
}

func unmarshalMapping(raw []byte) (map[string][]byte, error) {
	mapping := map[string][]byte{}
	if err := json.Unmarshal(raw, &mapping); err != nil {
		return nil, errors.Wrap(err, "failed unmarshalling mapping")
	}
	return mapping, nil
}

// fieldMappingKey returns the transient key of the write slot of key.
func fieldMappingKey(ns, key string) (string, error) {
	return mappingKey(writeMappingType, ns, key)
}

func mappingKey(objectType, ns, key string) (string, error) {
	prefix, attrs, err := fabric.SplitCompositeKey(key)
	if err != nil {
		return "", err
	}
	elems := append([]string{ns, prefix}, attrs...)
	return kvs.CreateCompositeKey(objectType, elems)
}
