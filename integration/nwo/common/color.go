/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package common

import "fmt"

// Color returns the ANSI color code, such as "32m", of the i-th process name nwo starts: green
// to white (32 to 37), then their bright variants (92 to 97), and again. Red (31 and 91) is left
// out, so that the lines of a healthy process do not read as errors.
func Color(i uint) string {
	code := 32 + i%12
	if code > 37 {
		code += 92 - 38
	}
	return fmt.Sprintf("%dm", code)
}

var colorIndex uint

// NextColor returns the color of the next process name.
func NextColor() string {
	color := Color(colorIndex)
	colorIndex++
	return color
}
