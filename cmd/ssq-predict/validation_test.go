package main

import (
	"math"
	"testing"
)

func TestRandomPortfolioHonorsUniquenessAndOverlap(t *testing.T) {
	rng := newRNG(20261126)
	tickets, err := randomPortfolio(rng, 20, 3)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for i, tk := range tickets {
		key := drawKey(tk.Red)
		if seen[key] {
			t.Fatalf("duplicate ticket %s", key)
		}
		seen[key] = true
		for j := 0; j < i; j++ {
			if overlap := repeatWithPrev(tickets[j].Red, tk.Red); overlap > 3 {
				t.Fatalf("overlap=%d exceeds 3", overlap)
			}
		}
		if tk.Blue < 1 || tk.Blue > BlueSize {
			t.Fatalf("invalid blue number %d", tk.Blue)
		}
	}
}

func TestScoreTickets(t *testing.T) {
	actual := Record{Red: Draw{1, 2, 3, 4, 5, 6}, Blue: 7}
	tickets := []Ticket{
		{Red: Draw{1, 2, 3, 10, 11, 12}, Blue: 7},
		{Red: Draw{1, 2, 20, 21, 22, 23}, Blue: 8},
	}
	got := scoreTickets(tickets, actual)
	if got.TotalHits != 5 || got.BestHits != 3 || got.AtLeast3 != 1 || got.AtLeast4 != 0 || got.BlueAny != 1 {
		t.Fatalf("unexpected metrics: %+v", got)
	}
	if got.RedCover != 10 {
		t.Fatalf("red coverage=%v, want 10", got.RedCover)
	}
}

func TestMovingBlockInferenceConstantAndNoisy(t *testing.T) {
	lo, hi, p := movingBlockInference([]float64{1, 1, 1, 1, 1, 1}, 500, 2, 123)
	if math.Abs(lo-1) > 1e-12 || math.Abs(hi-1) > 1e-12 || p >= 0.05 {
		t.Fatalf("constant positive difference inference unexpected: CI[%v,%v] p=%v", lo, hi, p)
	}
	_, _, p = movingBlockInference([]float64{-1, 1, -1, 1, -1, 1, -1, 1}, 500, 2, 456)
	if p < 0.05 {
		t.Fatalf("balanced alternating differences should not be significant, p=%v", p)
	}
}

func TestHolmAdjustmentMonotoneAndBounded(t *testing.T) {
	xs := []MetricInference{{PValue: 0.01}, {PValue: 0.04}, {PValue: 0.03}, {PValue: 0.9}}
	applyHolm(xs)
	for _, x := range xs {
		if x.HolmP < x.PValue || x.HolmP > 1 {
			t.Fatalf("invalid Holm p: %+v", x)
		}
	}
	if xs[0].HolmP > xs[2].HolmP || xs[2].HolmP > xs[1].HolmP {
		t.Fatalf("Holm adjusted p-values not monotone by raw p order: %+v", xs)
	}
}

func TestMetricDeltaAndScale(t *testing.T) {
	a := PortfolioMetrics{TotalHits: 20, BestHits: 4, AtLeast3: 1, RedCover: 30}
	b := PortfolioMetrics{TotalHits: 18, BestHits: 3, AtLeast3: 0, RedCover: 28}
	d := subMetrics(a, b)
	d = scaleMetrics(d, 0.5)
	if d.TotalHits != 1 || d.BestHits != 0.5 || d.AtLeast3 != 0.5 || d.RedCover != 1 {
		t.Fatalf("unexpected metric arithmetic: %+v", d)
	}
}

func TestSplitFoldExcludesTargetAndFuture(t *testing.T) {
	records := []Record{
		{Issue: "001"},
		{Issue: "002"},
		{Issue: "003"},
		{Issue: "004"},
	}
	train, target, err := splitFold(records, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(train) != 2 || train[0].Issue != "001" || train[1].Issue != "002" {
		t.Fatalf("unexpected training records: %+v", train)
	}
	if target.Issue != "003" {
		t.Fatalf("target=%s, want 003", target.Issue)
	}
	for _, r := range train {
		if r.Issue == target.Issue || r.Issue == "004" {
			t.Fatalf("target/future data leaked into training: %+v", train)
		}
	}
	if _, _, err := splitFold(records, 0); err == nil {
		t.Fatal("index zero must be rejected")
	}
	if _, _, err := splitFold(records, len(records)); err == nil {
		t.Fatal("index len(records) must be rejected")
	}
}

func TestRandomPortfolioReproducible(t *testing.T) {
	a, err := randomPortfolio(newRNG(998877), 20, 3)
	if err != nil {
		t.Fatal(err)
	}
	b, err := randomPortfolio(newRNG(998877), 20, 3)
	if err != nil {
		t.Fatal(err)
	}
	for i := range a {
		if drawKey(a[i].Red) != drawKey(b[i].Red) || a[i].Blue != b[i].Blue {
			t.Fatalf("portfolio differs at position %d for identical seed", i)
		}
	}
}
