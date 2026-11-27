package main

import (
	"math"
	"math/rand"
	"sort"
	"strconv"
	"testing"
)

func makeCycleTestDraws(n int) []Draw {
	r := rand.New(rand.NewSource(314159))
	out := make([]Draw, n)
	for i := 0; i < n; i++ {
		p := make([]int, 33)
		for j := range p {
			p[j] = j + 1
		}
		var red [6]int
		for j := 0; j < 6; j++ {
			k := r.Intn(len(p))
			red[j] = p[k]
			p = append(p[:k], p[k+1:]...)
		}
		sort.Ints(red[:])
		out[i] = Draw{Issue: strconv.Itoa(2025000 + i), Red: red, Blue: r.Intn(16) + 1}
	}
	return out
}
func TestReliabilityWeightsNormalize(t *testing.T) {
	ds := makeCycleTestDraws(850)
	ws := []int{30, 60, 100, 200, 400, 800}
	got := reliabilityWeights(ds, ws)
	sum := 0.0
	for _, w := range ws {
		if got[w] <= 0 {
			t.Fatalf("window %d has nonpositive weight", w)
		}
		sum += got[w]
	}
	if math.Abs(sum-1) > 1e-9 {
		t.Fatalf("weights sum %.12f", sum)
	}
}
func TestFusionPicksValidAndReproducible(t *testing.T) {
	ds := makeCycleTestDraws(850)
	ws := []int{30, 60, 100, 200, 400, 800}
	a := GenerateAdaptiveFusion(ds, ws, 1500, 20261126)
	b := GenerateAdaptiveFusion(ds, ws, 1500, 20261126)
	if len(a) != 2 || len(b) != 2 {
		t.Fatalf("expected two picks, got %d/%d", len(a), len(b))
	}
	for i := range a {
		if a[i].Red != b[i].Red || a[i].Blue != b[i].Blue {
			t.Fatal("fixed seed is not reproducible")
		}
		if !validDraw(Draw{Red: a[i].Red}) || a[i].Blue < 1 || a[i].Blue > 16 {
			t.Fatalf("invalid pick: %+v", a[i])
		}
	}
	if intersectionFusion(a[0].Red, a[1].Red) > 3 {
		t.Fatal("ticket overlap exceeds 3")
	}
}
func TestCycleWindowsParse(t *testing.T) {
	got, err := parseCycleWindows("30,60,100,200,400,800,60")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 6 || got[0] != 30 || got[5] != 800 {
		t.Fatalf("unexpected windows: %v", got)
	}
}
