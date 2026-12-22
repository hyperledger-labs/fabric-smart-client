/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"strings"
	"unicode/utf8"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

const (
	minUnicodeRuneValue   rune = 0            // U+0000
	maxUnicodeRuneValue   rune = utf8.MaxRune // U+10FFFF - maximum (and unallocated) code point
	compositeKeyNamespace      = "\x00"
)

// CreateCompositeKey returns the composite key of objectType and attributes, in the
// encoding of the Fabric chaincode shim. It returns an error if objectType or an
// attribute is not valid UTF-8 or contains U+0000 or U+10FFFF.
func CreateCompositeKey(objectType string, attributes []string) (string, error) {
	if err := validateCompositeKeyAttribute(objectType); err != nil {
		return "", err
	}
	var sb strings.Builder
	sb.WriteString(compositeKeyNamespace)
	sb.WriteString(objectType)
	sb.WriteRune(minUnicodeRuneValue)
	for _, att := range attributes {
		if err := validateCompositeKeyAttribute(att); err != nil {
			return "", err
		}
		sb.WriteString(att)
		sb.WriteRune(minUnicodeRuneValue)
	}
	return sb.String(), nil
}

// CreateRangeKeysForPartialCompositeKey returns the start and end keys of a range scan
// that covers every composite key beginning with the given objectType and attributes.
func CreateRangeKeysForPartialCompositeKey(objectType string, attributes []string) (startKey, endKey string, err error) {
	startKey, err = CreateCompositeKey(objectType, attributes)
	if err != nil {
		return "", "", err
	}
	return startKey, startKey + string(maxUnicodeRuneValue), nil
}

// SplitCompositeKey splits a composite key built by CreateCompositeKey into its
// objectType and attributes. It returns an error if compositeKey does not start with
// the composite key prefix or contains no separator. Like the Fabric chaincode shim,
// it ignores any text after the last separator.
func SplitCompositeKey(compositeKey string) (string, []string, error) {
	if !IsCompositeKey(compositeKey) {
		return "", nil, errors.Errorf("not a composite key: [%x]", compositeKey)
	}
	componentIndex := 1
	var components []string
	for i := 1; i < len(compositeKey); i++ {
		if rune(compositeKey[i]) == minUnicodeRuneValue {
			components = append(components, compositeKey[componentIndex:i])
			componentIndex = i + 1
		}
	}
	if len(components) == 0 {
		return "", nil, errors.Errorf("not a composite key: [%x]", compositeKey)
	}
	return components[0], components[1:], nil
}

// IsCompositeKey reports whether key starts with the composite key namespace prefix.
func IsCompositeKey(key string) bool {
	return strings.HasPrefix(key, compositeKeyNamespace)
}

func validateCompositeKeyAttribute(str string) error {
	if !utf8.ValidString(str) {
		return errors.Errorf("not a valid utf8 string: [%x]", str)
	}
	for index, runeValue := range str {
		if runeValue == minUnicodeRuneValue || runeValue == maxUnicodeRuneValue {
			return errors.Errorf(`input contain unicode %#U starting at position [%d]. %#U and %#U are not allowed in the input attribute of a composite key`,
				runeValue, index, minUnicodeRuneValue, maxUnicodeRuneValue)
		}
	}
	return nil
}
