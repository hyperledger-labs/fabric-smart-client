/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package metrics

import (
	"math"
	"time"
)

const (
	precision = float64(time.Millisecond)
	sigDigits = 6 // Number of significant digits for rounding bucket values
)

// ExponentialBucketTimeRange returns up to buckets strictly increasing
// histogram bucket bounds, in seconds, from start to end. The first bound is
// start and the last is end; the gaps from start to the later bounds grow by a
// roughly constant factor, so the bounds spread exponentially. The bounds are
// rounded to a few significant digits, and a bound that would not be greater
// than the one before it is dropped, so a range under a millisecond, or one too
// narrow for its distance from zero, can return fewer than buckets bounds. If
// buckets is 1 or less, or end is not after start, it returns start only; so it
// does if start and end round to the same value.
func ExponentialBucketTimeRange(start, end time.Duration, buckets int) []float64 {
	if buckets <= 1 {
		return []float64{roundToSignificantDigits(start.Seconds())}
	}

	interval := end - start
	if interval <= 0 {
		return []float64{roundToSignificantDigits(start.Seconds())}
	}

	// Calculate factor more safely using Pow instead of Exp(Log(...))
	factor := math.Pow(float64(interval)/precision, 1.0/float64(buckets-1))

	bs := make([]float64, 0, buckets)
	bs = append(bs, roundToSignificantDigits(start.Seconds()))

	// Generate up to buckets-1 additional buckets
	for i := 1; i < buckets; i++ {
		v := interval // the last bound is end, free of float truncation
		if i < buckets-1 {
			v = min(time.Duration(math.Pow(factor, float64(i))*precision), interval)
		}
		// Round to sigDigits significant digits to avoid ugly floating-point representations
		b := roundToSignificantDigits((start + v).Seconds())
		// Prometheus panics on bounds that are not strictly increasing.
		if b > bs[len(bs)-1] {
			bs = append(bs, b)
		}
	}

	return bs
}

// roundToSignificantDigits rounds a float64 to sigDigits significant digits
// This produces cleaner values for Prometheus metrics (e.g., 0.001 instead of 0.0009999999999999999)
func roundToSignificantDigits(value float64) float64 {
	if value == 0 {
		return 0
	}

	// Determine the order of magnitude
	magnitude := math.Floor(math.Log10(math.Abs(value)))

	// Calculate the scaling factor to get sigDigits significant figures
	scale := math.Pow(10, float64(sigDigits-1)-magnitude)

	// Round to significant digits
	rounded := math.Round(value*scale) / scale

	// Additional cleanup: round to remove floating-point artifacts
	// This handles cases like 0.0016681000000000001 -> 0.0016681
	if rounded != 0 {
		// Determine decimal places needed
		decimalPlaces := int(math.Max(0, float64(sigDigits-1)-magnitude))
		if decimalPlaces > 0 && decimalPlaces < 15 {
			multiplier := math.Pow(10, float64(decimalPlaces))
			rounded = math.Round(rounded*multiplier) / multiplier
		}
	}

	return rounded
}
