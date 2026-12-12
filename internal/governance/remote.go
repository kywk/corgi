// Package governance contains accounting rules independent of gateway transports.
package governance

import "math"

// FixedMicros converts minor units using the same scale as key cost alerts.
// Never admit a price whose worst-case exposure cannot fit in the ledger.
func FixedMicros(minor int64) (int64, bool) {
	const scale = 1_000_000
	if minor <= 0 || minor > math.MaxInt64/scale {
		return 0, false
	}
	return minor * scale, true
}
