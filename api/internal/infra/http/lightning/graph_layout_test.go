package lightninghttp

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
)

// channel-graph case 14: the pure layout helper of the SVG. The design fixes the behaviour but not
// the names: these four functions are the contract proposed in 02-tests.md. If the developer
// names them differently, only the calls below change.
//
//	layoutNodes(n int) []point                       positions in a 600x600 viewBox
//	parallelOffsets(count int) []float64             perpendicular offsets of parallel channels
//	strokeWidth(capacity, maxCapacity int64) float64 width in px
//	splitRatio(balance, capacity int64) float64      where Node1's segment ends, in [0,1]

const layoutTolerance = 0.5

func assertNear(t *testing.T, want, got point, msg string) {
	t.Helper()
	assert.InDelta(t, want.X, got.X, layoutTolerance, "%s: x", msg)
	assert.InDelta(t, want.Y, got.Y, layoutTolerance, "%s: y", msg)
}

func TestLayoutNodes_OneNodeIsAtTheCentre(t *testing.T) {
	got := layoutNodes(1)

	assert.Len(t, got, 1)
	assertNear(t, point{300, 300}, got[0], "centre")
}

func TestLayoutNodes_FourNodesAreOnTheCircle(t *testing.T) {
	got := layoutNodes(4)

	assert.Len(t, got, 4)
	// node i is at angle 2*pi*i/n - pi/2, radius 240 around (300,300): top, right, bottom, left
	assertNear(t, point{300, 60}, got[0], "node 0")
	assertNear(t, point{540, 300}, got[1], "node 1")
	assertNear(t, point{300, 540}, got[2], "node 2")
	assertNear(t, point{60, 300}, got[3], "node 3")
	for _, p := range got {
		assert.InDelta(t, 240, math.Hypot(p.X-300, p.Y-300), layoutTolerance)
	}
}

func TestLayoutNodes_NoNode(t *testing.T) {
	assert.Empty(t, layoutNodes(0))
}

func TestParallelOffsets_AreDistinctSymmetricAndCentred(t *testing.T) {
	assert.Equal(t, []float64{0}, parallelOffsets(1))
	assert.Empty(t, parallelOffsets(0))

	for _, count := range []int{2, 3, 4, 5} {
		got := parallelOffsets(count)
		assert.Len(t, got, count)
		sum := 0.0
		seen := map[float64]bool{}
		for _, o := range got {
			sum += o
			assert.False(t, seen[o], "offsets are distinct: %v", got)
			seen[o] = true
		}
		assert.InDelta(t, 0, sum, 1e-9, "centred: %v", got)
		for i := 1; i < count; i++ {
			assert.InDelta(t, 6, got[i]-got[i-1], 1e-9, "6 px steps: %v", got)
		}
	}
}

func TestStrokeWidth_GrowsWithCapacityWithinBounds(t *testing.T) {
	assert.InDelta(t, 10, strokeWidth(1000, 1000), 1e-9, "the largest capacity gets 10")
	assert.InDelta(t, 2, strokeWidth(0, 1000), 1e-9)
	assert.InDelta(t, 6, strokeWidth(500, 1000), 1e-9, "linear from 2 to 10")
	for _, c := range []int64{1, 10, 999, 1000} {
		w := strokeWidth(c, 1000)
		assert.GreaterOrEqual(t, w, 2.0)
		assert.LessOrEqual(t, w, 10.0)
	}
	assert.Less(t, strokeWidth(100, 1000), strokeWidth(200, 1000))
}

func TestStrokeWidth_ZeroCapacityDoesNotDivideByZero(t *testing.T) {
	w := strokeWidth(0, 0)

	assert.False(t, math.IsNaN(w) || math.IsInf(w, 0))
	assert.GreaterOrEqual(t, w, 2.0)
	assert.LessOrEqual(t, w, 10.0)
}

func TestSplitRatio_IsClampedToTheUnitInterval(t *testing.T) {
	assert.InDelta(t, 0.6, splitRatio(600, 1000), 1e-9)
	assert.InDelta(t, 0, splitRatio(0, 1000), 1e-9)
	assert.InDelta(t, 1, splitRatio(1000, 1000), 1e-9)
	assert.InDelta(t, 1, splitRatio(5000, 1000), 1e-9, "a balance above the capacity")
	assert.InDelta(t, 0, splitRatio(-5, 1000), 1e-9)
	assert.InDelta(t, 0, splitRatio(10, 0), 1e-9, "no capacity: no division by zero")
}
