/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package metrics

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Test Fix #1: Safer calculation method (Pow vs Exp/Log) - maintains exponential spacing
func TestFix1_SaferCalculation_MaintainsExponentialSpacing(t *testing.T) {
	t.Parallel()
	t.Run("Verify exponential spacing with constant ratio", func(t *testing.T) {
		t.Parallel()
		buckets := ExponentialBucketTimeRange(0, 1*time.Second, 10)

		// Calculate ratios between consecutive buckets
		var ratios []float64
		for i := 2; i < len(buckets); i++ {
			if buckets[i-1] > 0 {
				ratio := buckets[i] / buckets[i-1]
				ratios = append(ratios, ratio)
			}
		}

		// All ratios should be approximately equal (exponential spacing)
		if len(ratios) < 2 {
			t.Fatal("Not enough ratios to verify exponential spacing")
		}

		expectedRatio := ratios[0]
		for i, ratio := range ratios {
			diff := math.Abs(ratio - expectedRatio)
			if diff > 0.01 { // Allow 1% tolerance
				t.Errorf("Ratio %d: %.6f differs from expected %.6f by %.6f", i, ratio, expectedRatio, diff)
			}
		}

		t.Logf("✓ Exponential spacing confirmed: constant ratio = %.6f", expectedRatio)
		t.Logf("  Buckets: %v", buckets)
	})
}

// Test Fix #2: Guaranteed exact bucket count
func TestFix2_GuaranteedExactBucketCount(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name    string
		start   time.Duration
		end     time.Duration
		buckets int
	}{
		{"10 buckets", 0, 1 * time.Second, 10},
		{"15 buckets", 0, 5 * time.Second, 15},
		{"7 buckets", 0, 1 * time.Second, 7},
		{"2 buckets", 0, 1 * time.Second, 2},
		{"20 buckets", 0, 10 * time.Second, 20},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := ExponentialBucketTimeRange(tc.start, tc.end, tc.buckets)

			if len(result) != tc.buckets {
				t.Errorf("Expected exactly %d buckets, got %d", tc.buckets, len(result))
				t.Errorf("Buckets: %v", result)
			} else {
				t.Logf("✓ Got exactly %d buckets as requested", tc.buckets)
			}
		})
	}
}

// Test Fix #3: Independent calculation (no error accumulation)
func TestFix3_IndependentCalculation_NoErrorAccumulation(t *testing.T) {
	t.Parallel()
	t.Run("Verify monotonically increasing values", func(t *testing.T) {
		t.Parallel()
		buckets := ExponentialBucketTimeRange(0, 5*time.Second, 15)

		for i := 1; i < len(buckets); i++ {
			if buckets[i] <= buckets[i-1] {
				t.Errorf("Bucket %d (%.10f) is not greater than bucket %d (%.10f)",
					i, buckets[i], i-1, buckets[i-1])
			}
		}

		t.Logf("✓ All buckets monotonically increasing")
	})

	t.Run("Verify first and last buckets match start and end", func(t *testing.T) {
		t.Parallel()
		start := 0 * time.Second
		end := 1 * time.Second
		buckets := ExponentialBucketTimeRange(start, end, 10)

		if buckets[0] != start.Seconds() {
			t.Errorf("First bucket %.10f != start %.10f", buckets[0], start.Seconds())
		}

		// Last bucket should be close to end (within rounding)
		diff := math.Abs(buckets[len(buckets)-1] - end.Seconds())
		if diff > 0.01 {
			t.Errorf("Last bucket %.10f differs from end %.10f by %.10f",
				buckets[len(buckets)-1], end.Seconds(), diff)
		}

		t.Logf("✓ First bucket = %.10f (start)", buckets[0])
		t.Logf("✓ Last bucket = %.10f (end = %.10f)", buckets[len(buckets)-1], end.Seconds())
	})
}

// Test Fix #4: Rounding to significant digits produces clean values
func TestFix4_RoundingProducesCleanValues(t *testing.T) {
	t.Parallel()
	t.Run("Verify Prometheus output format is clean", func(t *testing.T) {
		t.Parallel()
		buckets := ExponentialBucketTimeRange(0, 1*time.Second, 10)

		for i, v := range buckets {
			// Format as Prometheus would (%g format)
			prometheusStr := fmt.Sprintf("%g", v)

			// Check for floating point issue patterns
			if len(prometheusStr) > 12 && v > 0 && v < 10 {
				t.Errorf("Bucket %d has potentially floating point issue in Prometheus output: le=\"%s\"", i, prometheusStr)
			}

			t.Logf("Bucket %d: le=\"%s\" ✓", i, prometheusStr)
		}
	})

	t.Run("Compare internal vs Prometheus representation", func(t *testing.T) {
		t.Parallel()
		buckets := ExponentialBucketTimeRange(0, 100*time.Millisecond, 10)

		t.Logf("\nInternal vs Prometheus representation:")
		for i, v := range buckets {
			internal := fmt.Sprintf("%.17g", v)
			prometheus := fmt.Sprintf("%g", v)
			t.Logf("  Bucket %d: internal=%.17g, prometheus=le=\"%s\"", i, v, prometheus)

			// Prometheus format should be shorter/cleaner
			if len(prometheus) > len(internal) {
				t.Errorf("Prometheus format longer than internal for bucket %d", i)
			}
		}
	})
}

// Test Fix #5: Edge case handling
func TestFix5_EdgeCaseHandling(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name           string
		start          time.Duration
		end            time.Duration
		buckets        int
		expectedLength int
		shouldPanic    bool
	}{
		{"Zero buckets", 0, 1 * time.Second, 0, 1, false},
		{"Negative buckets", 0, 1 * time.Second, -5, 1, false},
		{"Single bucket", 0, 1 * time.Second, 1, 1, false},
		{"Start equals end", 1 * time.Second, 1 * time.Second, 10, 1, false},
		{"Start greater than end", 5 * time.Second, 1 * time.Second, 10, 1, false},
		{"Normal case", 0, 1 * time.Second, 10, 10, false},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			defer func() {
				if r := recover(); r != nil {
					if !tc.shouldPanic {
						t.Errorf("Unexpected panic: %v", r)
					}
				}
			}()

			result := ExponentialBucketTimeRange(tc.start, tc.end, tc.buckets)

			if len(result) != tc.expectedLength {
				t.Errorf("Expected %d buckets, got %d", tc.expectedLength, len(result))
			} else {
				t.Logf("✓ Handled edge case correctly: got %d bucket(s)", len(result))
			}

			t.Logf("  Result: %v", result)
		})
	}
}

// Comprehensive test combining all fixes
func TestAllFixes_Comprehensive(t *testing.T) {
	t.Parallel()
	t.Run("10 buckets from 0 to 1 second", func(t *testing.T) {
		t.Parallel()
		buckets := ExponentialBucketTimeRange(0, 1*time.Second, 10)

		// Fix #2: Exact count
		if len(buckets) != 10 {
			t.Errorf("Expected 10 buckets, got %d", len(buckets))
		}

		// Fix #3: Monotonic
		for i := 1; i < len(buckets); i++ {
			if buckets[i] <= buckets[i-1] {
				t.Errorf("Not monotonic at index %d", i)
			}
		}

		// Fix #1: Exponential spacing
		var ratios []float64
		for i := 2; i < len(buckets); i++ {
			if buckets[i-1] > 0 {
				ratios = append(ratios, buckets[i]/buckets[i-1])
			}
		}

		if len(ratios) > 1 {
			avgRatio := ratios[0]
			for _, r := range ratios {
				if math.Abs(r-avgRatio) > 0.01 {
					t.Errorf("Ratio variance too high: %.6f vs %.6f", r, avgRatio)
				}
			}
		}

		// Fix #4: Clean Prometheus output
		for i, v := range buckets {
			prometheusStr := fmt.Sprintf("%g", v)
			if len(prometheusStr) > 12 && v > 0 && v < 10 {
				t.Errorf("Bucket %d has potentially floating point issue in the output: %s", i, prometheusStr)
			}
		}

		t.Logf("✓ All fixes verified")
		t.Logf("  Buckets: %v", buckets)
		t.Logf("  Exponential ratio: %.6f", ratios[0])
	})
}

func TestExponentialBucketTimeRangeStrictlyIncreasing(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name       string
		start, end time.Duration
		buckets    int
	}{
		{"range under 1ms", 0, 500 * time.Microsecond, 4},
		{"range just under 1ms", 0, 900 * time.Microsecond, 4},
		{"narrow range far from zero", 10 * time.Second, 10*time.Second + 5*time.Millisecond, 30},
		{"range under 1ms, 2 buckets", 0, 258439 * time.Nanosecond, 2},
		{"end on a rounding half-way point", 0, 1145235 * time.Nanosecond, 40},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bs := ExponentialBucketTimeRange(tc.start, tc.end, tc.buckets)
			t.Logf("buckets: %v", bs)
			require.LessOrEqual(t, len(bs), tc.buckets)
			require.InDelta(t, roundToSignificantDigits(tc.start.Seconds()), bs[0], 1e-12)
			require.InDelta(t, roundToSignificantDigits(tc.end.Seconds()), bs[len(bs)-1], 1e-12)
			for i := 1; i < len(bs); i++ {
				require.Greater(t, bs[i], bs[i-1], "bound %d", i)
			}
		})
	}
}
