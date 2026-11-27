package main

import (
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// CycleRow 汇总一个号码在不同滚动窗口中的表现。
// Window是最近N期；当历史不足N期时，ActualWindow记录实际使用期数。
type CycleRow struct {
	Number       int
	Window       int
	ActualWindow int
	Count        int
	Rate         float64
	Expected     float64
	RateRatio    float64
	Rank         int
	CurrentMiss  int
}

// parseCycleWindows 解析并校验周期窗口，去重后按从短到长排序。
func parseCycleWindows(raw string) ([]int, error) {
	seen := map[int]bool{}
	var out []int
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 1 {
			return nil, fmt.Errorf("无效窗口 %q", part)
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("至少指定一个周期窗口")
	}
	sort.Ints(out)
	return out, nil
}

// AnalyzeCycleWindows 对每个窗口分别统计红球频率排行。
// 频率比=该号码窗口内实际出现率/(6/33)，仅是相对历史基准的描述指标。
func AnalyzeCycleWindows(draws []Draw, windows []int) []CycleRow {
	var rows []CycleRow
	n := len(draws)
	for _, w := range windows {
		start := n - w
		if start < 0 {
			start = 0
		}
		actualN := n - start
		counts := make([]int, 34)
		last := make([]int, 34)
		for i := 1; i <= 33; i++ {
			last[i] = -1
		}
		for idx := start; idx < n; idx++ {
			for _, v := range draws[idx].Red {
				counts[v]++
				last[v] = idx
			}
		}
		type rankItem struct{ num, count int }
		items := make([]rankItem, 0, 33)
		for v := 1; v <= 33; v++ {
			items = append(items, rankItem{v, counts[v]})
		}
		sort.Slice(items, func(i, j int) bool {
			if items[i].count == items[j].count {
				return items[i].num < items[j].num
			}
			return items[i].count > items[j].count
		})
		ranks := make([]int, 34)
		for i, x := range items {
			ranks[x.num] = i + 1
		}
		for v := 1; v <= 33; v++ {
			miss := actualN
			if last[v] >= 0 {
				miss = n - 1 - last[v]
			}
			rate := float64(counts[v]) / float64(actualN)
			expected := 6.0 / 33.0
			rows = append(rows, CycleRow{Number: v, Window: w, ActualWindow: actualN, Count: counts[v], Rate: rate, Expected: expected, RateRatio: rate / expected, Rank: ranks[v], CurrentMiss: miss})
		}
	}
	return rows
}

// PrintCycleAnalysis 输出每个窗口的热号前10、冷号后10，并标注有效样本期数。
func PrintCycleAnalysis(rows []CycleRow) {
	fmt.Println("\n===== V3.1 多周期滚动排行 =====")
	windows := map[int][]CycleRow{}
	for _, r := range rows {
		windows[r.Window] = append(windows[r.Window], r)
	}
	var keys []int
	for k := range windows {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	for _, w := range keys {
		x := append([]CycleRow(nil), windows[w]...)
		sort.Slice(x, func(i, j int) bool {
			if x[i].Rank == x[j].Rank {
				return x[i].Number < x[j].Number
			}
			return x[i].Rank < x[j].Rank
		})
		actual := 0
		if len(x) > 0 {
			actual = x[0].ActualWindow
		}
		fmt.Printf("\n窗口：最近%d期（实际样本%d期）\n", w, actual)
		fmt.Printf("%-5s %-8s %-8s %-8s %-8s\n", "号码", "出现次数", "频率", "理论比", "排名")
		for i := 0; i < len(x) && i < 10; i++ {
			r := x[i]
			fmt.Printf("%02d    %-8d %-8.2f%% %-8.3f %-8d\n", r.Number, r.Count, r.Rate*100, r.RateRatio, r.Rank)
		}
		fmt.Println("冷号末10名：")
		for i := len(x) - 10; i < len(x); i++ {
			if i >= 0 {
				r := x[i]
				fmt.Printf("%02d(次数%d/遗漏%d/排名%d) ", r.Number, r.Count, r.CurrentMiss, r.Rank)
			}
		}
		fmt.Println()
	}
	fmt.Println("\n解释：窗口是滚动观察长度，不代表开奖存在固定循环；短窗口排名波动更大，不能直接当作下一期概率。")
}

// WriteCycleCSV 导出每个号码在各周期中的频率、排名和当前遗漏。
func WriteCycleCSV(path string, rows []CycleRow) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	if err = w.Write([]string{"number", "window", "actual_window", "count", "rate", "expected_rate", "rate_ratio", "rank", "current_miss"}); err != nil {
		return err
	}
	for _, r := range rows {
		rec := []string{fmt.Sprintf("%02d", r.Number), strconv.Itoa(r.Window), strconv.Itoa(r.ActualWindow), strconv.Itoa(r.Count), fmt.Sprintf("%.8f", r.Rate), fmt.Sprintf("%.8f", r.Expected), fmt.Sprintf("%.6f", r.RateRatio), strconv.Itoa(r.Rank), strconv.Itoa(r.CurrentMiss)}
		if err = w.Write(rec); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}
