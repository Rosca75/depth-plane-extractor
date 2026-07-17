// slicer.go — 1-D k-means over the depth map and auto-k via silhouette score.
//
// Everything here is hand-rolled 1-D k-means (CLAUDE.md §6.4) — no machine
// learning dependency. This file is a SKELETON until BUILD.md Phase 3.
package main

// kMeans1D will run seeded 1-D k-means on a 20,000-value random subsample of
// the depth map, then assign every pixel to the nearest centroid. Clusters
// are ordered by DESCENDING centroid so plane 0 is always the nearest plane.
// Returns the per-pixel label map and the ordered centroids.
// TODO(BUILD.md Phase 3): implement subsampled 1-D k-means.
func kMeans1D(depth []float32, k int, seed int64) ([]int, []float64, error) {
	return nil, nil, nil
}

// silhouetteSweep will compute the silhouette score for every k in
// [kMin, kMax] on the depth subsample and return the best-scoring k plus the
// full score table. The result is a SUGGESTION — the user always has the
// final word (scores can be nearly flat, e.g. 0.685 vs 0.698).
// TODO(BUILD.md Phase 3): implement the silhouette-score sweep.
func silhouetteSweep(depth []float32, kMin, kMax int, seed int64) (int, map[int]float64, error) {
	return 0, nil, nil
}
