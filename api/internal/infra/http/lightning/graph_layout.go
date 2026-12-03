package lightninghttp

import "math"

// The geometry of the channel graph SVG. It is pure: the template only prints what is computed here.
const (
	viewBoxSize   = 600.0 // the drawing area is a square of this size
	layoutRadius  = 240.0 // radius of the circle holding the nodes
	parallelStep  = 6.0   // px between two channels joining the same nodes
	strokeMin     = 2.0   // stroke width of the smallest channel
	strokeMax     = 10.0  // stroke width of the largest channel
	layoutCentreX = viewBoxSize / 2
	layoutCentreY = viewBoxSize / 2
)

type point struct{ X, Y float64 }

// layoutNodes places n nodes on a circle, the first at the top and the next ones clockwise. A
// single node sits at the centre.
func layoutNodes(n int) []point {
	if n <= 0 {
		return nil
	}
	if n == 1 {
		return []point{{layoutCentreX, layoutCentreY}}
	}
	points := make([]point, n)
	for i := range points {
		angle := 2*math.Pi*float64(i)/float64(n) - math.Pi/2
		points[i] = point{layoutCentreX + layoutRadius*math.Cos(angle), layoutCentreY + layoutRadius*math.Sin(angle)}
	}
	return points
}

// parallelOffsets gives the perpendicular offsets of count channels joining the same two nodes:
// parallelStep apart and centred on the straight line.
func parallelOffsets(count int) []float64 {
	if count <= 0 {
		return nil
	}
	offsets := make([]float64, count)
	for i := range offsets {
		offsets[i] = (float64(i) - float64(count-1)/2) * parallelStep
	}
	return offsets
}

// strokeWidth grows linearly with the capacity, from strokeMin to strokeMax for the largest one.
func strokeWidth(capacity, maxCapacity int64) float64 {
	if maxCapacity <= 0 {
		return strokeMin
	}
	return strokeMin + (strokeMax-strokeMin)*splitRatio(capacity, maxCapacity)
}

// splitRatio is the part of the capacity a balance stands for, clamped to [0,1]; it is 0 without
// capacity.
func splitRatio(balance, capacity int64) float64 {
	if capacity <= 0 || balance <= 0 {
		return 0
	}
	if balance >= capacity {
		return 1
	}
	return float64(balance) / float64(capacity)
}
