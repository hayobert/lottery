package main

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func testDraw(red ...int) Draw {
	var d Draw
	copy(d.Red[:], red)
	return d
}

func TestWilsonIntervalBounds(t *testing.T) {
	lo, hi := wilsonInterval(5, 10)
	if !(lo > 0 && lo < 0.5 && hi > 0.5 && hi < 1) {
		t.Fatalf("unexpected Wilson interval: [%v,%v]", lo, hi)
	}
	lo, hi = wilsonInterval(0, 0)
	if lo != 0 || hi != 1 {
		t.Fatalf("zero sample should return [0,1], got [%v,%v]", lo, hi)
	}
}

func TestConditionalAndFutureFrequencies(t *testing.T) {
	ds := []Draw{
		testDraw(1, 2, 3, 4, 5, 6),
		testDraw(2, 3, 4, 5, 6, 7),
		testDraw(2, 3, 4, 5, 6, 7),
		testDraw(1, 2, 3, 4, 5, 6),
		testDraw(2, 3, 4, 5, 6, 7),
	}
	exact, n := conditionalAfterMiss(ds, 1, 2)
	if n != 1 || exact != 1 {
		t.Fatalf("exact miss result = %v n=%d, want 1 n=1", exact, n)
	}
	atLeast, n := conditionalAtLeastMiss(ds, 1, 1)
	if n != 2 || math.Abs(atLeast-0.5) > 1e-9 {
		t.Fatalf("at-least result = %v n=%d", atLeast, n)
	}
	future, n := futureWithin(ds, 1, 2)
	if n != 3 || math.Abs(future-2.0/3) > 1e-9 {
		t.Fatalf("future result = %v n=%d", future, n)
	}
}

func TestBlueUsesOnlyValidDraws(t *testing.T) {
	ds := []Draw{
		{Red: [6]int{1, 2, 3, 4, 5, 6}, Blue: 1},
		{Red: [6]int{1, 2, 3, 4, 5, 7}, Blue: 0},
		{Red: [6]int{1, 2, 3, 4, 5, 8}, Blue: 2},
	}
	stats := AnalyzeBlue(ds, 2)
	for _, st := range stats {
		if st.ValidDraws != 2 || st.RollingValidDraws != 1 {
			t.Fatalf("blue denominators invalid: %+v", st)
		}
		if st.Number == 1 && math.Abs(st.Empirical-0.5) > 1e-9 {
			t.Fatalf("blue empirical should use valid denominator, got %v", st.Empirical)
		}
	}
}

func TestCSVHeaderBOMAndBlueMissing(t *testing.T) {
	content := "\ufeffissue,date,r1,r2,r3,r4,r5,r6,blue\n2026001,2026-01-01,01,02,03,04,05,06,08\n2026002,2026-01-03,01,02,03,04,05,07,\n"
	path := filepath.Join(t.TempDir(), "history.csv")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	ds, err := LoadDraws(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(ds) != 2 || ds[0].Blue != 8 || ds[1].Blue != 0 {
		t.Fatalf("unexpected parsed draws: %+v", ds)
	}
}

func TestMovingBlockBootstrapCI(t *testing.T) {
	values := []float64{0, 1, 1, 0, 1, 0, 1, 1, 0, 1}
	lo1, hi1 := movingBlockBootstrapCI(values, 1000, 3, 99)
	lo2, hi2 := movingBlockBootstrapCI(values, 1000, 3, 99)
	if lo1 != lo2 || hi1 != hi2 {
		t.Fatal("fixed seed should be reproducible")
	}
	mean := 0.0
	for _, v := range values {
		mean += v
	}
	mean /= float64(len(values))
	if lo1 > mean || hi1 < mean || lo1 < 0 || hi1 > 1 {
		t.Fatalf("invalid bootstrap interval [%v,%v] around mean %v", lo1, hi1, mean)
	}
}

func TestFutureWindowIndicators(t *testing.T) {
	ds := []Draw{testDraw(1, 2, 3, 4, 5, 6), testDraw(2, 3, 4, 5, 6, 7), testDraw(2, 3, 4, 5, 6, 7), testDraw(1, 2, 3, 4, 5, 6), testDraw(2, 3, 4, 5, 6, 7)}
	got := futureWindowIndicators(ds, 1, 2)
	want := []float64{0, 1, 1}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}
