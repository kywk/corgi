package governance

import (
	"math"
	"testing"
)

func TestFixedMicros(t *testing.T) {
	const limit = math.MaxInt64 / 1_000_000
	for _, minor := range []int64{-1, 0, limit + 1, math.MaxInt64} {
		if _, ok := FixedMicros(minor); ok {
			t.Errorf("accepted invalid fee %d", minor)
		}
	}
	if got, ok := FixedMicros(limit); !ok || got != limit*1_000_000 {
		t.Fatalf("maximum representable fee: %d %v", got, ok)
	}
}
