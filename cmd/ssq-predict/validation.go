package main

import (
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	validationVersion = "V2.9"
	defaultMinTrain   = 100
	metricCount       = 6
)

type PortfolioMetrics struct {
	TotalHits float64
	BestHits  float64
	AtLeast3  float64
	AtLeast4  float64
	AtLeast5  float64
	BlueAny   float64
	RedCover  float64
}

type FoldResult struct {
	Index      int
	Issue      string
	Date       string
	TrainN     int
	TicketN    int
	RandomReps int
	Model      PortfolioMetrics
	RandomMean PortfolioMetrics
	Delta      PortfolioMetrics
}

type MetricInference struct {
	Name       string
	ModelMean  float64
	RandomMean float64
	Delta      float64
	CILow      float64
	CIHigh     float64
	PValue     float64
	HolmP      float64
}

type ValidationOptions struct {
	Data              string
	TestPeriods       int
	MinTrain          int
	RandomReps        int
	Bootstrap         int
	BlockLength       int
	Seed              int64
	FoldOut           string
	SummaryOut        string
	ReportOut         string
	ShortWindow       int
	LongWindow        int
	DecayHalfLife     float64
	RedPrior          float64
	BluePrior         float64
	CandidatePool     int
	CandidateAttempts int
	MaxOverlap        int
	StrategyCounts    [8]int
}

func runStrictValidation(records []Record, opt ValidationOptions) {
	if opt.TestPeriods < 1 || opt.MinTrain < 50 || opt.RandomReps < 1 || opt.Bootstrap < 100 ||
		opt.BlockLength < 1 || opt.MinTrain >= len(records) {
		fail("验证参数无效，或历史数据不足")
	}
	if opt.BlockLength > opt.TestPeriods {
		opt.BlockLength = opt.TestPeriods
	}
	tests := minInt(opt.TestPeriods, len(records)-opt.MinTrain)
	start := len(records) - tests
	hash, err := fileSHA256(opt.Data)
	if err != nil {
		fail("计算数据文件SHA256失败：" + err.Error())
	}
	fmt.Printf("========== 双色球严格滚动验证 %s ==========\n", validationVersion)
	fmt.Printf("数据：%s | 期数：%d | 期号：%s → %s\n", opt.Data, len(records), records[0].Issue, records[len(records)-1].Issue)
	fmt.Printf("SHA256：%s\n", hash)
	fmt.Printf("测试期数：%d | 最少训练期数：%d | 首个训练窗口：%d期 | 测试区间：%s → %s\n", tests, opt.MinTrain, start, records[start].Issue, records[len(records)-1].Issue)
	fmt.Printf("随机基准：每期%d个独立组合批次 | Bootstrap=%d | 区块长度=%d | Seed=%d\n",
		opt.RandomReps, opt.Bootstrap, opt.BlockLength, opt.Seed)
	fmt.Printf("模型参数：短窗=%d 长窗=%d 衰减半衰期=%.1f 红先验=%.1f 蓝先验=%.1f 候选池=%d 最大重合=%d 策略=%v\n",
		opt.ShortWindow, opt.LongWindow, opt.DecayHalfLife, opt.RedPrior, opt.BluePrior, opt.CandidatePool, opt.MaxOverlap, opt.StrategyCounts)
	fmt.Println("评估原则：每个目标期只使用此前开奖训练；模型与随机基准使用相同20注数量及最大重合约束。")

	folds := make([]FoldResult, 0, tests)
	for idx := start; idx < len(records); idx++ {
		train, actual, splitErr := splitFold(records, idx)
		if splitErr != nil {
			fail(splitErr.Error())
		}
		foldID := idx - start + 1
		modelRNG := newRNG(deriveSeed(opt.Seed, int64(100000+idx)))
		tickets := generate20(redDraws(train), train, modelRNG)
		if len(tickets) != 20 {
			fail(fmt.Sprintf("目标期%s模型只生成%d注，无法与20注随机基准公平比较；已停止，不静默放宽约束", actual.Issue, len(tickets)))
		}
		modelMetric := scoreTickets(tickets, actual)
		var randomSum PortfolioMetrics
		for rep := 0; rep < opt.RandomReps; rep++ {
			rng := newRNG(deriveSeed(opt.Seed, int64(100000000+idx*opt.RandomReps+rep)))
			randomTickets, e := randomPortfolio(rng, 20, experiment.MaxOverlap)
			if e != nil {
				fail(fmt.Sprintf("目标期%s随机基准生成失败：%v", actual.Issue, e))
			}
			randomSum = addMetrics(randomSum, scoreTickets(randomTickets, actual))
		}
		randomMean := scaleMetrics(randomSum, 1/float64(opt.RandomReps))
		folds = append(folds, FoldResult{
			Index: foldID, Issue: actual.Issue, Date: actual.Date,
			TrainN: len(train), TicketN: len(tickets), RandomReps: opt.RandomReps,
			Model: modelMetric, RandomMean: randomMean, Delta: subMetrics(modelMetric, randomMean),
		})
		if foldID == 1 || foldID%10 == 0 || foldID == tests {
			fmt.Printf("进度 %d/%d | 目标期%s | 训练%d期 | 模型总命中%.1f | 随机均值%.3f | 4+模型%.0f 随机%.3f\n",
				foldID, tests, actual.Issue, len(train), modelMetric.TotalHits,
				randomMean.TotalHits, modelMetric.AtLeast4, randomMean.AtLeast4)
		}
	}
	if err := writeFoldCSV(opt.FoldOut, folds); err != nil {
		fail("写入逐期结果失败：" + err.Error())
	}
	inferences := inferAll(folds, opt.Bootstrap, opt.BlockLength, opt.Seed)
	applyHolm(inferences)
	if err := writeSummaryCSV(opt.SummaryOut, inferences, len(folds), hash, opt.Seed); err != nil {
		fail("写入汇总结果失败：" + err.Error())
	}
	if err := writeReport(opt.ReportOut, folds, inferences, records[start], records[len(records)-1], hash,
		opt.MinTrain, opt.RandomReps, opt.Bootstrap, opt.BlockLength, opt.Seed, opt.ShortWindow, opt.LongWindow,
		opt.DecayHalfLife, opt.RedPrior, opt.BluePrior, opt.CandidatePool, opt.CandidateAttempts, opt.MaxOverlap, opt.StrategyCounts); err != nil {
		fail("写入Markdown报告失败：" + err.Error())
	}
	fmt.Println("\n===== 总体配对差异（模型 - 同约束随机） =====")
	fmt.Printf("%-20s %12s %12s %12s %22s %10s %10s\n", "指标", "模型", "随机", "差值", "区块Bootstrap95%CI", "p值", "Holm p")
	for _, x := range inferences {
		fmt.Printf("%-20s %12.4f %12.4f %+12.4f [%+.4f,%+.4f] %10.4f %10.4f\n",
			x.Name, x.ModelMean, x.RandomMean, x.Delta, x.CILow, x.CIHigh, x.PValue, x.HolmP)
	}
	fmt.Println("\n===== 按时间顺序分段（只作稳定性描述，不据此挑选最优段） =====")
	printSegments(folds)
	fmt.Printf("\n结果文件：\n  %s\n  %s\n  %s\n", opt.FoldOut, opt.SummaryOut, opt.ReportOut)
	fmt.Println("\n解释边界：正差值表示模型在该指标高于随机基准；CI跨0或校正后p值较大时，不应宣称存在可靠优势。")
	fmt.Println("本次历史滚动测试不是从未查看过的封存测试集；历史数据曾用于此前实验，结论仍属探索性。")
}

func splitFold(records []Record, targetIndex int) ([]Record, Record, error) {
	if targetIndex <= 0 || targetIndex >= len(records) {
		return nil, Record{}, fmt.Errorf("目标索引%d超出有效滚动区间", targetIndex)
	}
	// 训练集严格截止目标期开奖之前；目标期及其后的记录均不进入训练集。
	return records[:targetIndex], records[targetIndex], nil
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "错误：", msg)
	os.Exit(1)
}

func scoreTickets(tickets []Ticket, actual Record) PortfolioMetrics {
	m := PortfolioMetrics{}
	covered := make(map[int]bool, 33)
	for _, tk := range tickets {
		h := repeatWithPrev(tk.Red, actual.Red)
		m.TotalHits += float64(h)
		if float64(h) > m.BestHits {
			m.BestHits = float64(h)
		}
		for _, n := range tk.Red {
			covered[n] = true
		}
		if h >= 3 {
			m.AtLeast3 = 1
		}
		if h >= 4 {
			m.AtLeast4 = 1
		}
		if h >= 5 {
			m.AtLeast5 = 1
		}
		if actual.Blue > 0 && tk.Blue == actual.Blue {
			m.BlueAny = 1
		}
	}
	m.RedCover = float64(len(covered))
	return m
}

func randomPortfolio(g *RNG, count, maxOverlap int) ([]Ticket, error) {
	out := make([]Ticket, 0, count)
	seen := make(map[string]bool, count)
	for attempts := 0; len(out) < count && attempts < 500000; attempts++ {
		d := g.randomDraw()
		key := drawKey(d)
		if seen[key] {
			continue
		}
		ok := true
		for _, old := range out {
			if repeatWithPrev(old.Red, d) > maxOverlap {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		seen[key] = true
		out = append(out, Ticket{Red: d, Blue: g.randomBlue(), Strategy: "R"})
	}
	if len(out) != count {
		return nil, fmt.Errorf("仅生成%d/%d注（最大重合%d）", len(out), count, maxOverlap)
	}
	return out, nil
}

func addMetrics(a, b PortfolioMetrics) PortfolioMetrics {
	return PortfolioMetrics{
		TotalHits: a.TotalHits + b.TotalHits, BestHits: a.BestHits + b.BestHits,
		AtLeast3: a.AtLeast3 + b.AtLeast3, AtLeast4: a.AtLeast4 + b.AtLeast4,
		AtLeast5: a.AtLeast5 + b.AtLeast5, BlueAny: a.BlueAny + b.BlueAny, RedCover: a.RedCover + b.RedCover,
	}
}
func scaleMetrics(a PortfolioMetrics, x float64) PortfolioMetrics {
	return PortfolioMetrics{a.TotalHits * x, a.BestHits * x, a.AtLeast3 * x, a.AtLeast4 * x, a.AtLeast5 * x, a.BlueAny * x, a.RedCover * x}
}
func subMetrics(a, b PortfolioMetrics) PortfolioMetrics {
	return PortfolioMetrics{a.TotalHits - b.TotalHits, a.BestHits - b.BestHits, a.AtLeast3 - b.AtLeast3,
		a.AtLeast4 - b.AtLeast4, a.AtLeast5 - b.AtLeast5, a.BlueAny - b.BlueAny, a.RedCover - b.RedCover}
}

func metricValues(m PortfolioMetrics) []float64 {
	return []float64{m.TotalHits, m.BestHits, m.AtLeast3, m.AtLeast4, m.AtLeast5, m.BlueAny}
}
func metricNames() []string {
	return []string{"20注红球总命中", "单期最佳红球命中", "至少一注3+", "至少一注4+", "至少一注5+", "至少一注蓝球命中"}
}

func inferAll(folds []FoldResult, reps, block int, seed int64) []MetricInference {
	names := metricNames()
	diffs := make([][]float64, len(names))
	model := make([]float64, len(names))
	random := make([]float64, len(names))
	for _, f := range folds {
		mv, rv, dv := metricValues(f.Model), metricValues(f.RandomMean), metricValues(f.Delta)
		for j := range names {
			model[j] += mv[j]
			random[j] += rv[j]
			diffs[j] = append(diffs[j], dv[j])
		}
	}
	out := make([]MetricInference, len(names))
	for j, name := range names {
		n := float64(len(folds))
		mean := meanFloat(diffs[j])
		lo, hi, p := movingBlockInference(diffs[j], reps, block, deriveSeed(seed, int64(700+j)))
		out[j] = MetricInference{Name: name, ModelMean: model[j] / n, RandomMean: random[j] / n, Delta: mean, CILow: lo, CIHigh: hi, PValue: p}
	}
	return out
}

func movingBlockInference(x []float64, reps, block int, seed int64) (float64, float64, float64) {
	n := len(x)
	if n == 0 {
		return 0, 0, 1
	}
	if block < 1 {
		block = 1
	}
	if block > n {
		block = n
	}
	obs := meanFloat(x)
	rng := newRNG(seed)
	ci := make([]float64, reps)
	nullExceed := 0
	centered := make([]float64, n)
	for i, v := range x {
		centered[i] = v - obs
	}
	for b := 0; b < reps; b++ {
		sample := make([]float64, 0, n)
		nullSample := make([]float64, 0, n)
		for len(sample) < n {
			start := rng.r.Intn(n)
			for k := 0; k < block && len(sample) < n; k++ {
				idx := (start + k) % n
				sample = append(sample, x[idx])
				nullSample = append(nullSample, centered[idx])
			}
		}
		ci[b] = meanFloat(sample)
		if math.Abs(meanFloat(nullSample)) >= math.Abs(obs) {
			nullExceed++
		}
	}
	sort.Float64s(ci)
	return quantileSorted(ci, 0.025), quantileSorted(ci, 0.975), float64(nullExceed+1) / float64(reps+1)
}

func meanFloat(x []float64) float64 {
	if len(x) == 0 {
		return 0
	}
	s := 0.0
	for _, v := range x {
		s += v
	}
	return s / float64(len(x))
}
func quantileSorted(x []float64, p float64) float64 {
	if len(x) == 0 {
		return 0
	}
	if p <= 0 {
		return x[0]
	}
	if p >= 1 {
		return x[len(x)-1]
	}
	pos := p * float64(len(x)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	if lo == hi {
		return x[lo]
	}
	return x[lo] + (x[hi]-x[lo])*(pos-float64(lo))
}

func applyHolm(xs []MetricInference) {
	type item struct {
		i int
		p float64
	}
	order := make([]item, len(xs))
	for i := range xs {
		order[i] = item{i, xs[i].PValue}
	}
	sort.Slice(order, func(i, j int) bool { return order[i].p < order[j].p })
	prev := 0.0
	for rank, it := range order {
		adj := float64(len(xs)-rank) * it.p
		if adj > 1 {
			adj = 1
		}
		if adj < prev {
			adj = prev
		}
		prev = adj
		xs[it.i].HolmP = adj
	}
}

func writeFoldCSV(path string, folds []FoldResult) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	header := []string{"fold", "issue", "date", "train_periods", "model_tickets", "random_reps"}
	for _, p := range []string{"model", "random_mean", "delta"} {
		for _, m := range []string{"total_red_hits", "best_red_hits", "any_3plus", "any_4plus", "any_5plus", "any_blue_hit", "red_coverage"} {
			header = append(header, p+"_"+m)
		}
	}
	if err = w.Write(header); err != nil {
		return err
	}
	for _, x := range folds {
		row := []string{strconv.Itoa(x.Index), x.Issue, x.Date, strconv.Itoa(x.TrainN), strconv.Itoa(x.TicketN), strconv.Itoa(x.RandomReps)}
		for _, m := range []PortfolioMetrics{x.Model, x.RandomMean, x.Delta} {
			for _, v := range []float64{m.TotalHits, m.BestHits, m.AtLeast3, m.AtLeast4, m.AtLeast5, m.BlueAny, m.RedCover} {
				row = append(row, fmt.Sprintf("%.6f", v))
			}
		}
		if err = w.Write(row); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}

func writeSummaryCSV(path string, xs []MetricInference, n int, hash string, seed int64) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{"metric", "model_mean", "random_mean", "delta_model_minus_random", "block_bootstrap_ci_low", "block_bootstrap_ci_high", "two_sided_block_bootstrap_p", "holm_adjusted_p", "test_periods", "data_sha256", "seed"})
	for _, x := range xs {
		_ = w.Write([]string{x.Name, fmt.Sprintf("%.6f", x.ModelMean), fmt.Sprintf("%.6f", x.RandomMean), fmt.Sprintf("%.6f", x.Delta),
			fmt.Sprintf("%.6f", x.CILow), fmt.Sprintf("%.6f", x.CIHigh), fmt.Sprintf("%.6f", x.PValue), fmt.Sprintf("%.6f", x.HolmP),
			strconv.Itoa(n), hash, strconv.FormatInt(seed, 10)})
	}
	w.Flush()
	return w.Error()
}

func printSegments(folds []FoldResult) {
	n := len(folds)
	if n == 0 {
		return
	}
	for q := 0; q < 4; q++ {
		start := q * n / 4
		end := (q + 1) * n / 4
		if end <= start {
			continue
		}
		var d PortfolioMetrics
		for _, f := range folds[start:end] {
			d = addMetrics(d, f.Delta)
		}
		d = scaleMetrics(d, 1/float64(end-start))
		fmt.Printf("第%d段（%s—%s，%d期）：总命中差 %+0.4f | 最佳命中差 %+0.4f | 3+差 %+0.4f | 4+差 %+0.4f | 5+差 %+0.4f | 蓝球差 %+0.4f\n",
			q+1, folds[start].Issue, folds[end-1].Issue, end-start, d.TotalHits, d.BestHits, d.AtLeast3, d.AtLeast4, d.AtLeast5, d.BlueAny)
	}
}

func writeReport(path string, folds []FoldResult, xs []MetricInference, first, last Record, hash string,
	minTrain, randomReps, bootstrap, block int, seed int64, short, long int, half, redPrior, bluePrior float64, pool, attempts, maxOverlap int, counts [8]int) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# 双色球严格滚动验证 V2.9 报告\n\n")
	fmt.Fprintf(&b, "## 实验身份\n\n- 数据SHA256：`%s`\n- 测试区间：`%s` 至 `%s`（%d期）\n- 最少训练历史：%d期；首个训练窗口：%d期；训练方式：扩展窗口，每个目标期只使用此前数据\n- 随机基准：每期%d批20注，红球组合唯一且最大重合不超过%d\n- 移动区块Bootstrap：%d次，区块长度%d；Seed：`%d`\n- 模型参数：短窗%d、长窗%d、衰减半衰期%.2f、红先验%.2f、蓝先验%.2f、候选池%d、尝试下限%d、策略分配%v\n\n",
		hash, first.Issue, last.Issue, len(folds), minTrain, folds[0].TrainN, randomReps, maxOverlap, bootstrap, block, seed, short, long, half, redPrior, bluePrior, pool, attempts, counts)
	b.WriteString("## 总体结果\n\n| 指标 | 模型均值 | 随机均值 | 差值 | 区块Bootstrap 95% CI | 原始p | Holm校正p |\n|---|---:|---:|---:|---:|---:|---:|\n")
	for _, x := range xs {
		fmt.Fprintf(&b, "| %s | %.4f | %.4f | %+.4f | [%+.4f, %+.4f] | %.4f | %.4f |\n", x.Name, x.ModelMean, x.RandomMean, x.Delta, x.CILow, x.CIHigh, x.PValue, x.HolmP)
	}
	b.WriteString("\n## 时间分段稳定性\n\n| 分段 | 测试期数 | 总红球命中差 | 最佳命中差 | 3+差 | 4+差 | 5+差 | 蓝球差 |\n|---|---:|---:|---:|---:|---:|---:|---:|\n")
	n := len(folds)
	for q := 0; q < 4; q++ {
		st := q * n / 4
		en := (q + 1) * n / 4
		if en <= st {
			continue
		}
		var d PortfolioMetrics
		for _, f := range folds[st:en] {
			d = addMetrics(d, f.Delta)
		}
		d = scaleMetrics(d, 1/float64(en-st))
		fmt.Fprintf(&b, "| 第%d段（%s—%s） | %d | %+.4f | %+.4f | %+.4f | %+.4f | %+.4f | %+.4f |\n", q+1, folds[st].Issue, folds[en-1].Issue, en-st, d.TotalHits, d.BestHits, d.AtLeast3, d.AtLeast4, d.AtLeast5, d.BlueAny)
	}
	b.WriteString("\n## 解释与限制\n\n")
	b.WriteString("- 所有差值均为模型减去同约束随机基准；正数代表模型在对应指标上较高。\n")
	b.WriteString("- 区间与p值采用按时间顺序的移动区块Bootstrap，以降低相邻期依赖对普通独立抽样推断的影响；仍属于近似推断。\n")
	b.WriteString("- 六项指标使用Holm方法校正多重比较。不要只挑原始p值较小的指标宣称有效。\n")
	b.WriteString("- 本报告中的历史滚动测试区间此前已被用于观察、调试或比较模型，因此不是从未查看过的封存测试集；应视为探索性结果。\n")
	b.WriteString("- 真正的前瞻性验证应冻结代码版本、参数、随机种子及每期预测档案，在未来开奖前保存预测，开奖后只结算，不回头修改该批参数。\n")
	b.WriteString("- 任何历史优势都不保证未来中奖；公平独立开奖下，单注红球组合概率仍为1/C(33,6)，蓝球概率为1/16。\n")
	return os.WriteFile(path, []byte(b.String()), 0644)
}

func fileSHA256(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}
