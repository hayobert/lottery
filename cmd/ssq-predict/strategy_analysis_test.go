package main

import "testing"

func TestRedistributeStrategyCountsPreservesTwenty(t *testing.T) {
	base := [8]int{2, 2, 2, 3, 3, 2, 3, 3}
	for removed := 0; removed < 8; removed++ {
		got := redistributeStrategyCounts(base, removed)
		total := 0
		if got[removed] != 0 {
			t.Fatalf("removed strategy %d still has allocation %d", removed, got[removed])
		}
		for i, n := range got {
			if n < 0 {
				t.Fatalf("negative allocation at %d: %d", i, n)
			}
			total += n
		}
		if total != 20 {
			t.Fatalf("removed %d: redistributed total=%d, want 20: %v", removed, total, got)
		}
	}
}

func TestRedistributePreservesRatiosApproximately(t *testing.T) {
	base := [8]int{2, 2, 2, 3, 3, 2, 3, 3}
	got := redistributeStrategyCounts(base, 0)
	if got != [8]int{0, 2, 2, 4, 4, 2, 3, 3} {
		t.Fatalf("unexpected largest-remainder allocation: %v", got)
	}
}

func TestStrategyPortfolioExactlyTwentyAndDiverse(t *testing.T) {
	var draws []Draw
	var records []Record
	for i := 0; i < 150; i++ {
		d := Draw{1 + i%28, 2 + (i+3)%28, 3 + (i+7)%28, 4 + (i+11)%28, 5 + (i+15)%28, 6 + (i+19)%28}
		// Generate deterministic unique valid six-number draws for a stable training sample.
		for j := 0; j < 6; j++ {
			d[j] = (i*7+j*5)%33 + 1
		}
		for a := 0; a < 6; a++ {
			for b := a + 1; b < 6; b++ {
				if d[b] < d[a] {
					d[a], d[b] = d[b], d[a]
				}
			}
		}
		valid := true
		for j := 1; j < 6; j++ {
			if d[j] == d[j-1] {
				valid = false
			}
		}
		if !valid {
			continue
		}
		draws = append(draws, d)
		records = append(records, Record{Red: d, Blue: i%16 + 1})
	}
	if len(draws) < 50 {
		t.Fatalf("test data too small: %d", len(draws))
	}
	oldExperiment := experiment
	t.Cleanup(func() { experiment = oldExperiment })
	experiment = DefaultConfig()
	experiment.CandidatePool = 800
	experiment.CandidateAttempts = 1000
	experiment.MaxOverlap = 3
	models := buildModels(draws, records)
	prev := draws[len(draws)-1]
	pools := make(map[string][]Ticket, len(strategies))
	for i, st := range strategies {
		pools[st.ID] = generateStrategyPool(st.ID, models[st.ID], &prev, newRNG(deriveSeed(12345, int64(i+1))))
	}
	tickets, err := buildStrategyPortfolio(pools, models, &prev, experiment.StrategyCounts, 12345, 77)
	if err != nil {
		t.Fatal(err)
	}
	if len(tickets) != 20 {
		t.Fatalf("got %d tickets, want 20", len(tickets))
	}
	seen := map[string]bool{}
	for i, tk := range tickets {
		k := drawKey(tk.Red)
		if seen[k] {
			t.Fatalf("duplicate ticket %s", k)
		}
		seen[k] = true
		for j := 0; j < i; j++ {
			if repeatWithPrev(tickets[j].Red, tk.Red) > 3 {
				t.Fatalf("overlap constraint exceeded")
			}
		}
	}
}

func TestPairedInferenceIncludesRandomBaselineUncertainty(t *testing.T) {
	const folds, reps = 200, 500
	rng := newRNG(20261126)
	model := make([]float64, folds)
	random := make([][]float64, folds)
	for i := 0; i < folds; i++ {
		random[i] = make([]float64, reps)
		for j := 0; j < reps; j++ {
			if rng.r.Float64() < 0.003 {
				random[i][j] = 1
			}
		}
	}
	_, _, p := movingBlockPairedInference(model, random, 2000, 5, 1234)
	if p < 0.05 {
		t.Fatalf("zero rare-event observations should not be called significant against a 0.3%% random event rate; p=%v", p)
	}
}
