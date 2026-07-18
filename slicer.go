// slicer.go — 1-D k-means over the depth map and auto-k via silhouette score.
//
// Everything here is hand-rolled 1-D k-means (CLAUDE.md §6.4) — no machine
// learning dependency. The algorithm is exactly the one validated in the
// Python notebook:
//
//  1. take a SEEDED random subsample of 20,000 depth values (reproducible),
//  2. run k-means (k-means++ initialisation) on the subsample to convergence,
//  3. assign EVERY working-copy pixel to its nearest centroid,
//  4. order clusters by DESCENDING centroid so plane 0 = nearest to camera
//     (depth values are in [0,1] with 1 = closest).
package main

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
)

// subsampleSize is the validated subsample size for k-means and the
// silhouette sweep (CLAUDE.md §6.4) — big enough to be stable, small enough
// that slicing stays in the ~50 ms budget.
const subsampleSize = 20000

// k-means convergence parameters (BUILD.md Phase 2): stop when no centroid
// moved more than convergeEps, or after maxKMeansIters iterations.
const (
	convergeEps    = 1e-4
	maxKMeansIters = 50
)

// subsampleDepth draws min(subsampleSize, len(depth)) values from the depth
// map using a seeded RNG, so the same image + seed always produces the same
// subsample (and therefore the same planes — reproducibility is a §6.4
// requirement).
func subsampleDepth(depth []float32, seed int64) []float64 {
	rng := rand.New(rand.NewSource(seed))
	n := len(depth)
	count := subsampleSize
	if n < count {
		count = n
	}
	sample := make([]float64, count)
	for i := 0; i < count; i++ {
		// Independent uniform draws (sampling WITH replacement) — for
		// n >> 20,000 this is statistically equivalent to a shuffle-take
		// and much cheaper than shuffling millions of indices.
		sample[i] = float64(depth[rng.Intn(n)])
	}
	return sample
}

// kMeansPlusPlusInit picks k initial centroids from the sample with the
// k-means++ strategy: the first centroid is uniform-random, each further one
// is drawn with probability proportional to its squared distance to the
// nearest already-chosen centroid. This spreads the starting points across
// the value range and makes convergence fast and reliable.
func kMeansPlusPlusInit(sample []float64, k int, rng *rand.Rand) []float64 {
	centroids := make([]float64, 0, k)
	centroids = append(centroids, sample[rng.Intn(len(sample))])

	// dist2[i] tracks the squared distance of sample[i] to its nearest
	// chosen centroid; updated incrementally as centroids are added.
	dist2 := make([]float64, len(sample))
	for i, v := range sample {
		d := v - centroids[0]
		dist2[i] = d * d
	}

	for len(centroids) < k {
		// Draw the next centroid ∝ dist2 (a weighted roulette wheel).
		var total float64
		for _, d := range dist2 {
			total += d
		}
		if total == 0 {
			// All remaining points coincide with a centroid (e.g. a flat
			// depth map) — any duplicate pick is as good as another.
			centroids = append(centroids, sample[rng.Intn(len(sample))])
			continue
		}
		target := rng.Float64() * total
		idx := 0
		for i, d := range dist2 {
			target -= d
			if target <= 0 {
				idx = i
				break
			}
		}
		c := sample[idx]
		centroids = append(centroids, c)

		// Update nearest-centroid distances with the new centroid.
		for i, v := range sample {
			d := (v - c) * (v - c)
			if d < dist2[i] {
				dist2[i] = d
			}
		}
	}
	return centroids
}

// nearestCentroid returns the index of the centroid closest to v.
// In 1-D a linear scan over k ≤ 6 centroids beats anything cleverer.
func nearestCentroid(v float64, centroids []float64) int {
	best, bestDist := 0, math.Abs(v-centroids[0])
	for i := 1; i < len(centroids); i++ {
		if d := math.Abs(v - centroids[i]); d < bestDist {
			best, bestDist = i, d
		}
	}
	return best
}

// kMeansOnSample runs Lloyd's algorithm on the 1-D subsample and returns the
// converged centroids (unordered).
func kMeansOnSample(sample []float64, k int, rng *rand.Rand) []float64 {
	centroids := kMeansPlusPlusInit(sample, k, rng)

	for iter := 0; iter < maxKMeansIters; iter++ {
		// Assignment step: accumulate the sum and count per cluster instead
		// of materialising an assignment array — all we need are the means.
		sums := make([]float64, k)
		counts := make([]int, k)
		for _, v := range sample {
			c := nearestCentroid(v, centroids)
			sums[c] += v
			counts[c]++
		}

		// Update step: move each centroid to the mean of its cluster.
		// A cluster that lost every point keeps its old position.
		maxMove := 0.0
		for i := 0; i < k; i++ {
			if counts[i] == 0 {
				continue
			}
			newC := sums[i] / float64(counts[i])
			if move := math.Abs(newC - centroids[i]); move > maxMove {
				maxMove = move
			}
			centroids[i] = newC
		}
		if maxMove < convergeEps {
			break // converged
		}
	}
	return centroids
}

// kMeans1D is the full §6.4 slicing routine: subsampled seeded k-means, then
// a full pass labelling every pixel. Returns the per-pixel label map (plane
// indices) and the centroids ordered DESCENDING (plane 0 = nearest, because
// higher depth value = closer to camera).
func kMeans1D(depth []float32, k int, seed int64) ([]uint8, []float64, error) {
	if len(depth) == 0 {
		return nil, nil, fmt.Errorf("no depth map available — load an image first")
	}
	if k < 1 {
		return nil, nil, fmt.Errorf("plane count must be at least 1, got %d", k)
	}

	sample := subsampleDepth(depth, seed)
	rng := rand.New(rand.NewSource(seed)) // separate RNG stream for init draws
	centroids := kMeansOnSample(sample, k, rng)

	// Order clusters by DESCENDING centroid: plane 0 = highest depth value =
	// nearest to the camera (§6.4). sort.Sort with a reverse comparator.
	sort.Sort(sort.Reverse(sort.Float64Slice(centroids)))

	// Full pass: label every working-copy pixel with its nearest centroid.
	// Because the centroids are sorted, labels come out already plane-ordered.
	// Stored as uint8 (k ≤ 12): a quarter the memory of int, which matters
	// when the label map is upscaled to full resolution at export time.
	labels := make([]uint8, len(depth))
	parallelFor(len(depth), func(i0, i1 int) {
		for i := i0; i < i1; i++ {
			labels[i] = uint8(nearestCentroid(float64(depth[i]), centroids))
		}
	})
	return labels, centroids, nil
}

// planeStats computes the per-plane metadata the UI shows on the chips:
// mean depth (from the actual pixels, not the centroid) and pixel share.
func planeStats(depth []float32, labels []uint8, k int) []PlaneInfo {
	sums := make([]float64, k)
	counts := make([]int, k)
	for i, lbl := range labels {
		sums[lbl] += float64(depth[i])
		counts[lbl]++
	}
	total := float64(len(labels))
	planes := make([]PlaneInfo, k)
	for i := 0; i < k; i++ {
		mean := 0.0
		if counts[i] > 0 {
			mean = sums[i] / float64(counts[i])
		}
		planes[i] = PlaneInfo{
			ID:         i,
			MeanDepth:  mean,
			PixelShare: float64(counts[i]) / total,
		}
	}
	return planes
}

// ---------------------------------------------------------------------------
// Auto-k — simplified silhouette score sweep
// ---------------------------------------------------------------------------
//
// The classic silhouette score compares, for every point, the mean distance
// to its OWN cluster's points (a) against the mean distance to the nearest
// OTHER cluster's points (b): s = (b - a) / max(a, b).
//
// Computing that exactly is O(n²). We use the standard SIMPLIFIED silhouette
// instead (BUILD.md Phase 2 allows this explicitly): a = distance to own
// CENTROID, b = distance to nearest other CENTROID. In 1-D with compact
// clusters this tracks the exact score closely, and it is O(n·k) — fast
// enough to sweep every candidate k in a few milliseconds.

// simplifiedSilhouette scores one clustering of the sample against the given
// centroids. Returns a value in [-1, 1]; higher = better separated clusters.
func simplifiedSilhouette(sample []float64, centroids []float64) float64 {
	var total float64
	for _, v := range sample {
		// a = distance to own centroid; b = distance to the runner-up.
		own := nearestCentroid(v, centroids)
		a := math.Abs(v - centroids[own])
		b := math.Inf(1)
		for i, c := range centroids {
			if i == own {
				continue
			}
			if d := math.Abs(v - c); d < b {
				b = d
			}
		}
		if maxAB := math.Max(a, b); maxAB > 0 {
			total += (b - a) / maxAB
		}
		// a == b == 0 (point exactly on two coinciding centroids)
		// contributes 0, which the sum already does implicitly.
	}
	return total / float64(len(sample))
}

// silhouetteSweep runs k-means for every k in [kMin, kMax] on the subsample
// and scores each clustering with the simplified silhouette. It returns the
// best-scoring k plus the FULL score table so the UI can show how close the
// call was — scores can be nearly flat (validated: 0.685 vs 0.698) and the
// user always has the final word (§6.5).
func silhouetteSweep(depth []float32, kMin, kMax int, seed int64) (int, map[int]float64, error) {
	if len(depth) == 0 {
		return 0, nil, fmt.Errorf("no depth map available — load an image first")
	}
	if kMin < 2 || kMax < kMin {
		return 0, nil, fmt.Errorf("invalid k range [%d, %d]", kMin, kMax)
	}

	sample := subsampleDepth(depth, seed)
	scores := make(map[int]float64, kMax-kMin+1)
	bestK, bestScore := kMin, math.Inf(-1)

	for k := kMin; k <= kMax; k++ {
		// Fresh RNG per k so a given (seed, k) pair is fully reproducible
		// regardless of which other k values were swept before it.
		rng := rand.New(rand.NewSource(seed + int64(k)))
		centroids := kMeansOnSample(sample, k, rng)
		score := simplifiedSilhouette(sample, centroids)
		scores[k] = score
		if score > bestScore {
			bestK, bestScore = k, score
		}
	}
	return bestK, scores, nil
}
