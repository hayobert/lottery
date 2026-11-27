package main

import "testing"

func TestParseCycleWindows(t *testing.T) {
	got, err := parseCycleWindows("100,30,60,100,800")
	if err != nil {
		t.Fatal(err)
	}
	want := []int{30, 60, 100, 800}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}
func TestAnalyzeCycleWindowsUsesTrailingWindow(t *testing.T) {
	ds := []Draw{
		{Red: [6]int{1, 2, 3, 4, 5, 6}},
		{Red: [6]int{1, 7, 8, 9, 10, 11}},
		{Red: [6]int{12, 13, 14, 15, 16, 17}},
	}
	rows := AnalyzeCycleWindows(ds, []int{2, 5})
	find := func(w, n int) CycleRow {
		for _, r := range rows {
			if r.Window == w && r.Number == n {
				return r
			}
		}
		t.Fatalf("missing w=%d n=%d", w, n)
		return CycleRow{}
	}
	if x := find(2, 1); x.Count != 1 || x.ActualWindow != 2 {
		t.Fatalf("unexpected row: %+v", x)
	}
	if x := find(5, 1); x.Count != 2 || x.ActualWindow != 3 {
		t.Fatalf("unexpected row: %+v", x)
	}
}
