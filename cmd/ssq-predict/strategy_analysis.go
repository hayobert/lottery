package main

import (
	"encoding/csv"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const strategyAnalysisVersion = "V3.0"

type StrategyAnalysisOptions struct {
	Data               string
	TestPeriods        int
	MinTrain           int
	RandomReps         int
	Bootstrap          int
	BlockLength        int
	Seed               int64
	SoloFoldOut        string
	SoloSummaryOut     string
	AblationFoldOut    string
	AblationSummaryOut string
	ReportOut          string
	StrategyCounts     [8]int
	ShortWindow        int
	LongWindow         int
	DecayHalfLife      float64
	RedPrior           float64
	BluePrior          float64
	CandidatePool      int
	CandidateAttempts  int
	MaxOverlap         int
}

type StrategyFold struct {
	Fold          int
	Issue         string
	TrainN        int
	StrategyID    string
	Allocation    int
	Model         PortfolioMetrics
	Random        PortfolioMetrics
	RandomSamples []PortfolioMetrics
	Delta         PortfolioMetrics
}

type AblationFold struct {
	Fold          int
	Issue         string
	TrainN        int
	RemovedID     string
	Redistributed [8]int
	Baseline      PortfolioMetrics
	Ablated       PortfolioMetrics
	Delta         PortfolioMetrics // baseline - ablated; positive means removal hurt the ensemble.
}

type StrategyInference struct {
	StrategyID   string
	StrategyName string
	MetricInference
}

type AblationInference struct {
	RemovedID   string
	RemovedName string
	MetricInference
	Redistributed [8]int
}

func runStrategyAnalysis(records []Record, opt StrategyAnalysisOptions) {
	if len(records) <= opt.MinTrain || opt.TestPeriods < 1 || opt.MinTrain < 50 ||
		opt.RandomReps < 1 || opt.Bootstrap < 100 || opt.BlockLength < 1 {
		fail("V3.0参数无效或历史数据不足")
	}
	if opt.BlockLength > opt.TestPeriods {
		opt.BlockLength = opt.TestPeriods
	}
	tests := minInt(opt.TestPeriods, len(records)-opt.MinTrain)
	start := len(records) - tests
	hash, err := fileSHA256(opt.Data)
	if err != nil {
		fail("计算数据SHA256失败：" + err.Error())
	}

	fmt.Printf("========== 双色球策略贡献度分析 %s ==========\n", strategyAnalysisVersion)
	fmt.Printf("数据：%s | %d期 | %s → %s | SHA256=%s\n", opt.Data, len(records), records[0].Issue, records[len(records)-1].Issue, hash)
	fmt.Printf("滚动测试：%d期 | 首个训练窗口：%d期 | 测试区间：%s → %s\n", tests, start, records[start].Issue, records[len(records)-1].Issue)
	fmt.Printf("每期随机基准：%d批20注 | Bootstrap=%d | 区块=%d | Seed=%d\n", opt.RandomReps, opt.Bootstrap, opt.BlockLength, opt.Seed)
	fmt.Printf("当前组合分配：%v | 最大重合=%d\n", opt.StrategyCounts, experiment.MaxOverlap)
	fmt.Printf("冻结模型参数：短窗=%d 长窗=%d 半衰期=%.1f 红先验=%.1f 蓝先验=%.1f 候选池=%d 尝试下限=%d\n",
		opt.ShortWindow, opt.LongWindow, opt.DecayHalfLife, opt.RedPrior, opt.BluePrior, opt.CandidatePool, opt.CandidateAttempts)
	fmt.Println("实验一：A-H每种策略分别独立生成20注，与同约束随机20注比较。")
	fmt.Println("实验二：当前A-H组合为基线，逐一移除一种策略，并将空出的注数按剩余策略原配比重新分配至20注。")
	fmt.Println("注意：这是一项策略贡献诊断，不自动修改权重、参数或正式策略配比。")

	soloFolds := make([]StrategyFold, 0, tests*len(strategies))
	ablationFolds := make([]AblationFold, 0, tests*len(strategies))
	for idx := start; idx < len(records); idx++ {
		train, actual, e := splitFold(records, idx)
		if e != nil {
			fail(e.Error())
		}
		draws := redDraws(train)
		models := buildModels(draws, train)
		var prev *Draw
		if len(draws) > 0 {
			x := draws[len(draws)-1]
			prev = &x
		}
		foldID := idx - start + 1
		// 每个测试期、每种策略只构建一次候选池；独立策略与消融组合复用同一候选池，
		// 避免重复抽样带来的无谓计算，同时让不同组合之间的比较更可复现。
		pools := make(map[string][]Ticket, len(strategies))
		for si, st := range strategies {
			poolRNG := newRNG(deriveSeed(opt.Seed, int64(450000000+idx*100+si)))
			pools[st.ID] = generateStrategyPool(st.ID, models[st.ID], prev, poolRNG)
		}

		randomSamples := make([]PortfolioMetrics, opt.RandomReps)
		var randomSum PortfolioMetrics
		for rep := 0; rep < opt.RandomReps; rep++ {
			rng := newRNG(deriveSeed(opt.Seed, int64(400000000+idx*opt.RandomReps+rep)))
			tickets, e := randomPortfolio(rng, 20, experiment.MaxOverlap)
			if e != nil {
				fail(fmt.Sprintf("目标期%s随机组合失败：%v", actual.Issue, e))
			}
			randomSamples[rep] = scoreTickets(tickets, actual)
			randomSum = addMetrics(randomSum, randomSamples[rep])
		}
		randomMean := scaleMetrics(randomSum, 1/float64(opt.RandomReps))

		for si, st := range strategies {
			rng := newRNG(deriveSeed(opt.Seed, int64(500000000+idx*100+si)))
			tickets := selectStrategyTicketsWithModel(pools[st.ID], 20, models[st.ID], prev, rng, map[string]Draw{})
			if len(tickets) != 20 {
				fail(fmt.Sprintf("目标期%s策略%s独立生成%d/20注，停止本次分析，不放宽组合约束", actual.Issue, st.ID, len(tickets)))
			}
			m := scoreTickets(tickets, actual)
			soloFolds = append(soloFolds, StrategyFold{
				Fold: foldID, Issue: actual.Issue, TrainN: len(train), StrategyID: st.ID,
				Allocation: 20, Model: m, Random: randomMean, RandomSamples: randomSamples, Delta: subMetrics(m, randomMean),
			})
		}

		baseline, e := buildStrategyPortfolio(pools, models, prev, opt.StrategyCounts, opt.Seed, int64(600000000+idx))
		if e != nil {
			fail(fmt.Sprintf("目标期%s基线组合生成失败：%v", actual.Issue, e))
		}
		baseMetric := scoreTickets(baseline, actual)
		for si, st := range strategies {
			alloc := redistributeStrategyCounts(opt.StrategyCounts, si)
			ablated, e := buildStrategyPortfolio(pools, models, prev, alloc, opt.Seed, int64(700000000+idx*100+si))
			if e != nil {
				fail(fmt.Sprintf("目标期%s移除策略%s后组合生成失败：%v", actual.Issue, st.ID, e))
			}
			ablatedMetric := scoreTickets(ablated, actual)
			ablationFolds = append(ablationFolds, AblationFold{
				Fold: foldID, Issue: actual.Issue, TrainN: len(train), RemovedID: st.ID,
				Redistributed: alloc, Baseline: baseMetric, Ablated: ablatedMetric,
				Delta: subMetrics(baseMetric, ablatedMetric),
			})
		}
		if foldID == 1 || foldID%10 == 0 || foldID == tests {
			fmt.Printf("进度 %d/%d | %s | 训练%d期 | 基线总命中%.0f | 随机均值%.2f\n",
				foldID, tests, actual.Issue, len(train), baseMetric.TotalHits, randomMean.TotalHits)
		}
	}

	soloInference := inferStrategyFamilies(soloFolds, opt.Bootstrap, opt.BlockLength, opt.Seed)
	ablationInference := inferAblationFamilies(ablationFolds, opt.Bootstrap, opt.BlockLength, opt.Seed)
	if err := writeStrategyFoldCSV(opt.SoloFoldOut, soloFolds); err != nil {
		fail("写入单策略逐期CSV失败：" + err.Error())
	}
	if err := writeStrategySummaryCSV(opt.SoloSummaryOut, soloInference, tests, hash, opt.Seed); err != nil {
		fail("写入单策略汇总CSV失败：" + err.Error())
	}
	if err := writeAblationFoldCSV(opt.AblationFoldOut, ablationFolds); err != nil {
		fail("写入消融逐期CSV失败：" + err.Error())
	}
	if err := writeAblationSummaryCSV(opt.AblationSummaryOut, ablationInference, tests, hash, opt.Seed); err != nil {
		fail("写入消融汇总CSV失败：" + err.Error())
	}
	if err := writeStrategyReport(opt.ReportOut, records[start], records[len(records)-1], tests, start, hash, opt, soloInference, ablationInference); err != nil {
		fail("写入V3.0报告失败：" + err.Error())
	}

	fmt.Println("\n===== A-H独立策略：相对随机基准 =====")
	fmt.Printf("%-5s %-12s %-20s %9s %9s %9s %18s %9s\n", "ID", "策略", "指标", "策略均值", "随机均值", "差值", "95%区块CI", "Holm p")
	for _, x := range soloInference {
		if x.MetricInference.Name == "20注红球总命中" || x.MetricInference.Name == "单期最佳红球命中" || x.MetricInference.Name == "至少一注3+" {
			fmt.Printf("%-5s %-12s %-20s %9.4f %9.4f %+9.4f [%+.3f,%+.3f] %9.4f\n",
				x.StrategyID, x.StrategyName, x.Name, x.ModelMean, x.RandomMean, x.Delta, x.CILow, x.CIHigh, x.HolmP)
		}
	}
	fmt.Println("\n===== 移除策略消融：基线 - 移除后组合 =====")
	fmt.Printf("%-5s %-12s %-20s %9s %9s %9s %18s %9s\n", "移除", "策略", "指标", "基线均值", "消融均值", "差值", "95%区块CI", "Holm p")
	for _, x := range ablationInference {
		if x.Name == "20注红球总命中" || x.Name == "单期最佳红球命中" || x.Name == "至少一注3+" {
			fmt.Printf("%-5s %-12s %-20s %9.4f %9.4f %+9.4f [%+.3f,%+.3f] %9.4f\n",
				x.RemovedID, x.RemovedName, x.Name, x.ModelMean, x.RandomMean, x.Delta, x.CILow, x.CIHigh, x.HolmP)
		}
	}
	fmt.Printf("\n输出：\n%s\n%s\n%s\n%s\n%s\n", opt.SoloFoldOut, opt.SoloSummaryOut, opt.AblationFoldOut, opt.AblationSummaryOut, opt.ReportOut)
	fmt.Println("解读：单策略表衡量独立表现；消融差值为“完整基线减去移除后组合”，正值才表示保留该策略有帮助。CI跨0或Holm校正p较大时，不应认定该策略有稳定贡献。")
}

func buildStrategyPortfolio(pools map[string][]Ticket, models map[string]Model, prev *Draw, counts [8]int, seed, stream int64) ([]Ticket, error) {
	total := 0
	for _, n := range counts {
		if n < 0 {
			return nil, fmt.Errorf("策略注数不能为负")
		}
		total += n
	}
	if total != 20 {
		return nil, fmt.Errorf("策略组合必须恰好20注，当前%d注", total)
	}
	rng := newRNG(deriveSeed(seed, stream))
	all := make([]Ticket, 0, 20)
	used := make(map[string]Draw, 20)
	for i, st := range strategies {
		if counts[i] == 0 {
			continue
		}
		xs := selectStrategyTicketsWithModel(pools[st.ID], counts[i], models[st.ID], prev, rng, used)
		if len(xs) != counts[i] {
			return nil, fmt.Errorf("策略%s只生成%d/%d注", st.ID, len(xs), counts[i])
		}
		for _, x := range xs {
			used[drawKey(x.Red)] = x.Red
			all = append(all, x)
		}
	}
	if len(all) != 20 {
		return nil, fmt.Errorf("组合生成%d/20注", len(all))
	}
	return all, nil
}

func redistributeStrategyCounts(base [8]int, removed int) [8]int {
	var out [8]int
	remaining := 0
	for i, n := range base {
		if i != removed {
			remaining += n
		}
	}
	if remaining == 0 {
		return out
	}
	type remainder struct {
		index    int
		fraction float64
	}
	var fractions []remainder
	assigned := 0
	for i, n := range base {
		if i == removed || n == 0 {
			continue
		}
		exact := float64(n) * 20 / float64(remaining)
		floor := int(exact)
		out[i] = floor
		assigned += floor
		fractions = append(fractions, remainder{i, exact - float64(floor)})
	}
	for i := 0; i < len(fractions); i++ {
		for j := i + 1; j < len(fractions); j++ {
			if fractions[j].fraction > fractions[i].fraction {
				fractions[i], fractions[j] = fractions[j], fractions[i]
			}
		}
	}
	for i := 0; assigned < 20; i++ {
		out[fractions[i%len(fractions)].index]++
		assigned++
	}
	return out
}

func inferStrategyFamilies(folds []StrategyFold, reps, block int, seed int64) []StrategyInference {
	var out []StrategyInference
	names := metricNames()
	for si, st := range strategies {
		sub := make([]StrategyFold, 0)
		for _, f := range folds {
			if f.StrategyID == st.ID {
				sub = append(sub, f)
			}
		}
		modelMeans := make([]float64, len(names))
		randomMeans := make([]float64, len(names))
		modelSeries := make([][]float64, len(names))
		randomSeries := make([][][]float64, len(names))
		for j := range names {
			randomSeries[j] = make([][]float64, 0, len(sub))
		}
		for _, f := range sub {
			mv := metricValues(f.Model)
			rv := metricValues(f.Random)
			for j := range names {
				modelMeans[j] += mv[j]
				randomMeans[j] += rv[j]
				modelSeries[j] = append(modelSeries[j], mv[j])
				samples := make([]float64, len(f.RandomSamples))
				for k, sample := range f.RandomSamples {
					samples[k] = metricValues(sample)[j]
				}
				randomSeries[j] = append(randomSeries[j], samples)
			}
		}
		for j, name := range names {
			n := float64(len(sub))
			if n == 0 {
				continue
			}
			modelMean, randomMean := modelMeans[j]/n, randomMeans[j]/n
			lo, hi, p := movingBlockPairedInference(modelSeries[j], randomSeries[j], reps, block, deriveSeed(seed, int64(1000+si*10+j)))
			out = append(out, StrategyInference{StrategyID: st.ID, StrategyName: st.Name, MetricInference: MetricInference{
				Name: name, ModelMean: modelMean, RandomMean: randomMean, Delta: modelMean - randomMean,
				CILow: lo, CIHigh: hi, PValue: p,
			}})
		}
	}
	p := make([]MetricInference, len(out))
	for i := range out {
		p[i] = out[i].MetricInference
	}
	applyHolm(p)
	for i := range out {
		out[i].HolmP = p[i].HolmP
	}
	return out
}

// movingBlockPairedInference resamples time blocks and one random-control replicate
// within each selected fold. This carries Monte Carlo uncertainty of the random
// benchmark into the interval and p-value instead of treating its replicate mean
// as error-free (important for rare 5+ events).
func movingBlockPairedInference(model []float64, random [][]float64, reps, block int, seed int64) (float64, float64, float64) {
	n := len(model)
	if n == 0 || len(random) != n {
		return 0, 0, 1
	}
	if block < 1 {
		block = 1
	}
	if block > n {
		block = n
	}
	rng := newRNG(seed)
	observed := 0.0
	for i := range model {
		if len(random[i]) == 0 {
			return 0, 0, 1
		}
		observed += model[i] - meanFloat(random[i])
	}
	observed /= float64(n)
	boot := make([]float64, reps)
	exceed := 0
	for b := 0; b < reps; b++ {
		sum := 0.0
		centeredNull := 0.0
		count := 0
		for count < n {
			start := rng.r.Intn(n)
			for k := 0; k < block && count < n; k++ {
				idx := (start + k) % n
				randValue := random[idx][rng.r.Intn(len(random[idx]))]
				delta := model[idx] - randValue
				sum += delta
				centeredNull += delta - observed
				count++
			}
		}
		boot[b] = sum / float64(n)
		if math.Abs(centeredNull/float64(n)) >= math.Abs(observed) {
			exceed++
		}
	}
	sort.Float64s(boot)
	return quantileSorted(boot, 0.025), quantileSorted(boot, 0.975), float64(exceed+1) / float64(reps+1)
}

func inferAblationFamilies(folds []AblationFold, reps, block int, seed int64) []AblationInference {
	var out []AblationInference
	for si, st := range strategies {
		sub := make([]FoldResult, 0)
		var alloc [8]int
		for _, f := range folds {
			if f.RemovedID == st.ID {
				alloc = f.Redistributed
				sub = append(sub, FoldResult{Model: f.Baseline, RandomMean: f.Ablated, Delta: f.Delta})
			}
		}
		xs := inferAll(sub, reps, block, deriveSeed(seed, int64(900+si)))
		for _, x := range xs {
			out = append(out, AblationInference{RemovedID: st.ID, RemovedName: st.Name, MetricInference: x, Redistributed: alloc})
		}
	}
	p := make([]MetricInference, len(out))
	for i := range out {
		p[i] = out[i].MetricInference
	}
	applyHolm(p)
	for i := range out {
		out[i].HolmP = p[i].HolmP
	}
	return out
}

func writeStrategyFoldCSV(path string, rows []StrategyFold) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, e := os.Create(path)
	if e != nil {
		return e
	}
	defer f.Close()
	w := csv.NewWriter(f)
	header := []string{"fold", "issue", "train_periods", "strategy_id", "strategy_name", "tickets"}
	for _, prefix := range []string{"strategy", "random_mean", "delta"} {
		for _, m := range metricCSVNames() {
			header = append(header, prefix+"_"+m)
		}
	}
	if e = w.Write(header); e != nil {
		return e
	}
	for _, x := range rows {
		row := []string{strconv.Itoa(x.Fold), x.Issue, strconv.Itoa(x.TrainN), x.StrategyID, strategyName(x.StrategyID), strconv.Itoa(x.Allocation)}
		for _, m := range []PortfolioMetrics{x.Model, x.Random, x.Delta} {
			row = appendMetricCSV(row, m)
		}
		if e = w.Write(row); e != nil {
			return e
		}
	}
	w.Flush()
	return w.Error()
}

func writeAblationFoldCSV(path string, rows []AblationFold) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, e := os.Create(path)
	if e != nil {
		return e
	}
	defer f.Close()
	w := csv.NewWriter(f)
	header := []string{"fold", "issue", "train_periods", "removed_strategy", "removed_name", "redistributed_counts"}
	for _, prefix := range []string{"baseline", "ablated", "baseline_minus_ablated"} {
		for _, m := range metricCSVNames() {
			header = append(header, prefix+"_"+m)
		}
	}
	if e = w.Write(header); e != nil {
		return e
	}
	for _, x := range rows {
		counts := make([]string, 8)
		for i, n := range x.Redistributed {
			counts[i] = strconv.Itoa(n)
		}
		row := []string{strconv.Itoa(x.Fold), x.Issue, strconv.Itoa(x.TrainN), x.RemovedID, strategyName(x.RemovedID), strings.Join(counts, ",")}
		for _, m := range []PortfolioMetrics{x.Baseline, x.Ablated, x.Delta} {
			row = appendMetricCSV(row, m)
		}
		if e = w.Write(row); e != nil {
			return e
		}
	}
	w.Flush()
	return w.Error()
}

func metricCSVNames() []string {
	return []string{"total_red_hits", "best_red_hits", "any_3plus", "any_4plus", "any_5plus", "any_blue_hit", "red_coverage"}
}
func appendMetricCSV(row []string, m PortfolioMetrics) []string {
	for _, v := range []float64{m.TotalHits, m.BestHits, m.AtLeast3, m.AtLeast4, m.AtLeast5, m.BlueAny, m.RedCover} {
		row = append(row, fmt.Sprintf("%.6f", v))
	}
	return row
}

func writeStrategySummaryCSV(path string, rows []StrategyInference, n int, hash string, seed int64) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, e := os.Create(path)
	if e != nil {
		return e
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{"strategy_id", "strategy_name", "metric", "strategy_mean", "random_mean", "delta", "block_bootstrap_ci_low", "block_bootstrap_ci_high", "p_value", "holm_adjusted_p", "test_periods", "data_sha256", "seed"})
	for _, x := range rows {
		m := x.MetricInference
		_ = w.Write([]string{x.StrategyID, x.StrategyName, m.Name, fmt.Sprintf("%.6f", m.ModelMean), fmt.Sprintf("%.6f", m.RandomMean), fmt.Sprintf("%.6f", m.Delta), fmt.Sprintf("%.6f", m.CILow), fmt.Sprintf("%.6f", m.CIHigh), fmt.Sprintf("%.6f", m.PValue), fmt.Sprintf("%.6f", m.HolmP), strconv.Itoa(n), hash, strconv.FormatInt(seed, 10)})
	}
	w.Flush()
	return w.Error()
}

func writeAblationSummaryCSV(path string, rows []AblationInference, n int, hash string, seed int64) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, e := os.Create(path)
	if e != nil {
		return e
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{"removed_strategy", "removed_name", "redistributed_counts", "metric", "baseline_mean", "ablated_mean", "baseline_minus_ablated", "block_bootstrap_ci_low", "block_bootstrap_ci_high", "p_value", "holm_adjusted_p", "test_periods", "data_sha256", "seed"})
	for _, x := range rows {
		m := x.MetricInference
		counts := make([]string, 8)
		for i, v := range x.Redistributed {
			counts[i] = strconv.Itoa(v)
		}
		_ = w.Write([]string{x.RemovedID, x.RemovedName, strings.Join(counts, ","), m.Name, fmt.Sprintf("%.6f", m.ModelMean), fmt.Sprintf("%.6f", m.RandomMean), fmt.Sprintf("%.6f", m.Delta), fmt.Sprintf("%.6f", m.CILow), fmt.Sprintf("%.6f", m.CIHigh), fmt.Sprintf("%.6f", m.PValue), fmt.Sprintf("%.6f", m.HolmP), strconv.Itoa(n), hash, strconv.FormatInt(seed, 10)})
	}
	w.Flush()
	return w.Error()
}

func writeStrategyReport(path string, first, last Record, tests, firstTrain int, hash string, opt StrategyAnalysisOptions, solo []StrategyInference, ablation []AblationInference) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# 双色球策略贡献度分析 %s\n\n", strategyAnalysisVersion)
	fmt.Fprintf(&b, "## 实验身份\n\n- 数据SHA256：`%s`\n- 数据期号：%s—%s；共%d期\n- 测试区间：%s—%s；共%d期\n- 首个训练窗口：%d期；每期只使用目标期开奖前的数据\n- 随机基准：每期%d批20注；与策略组合采用相同最大红球重合限制%d\n- 移动区块Bootstrap：%d次；区块长度%d；Seed=%d\n- 基线策略分配：%v\n- 冻结模型参数：短窗%d、长窗%d、衰减半衰期%.2f、红球先验%.2f、蓝球先验%.2f、候选池%d、尝试下限%d、最大重合%d\n\n", hash, first.Issue, last.Issue, firstTrain+tests, first.Issue, last.Issue, tests, firstTrain, opt.RandomReps, experiment.MaxOverlap, opt.Bootstrap, opt.BlockLength, opt.Seed, opt.StrategyCounts, opt.ShortWindow, opt.LongWindow, opt.DecayHalfLife, opt.RedPrior, opt.BluePrior, opt.CandidatePool, opt.CandidateAttempts, opt.MaxOverlap)
	b.WriteString("## 一、A-H独立策略对照\n\n每种策略独立生成20注，与同一目标期的随机20注基准比较。独立策略结果不能直接等同于其在20注混合组合中的边际贡献。\n\n| 策略 | 指标 | 策略均值 | 随机均值 | 差值 | 95%区块CI | 原始p | Holm p |\n|---|---|---:|---:|---:|---:|---:|---:|\n")
	for _, x := range solo {
		m := x.MetricInference
		fmt.Fprintf(&b, "| %s %s | %s | %.4f | %.4f | %+.4f | [%+.4f,%+.4f] | %.4f | %.4f |\n", x.StrategyID, x.StrategyName, m.Name, m.ModelMean, m.RandomMean, m.Delta, m.CILow, m.CIHigh, m.PValue, m.HolmP)
	}
	b.WriteString("\n## 二、逐一移除策略的组合消融\n\n每次移除一个策略，将该策略原分配注数按其余策略原始配比使用最大余数法重新分配，保持总计20注。差值定义为“完整基线 - 移除后组合”；正数表示移除后表现下降，负数表示移除后表现反而上升。\n\n| 移除策略 | 指标 | 基线均值 | 消融均值 | 基线-消融 | 95%区块CI | 原始p | Holm p | 消融分配A-H |\n|---|---|---:|---:|---:|---:|---:|---:|---|\n")
	for _, x := range ablation {
		m := x.MetricInference
		cs := make([]string, 8)
		for i, n := range x.Redistributed {
			cs[i] = strconv.Itoa(n)
		}
		fmt.Fprintf(&b, "| %s %s | %s | %.4f | %.4f | %+.4f | [%+.4f,%+.4f] | %.4f | %.4f | %s |\n", x.RemovedID, x.RemovedName, m.Name, m.ModelMean, m.RandomMean, m.Delta, m.CILow, m.CIHigh, m.PValue, m.HolmP, strings.Join(cs, ","))
	}
	b.WriteString("\n## 三、方法与限制\n\n- 所有实验均使用扩展窗口逐期滚动；每个目标期的训练集严格截止上一期。\n- A-H独立策略每期各生成20注；随机基准每期生成多批20注，所有组使用相同的红球最大重合约束。\n- 消融实验保持20注总数不变，按其余策略原配比重新分配被移除策略的注数；因此估计的是“当前分配体系下的组合边际贡献”，不是某策略的普适价值。\n- 六项主要指标使用按时间顺序的移动区块Bootstrap；单策略对照的每次重抽样还会从对应测试期的随机基准重复样本中抽取一批，以计入随机基准自身的蒙特卡洛不确定性，避免把随机均值当作无误差常数；每个分析家族内对48项（8策略×6指标）检验使用Holm校正。\n- 历史样本曾用于先前模型开发与V2.9检查，不是从未查看过的封存测试集；V3.0结果属于探索性诊断，不足以直接证明未来优势。\n- 不会依据本报告自动调整策略权重或策略分配。任何候选改动必须在新的前瞻性数据上重新验证。\n- 公平独立开奖下，每个具体红球组合理论概率仍为1/C(33,6)，蓝球为1/16；历史策略排序不改变该理论概率。\n")
	return os.WriteFile(path, []byte(b.String()), 0644)
}
