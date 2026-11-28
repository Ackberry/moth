package routing

import "math"

// DistanceMeters is the great-circle distance between two WGS84 points.
func DistanceMeters(lon1, lat1, lon2, lat2 float64) float64 {
	const earth = 6371000.0
	p1 := lat1 * math.Pi / 180
	p2 := lat2 * math.Pi / 180
	dLat := (lat2 - lat1) * math.Pi / 180
	dLon := (lon2 - lon1) * math.Pi / 180
	a := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(p1)*math.Cos(p2)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * earth * math.Asin(math.Min(1, math.Sqrt(a)))
}

// PolylineDistanceMeters is the shortest distance from a point to a polyline.
// Vertices are [lon, lat].
func PolylineDistanceMeters(lon, lat float64, paths [][][2]float64) float64 {
	best := math.Inf(1)
	for _, path := range paths {
		for i := 0; i+1 < len(path); i++ {
			d := segmentDistance(lon, lat, path[i][0], path[i][1], path[i+1][0], path[i+1][1])
			if d < best {
				best = d
			}
		}
		if len(path) == 1 {
			d := DistanceMeters(lon, lat, path[0][0], path[0][1])
			if d < best {
				best = d
			}
		}
	}
	return best
}

func segmentDistance(lon, lat, lonA, latA, lonB, latB float64) float64 {
	ax, ay := localXY(lonA, latA, lon, lat)
	bx, by := localXY(lonB, latB, lon, lat)
	abx, aby := bx-ax, by-ay
	den := abx*abx + aby*aby
	t := 0.0
	if den > 0 {
		// Project the origin (the query point) onto AB.
		t = (-ax*abx + -ay*aby) / den
		if t < 0 {
			t = 0
		} else if t > 1 {
			t = 1
		}
	}
	px, py := ax+t*abx, ay+t*aby
	return math.Hypot(px, py)
}

func localXY(lon, lat, lon0, lat0 float64) (x, y float64) {
	const earth = 6371000.0
	lat0r := lat0 * math.Pi / 180
	x = (lon - lon0) * math.Pi / 180 * earth * math.Cos(lat0r)
	y = (lat - lat0) * math.Pi / 180 * earth
	return x, y
}
