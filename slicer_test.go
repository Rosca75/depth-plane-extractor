// slicer_test.go — unit tests for 1-D k-means and the silhouette auto-k.
package main

import (
	"math"
	"math/rand"
	"testing"
)

// makeThreeClusterDepth builds a synthetic depth map whose values fall into
// three well-separated gaussian clusters at 0.15, 0.5 and 0.85 (σ = 0.03).
// Values are clamped to [0,1] like a real normalised depth map.
func makeThreeClusterDepth(n int, seed int64) []float32 {
	rng := rand.New(rand.NewSource(seed))
	centers := []float64{0.15, 0.5, 0.85}
	depth := make([]float32, n)
	for i := range depth {
		v := centers[i%3] + rng.NormFloat64()*0.03
		if v < 0 {
			v = 0
		}
		if v > 1 {
			v = 1
		}
		depth[i] = float32(v)
	}
	return depth
}

// TestKMeansFindsClusters: k-means with k=3 must recover the three cluster
// centres to within a few σ.
func TestKMeansFindsClusters(t *testing.T) {
	depth := makeThreeClusterDepth(30000, 1)
	_, centroids, err := kMeans1D(depth, 3, 7)
	if err != nil {
		t.Fatalf("kMeans1D: %v", err)
	}
	// Centroids are ordered descending (plane 0 = nearest), so the expected
	// values are the cluster centres in reverse.
	want := []float64{0.85, 0.5, 0.15}
	for i, c := range centroids {
		if math.Abs(c-want[i]) > 0.05 {
			t.Errorf("centroid[%d] = %f, want ≈ %f", i, c, want[i])
		}
	}
}

// TestKMeansOrdering: plane 0 must always be the NEAREST plane, i.e. the one
// with the highest depth values (§6.4).
func TestKMeansOrdering(t *testing.T) {
	depth := makeThreeClusterDepth(30000, 2)
	labels, centroids, err := kMeans1D(depth, 3, 7)
	if err != nil {
		t.Fatalf("kMeans1D: %v", err)
	}
	// Centroids strictly descending.
	for i := 1; i < len(centroids); i++ {
		if centroids[i] >= centroids[i-1] {
			t.Fatalf("centroids not descending: %v", centroids)
		}
	}
	// Every pixel labelled 0 must be deeper (closer, higher value) than every
	// pixel labelled 2 — check via per-plane means.
	stats := planeStats(depth, labels, 3)
	if !(stats[0].MeanDepth > stats[1].MeanDepth && stats[1].MeanDepth > stats[2].MeanDepth) {
		t.Errorf("plane mean depths not descending: %+v", stats)
	}
	// Pixel shares must sum to 1 (every pixel belongs to exactly one plane).
	sum := stats[0].PixelShare + stats[1].PixelShare + stats[2].PixelShare
	if math.Abs(sum-1) > 1e-9 {
		t.Errorf("pixel shares sum to %f, want 1", sum)
	}
}

// TestKMeansDeterminism: the same depth map and seed must give bit-identical
// labels and centroids on every run (§6.4 — seeded, reproducible).
func TestKMeansDeterminism(t *testing.T) {
	depth := makeThreeClusterDepth(25000, 3)
	labels1, cents1, _ := kMeans1D(depth, 4, 99)
	labels2, cents2, _ := kMeans1D(depth, 4, 99)
	for i := range cents1 {
		if cents1[i] != cents2[i] {
			t.Fatalf("centroids differ between runs: %v vs %v", cents1, cents2)
		}
	}
	for i := range labels1 {
		if labels1[i] != labels2[i] {
			t.Fatalf("labels differ at %d: %d vs %d", i, labels1[i], labels2[i])
		}
	}
}

// TestAutoKPicksThree: on three well-separated clusters the silhouette sweep
// must suggest k=3 and return a score for every candidate.
func TestAutoKPicksThree(t *testing.T) {
	depth := makeThreeClusterDepth(30000, 4)
	bestK, scores, err := silhouetteSweep(depth, 2, 6, 7)
	if err != nil {
		t.Fatalf("silhouetteSweep: %v", err)
	}
	if bestK != 3 {
		t.Errorf("bestK = %d, want 3 (scores: %v)", bestK, scores)
	}
	for k := 2; k <= 6; k++ {
		s, ok := scores[k]
		if !ok {
			t.Errorf("missing score for k=%d", k)
		}
		if s < -1 || s > 1 {
			t.Errorf("score[%d] = %f out of [-1,1]", k, s)
		}
	}
}

// TestKMeansErrors: empty depth map and invalid k must error, not panic.
func TestKMeansErrors(t *testing.T) {
	if _, _, err := kMeans1D(nil, 3, 7); err == nil {
		t.Error("expected error for empty depth map")
	}
	if _, _, err := kMeans1D([]float32{0.5}, 0, 7); err == nil {
		t.Error("expected error for k=0")
	}
	if _, _, err := silhouetteSweep(nil, 2, 6, 7); err == nil {
		t.Error("expected error for empty depth map in sweep")
	}
}
