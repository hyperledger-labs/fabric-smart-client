/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package iterators

import "math"

// Batch returns a lazy [Iterator] whose elements are slices of up to batchSize
// consecutive elements of it; the last one may be shorter, and a batchSize of zero
// puts every element into one batch. An error from it is returned in place of the
// batch being collected. Closing the returned [Iterator] closes it.
func Batch[V any](it Iterator[*V], batchSize uint32) Iterator[*[]*V] {
	batchCap := batchSize
	if batchSize == 0 {
		batchSize = math.MaxUint32
	}
	return &batched[V]{Iterator: it, batchSize: int(batchSize), batchCap: int(batchCap)}
}

type batched[V any] struct {
	Iterator[*V]
	batchSize int
	batchCap  int
}

func (b *batched[V]) Next() (*[]*V, error) {
	batch := make([]*V, 0, b.batchCap)

	for item, err := b.Iterator.Next(); ; item, err = b.Iterator.Next() {
		if err != nil {
			return nil, err
		}
		if item == nil && len(batch) == 0 {
			return nil, nil
		}
		if item == nil && len(batch) > 0 {
			return &batch, nil
		}
		batch = append(batch, item)
		if len(batch) >= b.batchSize {
			return &batch, nil
		}
	}
}
