package main

import (
	"math"
	"testing"
)

func TestBlockBootstrapMeanDiffDeterministic(t *testing.T) {
	d := make([]float64, 40)
	for i := range d {
		if i%2 == 0 {
			d[i] = 1
		}
	}
	m1, lo1, hi1, p1 := blockBootstrapMeanDiff(d, 1000, 3, 42)
	m2, lo2, hi2, p2 := blockBootstrapMeanDiff(d, 1000, 3, 42)
	if m1 != m2 || lo1 != lo2 || hi1 != hi2 || p1 != p2 {
		t.Fatalf("fixed seed should be reproducible")
	}
	if math.Abs(m1-0.5) > 1e-9 || lo1 > m1 || hi1 < m1 || p1 < 0 || p1 > 1 {
		t.Fatalf("unexpected bootstrap result: mean=%v CI=[%v,%v] p=%v", m1, lo1, hi1, p1)
	}
}

func TestBlockBootstrapMeanDiffZero(t *testing.T) {
	d := make([]float64, 40)
	m, lo, hi, p := blockBootstrapMeanDiff(d, 500, 5, 7)
	if m != 0 || lo != 0 || hi != 0 || p != 1 {
		t.Fatalf("zero differences should remain zero, got %v [%v,%v] p=%v", m, lo, hi, p)
	}
}
