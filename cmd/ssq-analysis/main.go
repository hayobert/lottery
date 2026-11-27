// 双色球历史统计与规律分析系统 V3.1
// 规则：红球 01-33 选6（不放回），蓝球 01-16 选1。
// 本程序输出历史频率、条件频率、平滑估计和结构分布；所有历史概率均为描述性统计，非未来开奖保证。
package main

import (
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"math"
	"math/rand"
	"os"
	"sort"
	"strconv"
	"strings"
)

const (
	RedMin  = 1
	RedMax  = 33
	RedPick = 6
	BlueMin = 1
	BlueMax = 16
)

type Draw struct {
	Issue, Date string
	Red         [RedPick]int
	Blue        int
}
type Options struct {
	Data             string
	Window           int
	Top              int
	MC               int
	Seed             int64
	CandidateN       int
	Bootstrap        int
	BlockLength      int
	CycleWindows     string
	CycleOut         string
	FusionOut        string
	FusionBacktest   int
	FusionCandidates int
}
type NumberStat struct {
	Number, Count, CurrentMiss, MaxGap, RollingCount         int
	Expected, Diff, Z, Empirical, Smoothed, AvgGap, GapSlope float64
	GapSamples                                               int
	GapSlopeSE, GapSlopeLow, GapSlopeHigh                    float64
	Cond1, Cond3, Cond5, Cond10                              float64
	CondN1, CondN3, CondN5, CondN10                          int
	AtLeast1, AtLeast3, AtLeast5, AtLeast10                  float64
	AtLeastN1, AtLeastN3, AtLeastN5, AtLeastN10              int
	Future3, Future5                                         float64
	Cond1Low, Cond1High, Cond3Low, Cond3High                 float64
	Cond5Low, Cond5High, Cond10Low, Cond10High               float64
	AtLeast5Low, AtLeast5High, Future3Low, Future3High       float64
	Future5Low, Future5High                                  float64
	FutureN3, FutureN5                                       int
}
type BlueStat struct {
	Number, Count, CurrentMiss, RollingCount int
	Empirical, Smoothed                      float64
	ValidDraws, RollingValidDraws            int
}
type PairStat struct {
	A, B, Count          int
	CondAB, CondBA, Lift float64
}
type StructStats struct {
	SumMean, SumSD, SpanMean, SpanSD float64
	Dist                             map[string]int
	Repeat                           map[int]int
	Consecutive                      map[string]int
}
type MarkovStat struct {
	Number, PrevPresent, PrevAbsent, AfterPresent, AfterAbsent int
	PAfterPresent, PAfterAbsent                                float64
}
type MonteStat struct {
	Observed float64
	PValue   float64
}

func main() {
	opt := Options{}
	flag.StringVar(&opt.Data, "data", "ssq_history_800.csv", "历史开奖CSV")
	flag.IntVar(&opt.Window, "window", 30, "近期窗口期数")
	flag.IntVar(&opt.Top, "top", 33, "红球排行榜显示数量（最大33）")
	flag.IntVar(&opt.MC, "mc", 10000, "蒙特卡洛模拟次数")
	flag.Int64Var(&opt.Seed, "seed", 20261125, "固定随机种子")
	flag.IntVar(&opt.CandidateN, "candidates", 20, "候选组合数量")
	flag.IntVar(&opt.Bootstrap, "bootstrap", 2000, "未来窗口移动区块Bootstrap次数")
	flag.IntVar(&opt.BlockLength, "block-length", 5, "移动区块长度（期）")
	flag.StringVar(&opt.CycleWindows, "cycle-windows", "30,60,100,200,400,800", "多周期滚动窗口（期数，逗号分隔）")
	flag.StringVar(&opt.CycleOut, "cycle-out", "outputs/analysis/v31_cycle_ranking.csv", "多周期排行CSV输出路径")
	flag.StringVar(&opt.FusionOut, "fusion-out", "outputs/analysis/v31_fusion_recommendations.csv", "双模型融合推荐CSV输出路径")
	flag.IntVar(&opt.FusionBacktest, "fusion-backtest", 200, "融合推荐滚动样本外回测期数；0表示跳过")
	flag.IntVar(&opt.FusionCandidates, "fusion-candidates", 5000, "融合候选池规模")
	flag.Parse()
	draws, err := LoadDraws(opt.Data)
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取数据失败:", err)
		os.Exit(1)
	}
	if len(draws) < 2 {
		fmt.Fprintln(os.Stderr, "有效开奖数据不足，至少需要2期")
		os.Exit(1)
	}
	if opt.Window < 1 {
		opt.Window = 30
	}
	if opt.Top < 1 {
		opt.Top = 33
	}
	if opt.Top > 33 {
		opt.Top = 33
	}
	if opt.MC < 0 {
		opt.MC = 0
	}
	if opt.Bootstrap < 100 {
		opt.Bootstrap = 100
	}
	if opt.BlockLength < 1 {
		opt.BlockLength = 1
	}
	fmt.Println("========== 双色球历史统计与规律分析 V3.1 ==========")
	fmt.Printf("数据文件：%s | 有效期数：%d | 历史期号：%s → %s\n", opt.Data, len(draws), draws[0].Issue, draws[len(draws)-1].Issue)
	fmt.Printf("最近一期：%s | 红球：%v | 蓝球：%02d\n", draws[len(draws)-1].Issue, draws[len(draws)-1].Red, draws[len(draws)-1].Blue)
	fmt.Printf("理论边际概率：单个红球 %.4f%%；单个蓝球 %.4f%%\n", 100*float64(RedPick)/RedMax, 100.0/BlueMax)
	red := AnalyzeRed(draws, opt.Window)
	applyFutureBlockBootstrap(red, draws, opt.Bootstrap, opt.BlockLength, opt.Seed)
	blue := AnalyzeBlue(draws, opt.Window)
	PrintRedRanking(red, opt.Top)
	PrintBlueRanking(blue)
	PrintMultiWindowRates(draws)
	PrintGapConditions(red)
	PrintBlueDiagnostics(draws, blue)
	PrintStructures(draws)
	PrintSecondOrderMarkov(draws)
	PrintPairs(draws, 20)
	PrintMarkov(draws)
	PrintACF(draws, 8)
	PrintMonteCarlo(draws, opt.MC, opt.Seed)
	PrintCandidates(draws, red, opt.CandidateN, opt.Seed)
	windows, werr := parseCycleWindows(opt.CycleWindows)
	if werr != nil {
		fmt.Fprintln(os.Stderr, "周期窗口参数错误：", werr)
		os.Exit(1)
	}
	cycleRows := AnalyzeCycleWindows(draws, windows)
	PrintCycleAnalysis(cycleRows)
	if err := WriteCycleCSV(opt.CycleOut, cycleRows); err != nil {
		fmt.Fprintln(os.Stderr, "写入多周期排行失败：", err)
		os.Exit(1)
	}
	fmt.Println("多周期排行已保存：", opt.CycleOut)
	weights := reliabilityWeights(draws, windows)
	fmt.Println("\n===== 多周期自适应权重（按样本量与窗口间稳定性计算） =====")
	for _, w := range windows {
		if v, ok := weights[w]; ok {
			fmt.Printf("%4d期：%.2f%%\n", w, v*100)
		}
	}
	fusion := GenerateAdaptiveFusion(draws, windows, opt.FusionCandidates, opt.Seed)
	PrintAdaptiveFusion(fusion)
	if err := WriteAdaptiveFusion(opt.FusionOut, draws[len(draws)-1], fusion); err != nil {
		fmt.Fprintln(os.Stderr, "写入融合推荐失败：", err)
		os.Exit(1)
	}
	fmt.Println("双模型融合推荐已保存：", opt.FusionOut)
	if opt.FusionBacktest > 0 {
		RunAdaptiveFusionBacktest(draws, windows, opt.FusionBacktest, opt.FusionCandidates, opt.Seed)
	}
	fmt.Println("\n说明：历史频率、遗漏条件频率、回归趋势均是历史样本统计；公平独立开奖下，号码遗漏不会提高下一期理论概率。")
}

func LoadDraws(path string) ([]Draw, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.FieldsPerRecord = -1
	rows, e := r.ReadAll()
	if e != nil {
		return nil, e
	}
	out := make([]Draw, 0, len(rows))
	seenIssue := map[string]bool{}
	for ri, row := range rows {
		for i := range row {
			row[i] = strings.TrimSpace(strings.TrimPrefix(row[i], "\ufeff"))
		}
		if len(row) == 0 {
			continue
		}
		low := strings.ToLower(strings.Join(row, ","))
		if ri == 0 && (strings.Contains(low, "issue") || strings.Contains(low, "期号")) {
			continue
		}
		d, ok := parseRow(row)
		if !ok {
			continue
		}
		if d.Issue != "" {
			if seenIssue[d.Issue] {
				return nil, fmt.Errorf("发现重复期号 %s", d.Issue)
			}
			seenIssue[d.Issue] = true
		}
		out = append(out, d)
	}
	if len(out) == 0 {
		return nil, errors.New("未找到符合双色球格式的记录")
	}
	// 若期号均可转整数且明显倒序，则自动翻转。
	if len(out) > 1 {
		a, e1 := strconv.ParseInt(out[0].Issue, 10, 64)
		b, e2 := strconv.ParseInt(out[len(out)-1].Issue, 10, 64)
		if e1 == nil && e2 == nil && a > b {
			reverseDraws(out)
		}
	}
	return out, nil
}
func parseRow(row []string) (Draw, bool) {
	var d Draw
	if len(row) < 2 {
		return d, false
	}
	d.Issue = strings.TrimSpace(row[0])
	// 标准格式：issue,date,red1..red6,blue
	if len(row) >= 9 {
		d.Date = strings.TrimSpace(row[1])
		ok := true
		for i := 0; i < 6; i++ {
			n, e := strconv.Atoi(strings.TrimSpace(row[i+2]))
			if e != nil {
				ok = false
				break
			}
			d.Red[i] = n
		}
		if ok {
			blueText := strings.TrimSpace(row[8])
			if blueText == "" {
				d.Blue = 0 // 蓝球缺失：保留红球记录，蓝球统计单独排除。
				return d, validDraw(d)
			}
			n, e := strconv.Atoi(blueText)
			if e == nil {
				d.Blue = n
				return d, validDraw(d)
			}
		}
	}
	// 7列：issue,red1..red6,blue；8列：issue,date,6红,蓝（已由上面覆盖）
	if len(row) >= 7 {
		start := 1
		if len(row) >= 8 {
			start = 2
		}
		if start+6 < len(row) {
			ok := true
			for i := 0; i < 6; i++ {
				n, e := strconv.Atoi(strings.TrimSpace(row[start+i]))
				if e != nil {
					ok = false
					break
				}
				d.Red[i] = n
			}
			if ok {
				n, e := strconv.Atoi(strings.TrimSpace(row[start+6]))
				if e == nil {
					d.Blue = n
					return d, validDraw(d)
				}
			}
		}
	}
	// 两列格式：issue,"01 05 09 12 22 33"；可选第三列蓝球。
	text := strings.NewReplacer(",", " ", "，", " ", "\t", " ", ";", " ").Replace(strings.TrimSpace(row[1]))
	fs := strings.Fields(text)
	if len(fs) == 7 {
		ok := true
		for i := 0; i < 6; i++ {
			n, e := strconv.Atoi(fs[i])
			if e != nil {
				ok = false
				break
			}
			d.Red[i] = n
		}
		if ok {
			n, e := strconv.Atoi(fs[6])
			if e == nil {
				d.Blue = n
				return d, validDraw(d)
			}
		}
	}
	if len(fs) == 6 {
		ok := true
		for i := 0; i < 6; i++ {
			n, e := strconv.Atoi(fs[i])
			if e != nil {
				ok = false
				break
			}
			d.Red[i] = n
		}
		if ok {
			if len(row) >= 3 {
				d.Blue, _ = strconv.Atoi(strings.TrimSpace(row[2]))
			}
			return d, validDraw(d)
		}
	}
	return d, false
}
func validDraw(d Draw) bool {
	seen := map[int]bool{}
	for _, n := range d.Red {
		if n < 1 || n > 33 || seen[n] {
			return false
		}
		seen[n] = true
	}
	sort.Ints(d.Red[:])
	return d.Blue >= 0 && d.Blue <= 16
}
func reverseDraws(x []Draw) {
	for i, j := 0, len(x)-1; i < j; i, j = i+1, j-1 {
		x[i], x[j] = x[j], x[i]
	}
}
func has(d Draw, n int) bool {
	for _, x := range d.Red {
		if x == n {
			return true
		}
	}
	return false
}
func meanSD(x []float64) (float64, float64) {
	if len(x) == 0 {
		return 0, 0
	}
	m := 0.0
	for _, v := range x {
		m += v
	}
	m /= float64(len(x))
	s := 0.0
	for _, v := range x {
		s += (v - m) * (v - m)
	}
	if len(x) > 1 {
		s = math.Sqrt(s / float64(len(x)-1))
	} else {
		s = 0
	}
	return m, s
}
func AnalyzeRed(ds []Draw, w int) []NumberStat {
	n := len(ds)
	counts := make([]int, 34)
	last := make([]int, 34)
	gaps := make([][]int, 34)
	for i := 1; i <= 33; i++ {
		last[i] = -1
	}
	for t, d := range ds {
		for _, v := range d.Red {
			counts[v]++
			if last[v] >= 0 {
				gaps[v] = append(gaps[v], t-last[v])
			}
			last[v] = t
		}
	}
	start := n - w
	if start < 0 {
		start = 0
	}
	roll := make([]int, 34)
	for t := start; t < n; t++ {
		for _, v := range ds[t].Red {
			roll[v]++
		}
	}
	p := 6.0 / 33
	exp := float64(n) * p
	den := math.Sqrt(float64(n) * p * (1 - p))
	out := make([]NumberStat, 0, 33)
	for v := 1; v <= 33; v++ {
		miss := n - 1 - last[v]
		if last[v] < 0 {
			miss = n
		}
		avg, maxg, slope := gapStats(gaps[v])
		slopeSE, slopeLow, slopeHigh := linearSlopeCI(gaps[v])
		z := 0.0
		if den > 0 {
			z = (float64(counts[v]) - exp) / den
		}
		stat := NumberStat{Number: v, Count: counts[v], CurrentMiss: miss, MaxGap: maxg, RollingCount: roll[v], Expected: exp, Diff: float64(counts[v]) - exp, Z: z, Empirical: float64(counts[v]) / float64(n), Smoothed: (float64(counts[v]) + 1) / (float64(n) + 33.0/6), AvgGap: avg, GapSlope: slope, GapSamples: len(gaps[v]), GapSlopeSE: slopeSE, GapSlopeLow: slopeLow, GapSlopeHigh: slopeHigh}
		stat.Cond1, stat.CondN1 = conditionalAfterMiss(ds, v, 1)
		stat.Cond3, stat.CondN3 = conditionalAfterMiss(ds, v, 3)
		stat.Cond5, stat.CondN5 = conditionalAfterMiss(ds, v, 5)
		stat.Cond10, stat.CondN10 = conditionalAfterMiss(ds, v, 10)
		stat.AtLeast1, stat.AtLeastN1 = conditionalAtLeastMiss(ds, v, 1)
		stat.AtLeast3, stat.AtLeastN3 = conditionalAtLeastMiss(ds, v, 3)
		stat.AtLeast5, stat.AtLeastN5 = conditionalAtLeastMiss(ds, v, 5)
		stat.AtLeast10, stat.AtLeastN10 = conditionalAtLeastMiss(ds, v, 10)
		stat.Future3, stat.FutureN3 = futureWithin(ds, v, 3)
		stat.Future5, stat.FutureN5 = futureWithin(ds, v, 5)
		stat.Cond1Low, stat.Cond1High = wilsonInterval(int(math.Round(stat.Cond1*float64(stat.CondN1))), stat.CondN1)
		stat.Cond3Low, stat.Cond3High = wilsonInterval(int(math.Round(stat.Cond3*float64(stat.CondN3))), stat.CondN3)
		stat.Cond5Low, stat.Cond5High = wilsonInterval(int(math.Round(stat.Cond5*float64(stat.CondN5))), stat.CondN5)
		stat.Cond10Low, stat.Cond10High = wilsonInterval(int(math.Round(stat.Cond10*float64(stat.CondN10))), stat.CondN10)
		stat.AtLeast5Low, stat.AtLeast5High = wilsonInterval(int(math.Round(stat.AtLeast5*float64(stat.AtLeastN5))), stat.AtLeastN5)
		stat.Future3Low, stat.Future3High = wilsonInterval(int(math.Round(stat.Future3*float64(stat.FutureN3))), stat.FutureN3)
		stat.Future5Low, stat.Future5High = wilsonInterval(int(math.Round(stat.Future5*float64(stat.FutureN5))), stat.FutureN5)
		out = append(out, stat)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Smoothed == out[j].Smoothed {
			return out[i].Number < out[j].Number
		}
		return out[i].Smoothed > out[j].Smoothed
	})
	return out
}
func gapStats(g []int) (float64, int, float64) {
	if len(g) == 0 {
		return 0, 0, 0
	}
	sum, max := 0, 0
	for _, x := range g {
		sum += x
		if x > max {
			max = x
		}
	}
	slope := linearSlope(g)
	return float64(sum) / float64(len(g)), max, slope
}
func linearSlope(y []int) float64 {
	n := len(y)
	if n < 2 {
		return 0
	}
	mx := float64(n-1) / 2
	my := 0.0
	for _, v := range y {
		my += float64(v)
	}
	my /= float64(n)
	num, den := 0.0, 0.0
	for i, v := range y {
		x := float64(i) - mx
		num += x * (float64(v) - my)
		den += x * x
	}
	if den == 0 {
		return 0
	}
	return num / den
}

// 对每次历史遗漏段进行条件统计：遗漏长度恰好达到k后，紧接下一期是否出现。
func conditionalAfterMiss(ds []Draw, num, k int) (float64, int) {
	success, total := 0, 0
	miss := 0
	for t := 0; t < len(ds)-1; t++ {
		if has(ds[t], num) {
			miss = 0
		} else {
			miss++
		}
		if miss == k {
			total++
			if has(ds[t+1], num) {
				success++
			}
		}
	}
	if total == 0 {
		return 0, 0
	}
	return float64(success) / float64(total), total
}

// wilsonInterval 返回二项比例的95% Wilson区间；样本量为0时返回[0,1]。
func wilsonInterval(success, total int) (float64, float64) {
	if total <= 0 {
		return 0, 1
	}
	if success < 0 {
		success = 0
	}
	if success > total {
		success = total
	}
	const z = 1.959963984540054
	n := float64(total)
	p := float64(success) / n
	den := 1 + z*z/n
	center := (p + z*z/(2*n)) / den
	half := z * math.Sqrt(p*(1-p)/n+z*z/(4*n*n)) / den
	return math.Max(0, center-half), math.Min(1, center+half)
}

// linearSlopeCI 对历史相邻开奖间隔序列做描述性OLS斜率估计。
// 区间仅是常规回归近似，间隔序列可能存在自相关，不应解释为开奖概率。
func linearSlopeCI(y []int) (se, low, high float64) {
	n := len(y)
	if n < 3 {
		return 0, 0, 0
	}
	mx := float64(n-1) / 2
	my := 0.0
	for _, v := range y {
		my += float64(v)
	}
	my /= float64(n)
	sxx, sxy := 0.0, 0.0
	for i, v := range y {
		x := float64(i) - mx
		sxx += x * x
		sxy += x * (float64(v) - my)
	}
	if sxx == 0 {
		return 0, 0, 0
	}
	slope := sxy / sxx
	sse := 0.0
	for i, v := range y {
		fit := my + slope*(float64(i)-mx)
		d := float64(v) - fit
		sse += d * d
	}
	se = math.Sqrt((sse / float64(n-2)) / sxx)
	// t临界值采用保守近似；自由度较大时趋近1.96。
	t := 1.96
	if n < 10 {
		t = 2.5
	} else if n < 20 {
		t = 2.2
	}
	return se, slope - t*se, slope + t*se
}

func safeDiv(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return a / b
}

// conditionalAtLeastMiss：历史中当前已连续遗漏至少k期时，下一期出现的比例。
func conditionalAtLeastMiss(ds []Draw, num, k int) (float64, int) {
	success, total, miss := 0, 0, 0
	for t := 0; t < len(ds)-1; t++ {
		if has(ds[t], num) {
			miss = 0
		} else {
			miss++
		}
		if miss >= k {
			total++
			if has(ds[t+1], num) {
				success++
			}
		}
	}
	return safeDiv(float64(success), float64(total)), total
}

// futureWithin：在可完整观察的历史起点中，未来h期至少出现一次的比例。
func futureWithin(ds []Draw, num, h int) (float64, int) {
	total, success := 0, 0
	for t := 0; t+h < len(ds); t++ {
		total++
		found := false
		for j := 1; j <= h; j++ {
			if has(ds[t+j], num) {
				found = true
				break
			}
		}
		if found {
			success++
		}
	}
	return safeDiv(float64(success), float64(total)), total
}

// futureWindowIndicators 生成未来h期至少出现一次的0/1序列。相邻窗口重叠，
// 因此不能把每个窗口当作独立伯努利样本使用普通Wilson区间。
func futureWindowIndicators(ds []Draw, num, h int) []float64 {
	values := make([]float64, 0, maxInt(0, len(ds)-h))
	for t := 0; t+h < len(ds); t++ {
		found := false
		for j := 1; j <= h; j++ {
			if has(ds[t+j], num) {
				found = true
				break
			}
		}
		if found {
			values = append(values, 1)
		} else {
			values = append(values, 0)
		}
	}
	return values
}

// movingBlockBootstrapCI 使用循环移动区块Bootstrap保留相邻窗口的局部依赖。
func movingBlockBootstrapCI(values []float64, reps, blockLength int, seed int64) (float64, float64) {
	if len(values) == 0 {
		return 0, 1
	}
	if reps < 100 {
		reps = 100
	}
	if blockLength < 1 {
		blockLength = 1
	}
	if blockLength > len(values) {
		blockLength = len(values)
	}
	r := rand.New(rand.NewSource(seed))
	means := make([]float64, reps)
	for b := 0; b < reps; b++ {
		sum, count := 0.0, 0
		for count < len(values) {
			start := r.Intn(len(values))
			for j := 0; j < blockLength && count < len(values); j++ {
				sum += values[(start+j)%len(values)]
				count++
			}
		}
		means[b] = sum / float64(len(values))
	}
	sort.Float64s(means)
	lo := means[int(0.025*float64(reps))]
	hi := means[minInt(reps-1, int(0.975*float64(reps)))]
	return lo, hi
}

func applyFutureBlockBootstrap(stats []NumberStat, ds []Draw, reps, blockLength int, seed int64) {
	for i := range stats {
		for _, h := range []int{3, 5} {
			values := futureWindowIndicators(ds, stats[i].Number, h)
			lo, hi := movingBlockBootstrapCI(values, reps, blockLength, seed+int64(stats[i].Number*101+h))
			if h == 3 {
				stats[i].Future3Low, stats[i].Future3High = lo, hi
			} else {
				stats[i].Future5Low, stats[i].Future5High = lo, hi
			}
		}
	}
}

func PrintBlueDiagnostics(ds []Draw, blue []BlueStat) {
	valid := 0
	for _, d := range ds {
		if d.Blue >= 1 && d.Blue <= 16 {
			valid++
		}
	}
	fmt.Printf("\n===== 蓝球数据质量 =====\n总期数 %d，有效蓝球期数 %d，缺失 %d\n", len(ds), valid, len(ds)-valid)
	fmt.Println("注：蓝球出现率和平滑率只以有效蓝球期数为分母。")
}

// 二阶转移：条件为前两期是否出现该号码的四种状态。
func sampleLabel(n int) string {
	if n < 20 {
		return "极少样本"
	}
	if n < 50 {
		return "样本偏少"
	}
	return "仅描述性统计"
}

func PrintSecondOrderMarkov(ds []Draw) {
	type cell struct{ n, hit int }
	fmt.Println("\n===== 红球二阶马尔可夫转移（历史条件频率） =====")
	fmt.Println("号码 | 前两期状态(旧→新) | 下一期出现率 | 样本数 | 可靠性提示")
	for num := 1; num <= 33; num++ {
		cells := [4]cell{}
		for t := 2; t < len(ds); t++ {
			a, b, cur := has(ds[t-2], num), has(ds[t-1], num), has(ds[t], num)
			idx := 0
			if a {
				idx += 2
			}
			if b {
				idx++
			}
			cells[idx].n++
			if cur {
				cells[idx].hit++
			}
		}
		for state, c := range cells {
			if c.n == 0 {
				continue
			}
			fmt.Printf("%02d | %d%d | %6.2f%% | %d | %s\n", num, state/2, state%2, 100*safeDiv(float64(c.hit), float64(c.n)), c.n, sampleLabel(c.n))
		}
	}
}

func AnalyzeBlue(ds []Draw, w int) []BlueStat {
	n := len(ds)
	validBlue := 0
	cnt := make([]int, 17)
	last := make([]int, 17)
	roll := make([]int, 17)
	for i := 1; i <= 16; i++ {
		last[i] = -1
	}
	for t, d := range ds {
		if d.Blue >= 1 && d.Blue <= 16 {
			validBlue++
			cnt[d.Blue]++
			last[d.Blue] = t
		}
	}
	st := n - w
	if st < 0 {
		st = 0
	}
	for t := st; t < n; t++ {
		if ds[t].Blue > 0 {
			roll[ds[t].Blue]++
		}
	}
	out := make([]BlueStat, 0, 16)
	for v := 1; v <= 16; v++ {
		miss := n
		if last[v] >= 0 {
			miss = n - 1 - last[v]
		}
		rollingValid := 0
		for t := st; t < n; t++ {
			if ds[t].Blue >= 1 && ds[t].Blue <= 16 {
				rollingValid++
			}
		}
		out = append(out, BlueStat{Number: v, Count: cnt[v], CurrentMiss: miss, RollingCount: roll[v], RollingValidDraws: rollingValid, Empirical: safeDiv(float64(cnt[v]), float64(validBlue)), Smoothed: (float64(cnt[v]) + 1) / (float64(validBlue) + 16), ValidDraws: validBlue})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Smoothed == out[j].Smoothed {
			return out[i].Number < out[j].Number
		}
		return out[i].Smoothed > out[j].Smoothed
	})
	return out
}

func PrintMultiWindowRates(ds []Draw) {
	windows := []int{10, 20, 30, 50, 100}
	fmt.Println("\n===== 红球多窗口出现率排行榜（各窗口独立统计） =====")
	for _, w := range windows {
		start := len(ds) - w
		if start < 0 {
			start = 0
		}
		counts := make([]int, 34)
		for _, d := range ds[start:] {
			for _, n := range d.Red {
				counts[n]++
			}
		}
		den := len(ds) - start
		type item struct{ n, c int }
		items := make([]item, 0, 33)
		for n := 1; n <= 33; n++ {
			items = append(items, item{n, counts[n]})
		}
		sort.Slice(items, func(i, j int) bool {
			if items[i].c == items[j].c {
				return items[i].n < items[j].n
			}
			return items[i].c > items[j].c
		})
		fmt.Printf("-- 最近%d期（有效窗口%d期）--\n", w, den)
		for rank, it := range items {
			fmt.Printf("%2d. %02d 次数%2d 出现率%6.2f%%\n", rank+1, it.n, it.c, 100*safeDiv(float64(it.c), float64(den)))
		}
	}
	fmt.Println("\n===== 蓝球多窗口出现率排行榜（仅计有效蓝球） =====")
	for _, w := range windows {
		start := len(ds) - w
		if start < 0 {
			start = 0
		}
		counts := make([]int, 17)
		den := 0
		for _, d := range ds[start:] {
			if d.Blue >= 1 && d.Blue <= 16 {
				counts[d.Blue]++
				den++
			}
		}
		type item struct{ n, c int }
		items := make([]item, 0, 16)
		for n := 1; n <= 16; n++ {
			items = append(items, item{n, counts[n]})
		}
		sort.Slice(items, func(i, j int) bool {
			if items[i].c == items[j].c {
				return items[i].n < items[j].n
			}
			return items[i].c > items[j].c
		})
		fmt.Printf("-- 最近%d期（有效蓝球%d期）--\n", w, den)
		for rank, it := range items {
			fmt.Printf("%2d. %02d 次数%2d 出现率%6.2f%%\n", rank+1, it.n, it.c, 100*safeDiv(float64(it.c), float64(den)))
		}
	}
}

func PrintRedRanking(s []NumberStat, top int) {
	fmt.Println("\n===== 红球概率排行榜（33个全部按历史平滑频率排序） =====")
	fmt.Println("排名 号码 次数 历史率 平滑率 近窗数 当前遗漏 平均间隔 最大间隔 间隔趋势(95%CI) 间隔样本")
	for i, x := range s {
		if i >= top {
			break
		}
		fmt.Printf("%2d  %02d  %4d  %6.2f%% %6.2f%% %3d %3d %6.2f %3d %+7.3f[%+.3f,%+.3f] %4d\n", i+1, x.Number, x.Count, 100*x.Empirical, 100*x.Smoothed, x.RollingCount, x.CurrentMiss, x.AvgGap, x.MaxGap, x.GapSlope, x.GapSlopeLow, x.GapSlopeHigh, x.GapSamples)
	}
}
func PrintBlueRanking(s []BlueStat) {
	fmt.Println("\n===== 蓝球概率排行榜（16个全部按历史平滑频率排序） =====")
	fmt.Println("排名 号码 次数 有效期数 历史率 平滑率 近窗数/有效数 当前遗漏")
	for i, x := range s {
		fmt.Printf("%2d  %02d  %4d %6d %6.2f%% %6.2f%% %3d/%-3d %3d\n", i+1, x.Number, x.Count, x.ValidDraws, 100*x.Empirical, 100*x.Smoothed, x.RollingCount, x.RollingValidDraws, x.CurrentMiss)
	}
}
func PrintGapConditions(s []NumberStat) {
	fmt.Println("\n===== 红球遗漏条件频率与未来窗口历史频率 =====")
	fmt.Println("说明：条件率为历史经验频率；CI为95% Wilson区间；n为符合条件的历史样本数。")
	fmt.Println("号码 当前遗漏 | 恰好遗漏1期 | 恰好遗漏3期 | 恰好遗漏5期 | 恰好遗漏10期")
	for _, x := range s {
		fmt.Printf("%02d %3d | %5.1f%% n=%-3d CI[%4.1f,%4.1f] | %5.1f%% n=%-3d CI[%4.1f,%4.1f] | %5.1f%% n=%-3d CI[%4.1f,%4.1f] | %5.1f%% n=%-3d CI[%4.1f,%4.1f]\n",
			x.Number, x.CurrentMiss,
			100*x.Cond1, x.CondN1, 100*x.Cond1Low, 100*x.Cond1High,
			100*x.Cond3, x.CondN3, 100*x.Cond3Low, 100*x.Cond3High,
			100*x.Cond5, x.CondN5, 100*x.Cond5Low, 100*x.Cond5High,
			100*x.Cond10, x.CondN10, 100*x.Cond10Low, 100*x.Cond10High)
	}
	fmt.Println("\n号码 | 至少遗漏5期后下一期出现率 | 未来3期至少出现一次（移动区块Bootstrap CI） | 未来5期至少出现一次（移动区块Bootstrap CI）")
	for _, x := range s {
		fmt.Printf("%02d | %5.1f%% n=%-3d CI[%4.1f,%4.1f] | %5.1f%% n=%-3d CI[%4.1f,%4.1f] | %5.1f%% n=%-3d CI[%4.1f,%4.1f]\n",
			x.Number, 100*x.AtLeast5, x.AtLeastN5, 100*x.AtLeast5Low, 100*x.AtLeast5High,
			100*x.Future3, x.FutureN3, 100*x.Future3Low, 100*x.Future3High,
			100*x.Future5, x.FutureN5, 100*x.Future5Low, 100*x.Future5High)
	}
}

func PrintStructures(ds []Draw) {
	s := StructStats{Dist: map[string]int{}, Repeat: map[int]int{}, Consecutive: map[string]int{}}
	sums, spans := []float64{}, []float64{}
	for i, d := range ds {
		sum := 0
		odd, small, z1, z2, z3, prime := 0, 0, 0, 0, 0, 0
		for _, n := range d.Red {
			sum += n
			if n%2 == 1 {
				odd++
			}
			if n <= 16 {
				small++
			}
			if n <= 11 {
				z1++
			} else if n <= 22 {
				z2++
			} else {
				z3++
			}
			if isPrime(n) {
				prime++
			}
		}
		sums = append(sums, float64(sum))
		spans = append(spans, float64(d.Red[5]-d.Red[0]))
		s.Dist[fmt.Sprintf("和值区间%d", sum/10*10)]++
		s.Dist[fmt.Sprintf("奇偶%d:%d", odd, 6-odd)]++
		s.Dist[fmt.Sprintf("大小%d:%d", small, 6-small)]++
		s.Dist[fmt.Sprintf("三区%d:%d:%d", z1, z2, z3)]++
		s.Dist[fmt.Sprintf("质数%d", prime)]++
		run, maxrun, groups := 1, 1, 0
		for j := 1; j < 6; j++ {
			if d.Red[j] == d.Red[j-1]+1 {
				run++
				if run == 2 {
					groups++
				}
				if run > maxrun {
					maxrun = run
				}
			} else {
				run = 1
			}
		}
		label := "无连号"
		if maxrun >= 4 {
			label = "4连及以上"
		} else if maxrun == 3 {
			label = "含3连"
		} else if groups >= 2 {
			label = "两组及以上2连"
		} else if groups == 1 {
			label = "一组2连"
		}
		s.Consecutive[label]++
		if i > 0 {
			s.Repeat[intersection(ds[i-1].Red, d.Red)]++
		}
	}
	s.SumMean, s.SumSD = meanSD(sums)
	s.SpanMean, s.SpanSD = meanSD(spans)
	fmt.Println("\n===== 组合结构历史分布 =====")
	fmt.Printf("和值均值 %.3f 标准差 %.3f | 跨度均值 %.3f 标准差 %.3f\n", s.SumMean, s.SumSD, s.SpanMean, s.SpanSD)
	printMap("连号结构", s.Consecutive, len(ds))
	repeatMap := map[string]int{}
	for k, v := range s.Repeat {
		repeatMap[fmt.Sprintf("%d个重号", k)] = v
	}
	printMap("与上期重号数", repeatMap, maxInt(0, len(ds)-1))
	for _, key := range []string{"奇偶", "大小", "三区", "质数", "和值区间"} {
		m := map[string]int{}
		for k, v := range s.Dist {
			if strings.HasPrefix(k, key) {
				m[k] = v
			}
		}
		printMap(key, m, len(ds))
	}
}
func printMap(title string, m map[string]int, total int) {
	fmt.Println("--", title, "--")
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := m[k]
		den := total
		if den == 0 {
			den = 1
		}
		fmt.Printf("%-18s %5d %6.2f%%\n", k, v, 100*float64(v)/float64(den))
	}
}
func PrintPairs(ds []Draw, top int) {
	ps := make([]PairStat, 0)
	cnt := make([]int, 34)
	co := make([][]int, 34)
	for i := range co {
		co[i] = make([]int, 34)
	}
	for _, d := range ds {
		for _, a := range d.Red {
			cnt[a]++
		}
		for i := 0; i < 6; i++ {
			for j := i + 1; j < 6; j++ {
				a, b := d.Red[i], d.Red[j]
				co[a][b]++
				co[b][a]++
			}
		}
	}
	for a := 1; a <= 33; a++ {
		for b := a + 1; b <= 33; b++ {
			c := co[a][b]
			if c == 0 {
				continue
			}
			pa, pb := float64(cnt[a])/float64(len(ds)), float64(cnt[b])/float64(len(ds))
			qab := float64(c) / float64(len(ds))
			ps = append(ps, PairStat{A: a, B: b, Count: c, CondAB: float64(c) / float64(cnt[a]), CondBA: float64(c) / float64(cnt[b]), Lift: qab / (pa * pb)})
		}
	}
	sort.Slice(ps, func(i, j int) bool {
		if ps[i].Count == ps[j].Count {
			return ps[i].Lift > ps[j].Lift
		}
		return ps[i].Count > ps[j].Count
	})
	fmt.Println("\n===== 两两号码共现排行（前若干组） =====")
	for i, p := range ps {
		if i >= top {
			break
		}
		fmt.Printf("%02d-%02d 次数%3d P(B|A)%6.2f%% P(A|B)%6.2f%% Lift %.3f\n", p.A, p.B, p.Count, 100*p.CondAB, 100*p.CondBA, p.Lift)
	}
}
func PrintMarkov(ds []Draw) {
	stats := make([]MarkovStat, 0, 33)
	for n := 1; n <= 33; n++ {
		s := MarkovStat{Number: n}
		for t := 1; t < len(ds); t++ {
			prev := has(ds[t-1], n)
			cur := has(ds[t], n)
			if prev {
				s.PrevPresent++
				if cur {
					s.AfterPresent++
				}
			} else {
				s.PrevAbsent++
				if cur {
					s.AfterAbsent++
				}
			}
		}
		if s.PrevPresent > 0 {
			s.PAfterPresent = float64(s.AfterPresent) / float64(s.PrevPresent)
		}
		if s.PrevAbsent > 0 {
			s.PAfterAbsent = float64(s.AfterAbsent) / float64(s.PrevAbsent)
		}
		stats = append(stats, s)
	}
	fmt.Println("\n===== 红球一阶马尔可夫转移（历史条件频率） =====")
	sort.Slice(stats, func(i, j int) bool { return stats[i].PAfterPresent > stats[j].PAfterPresent })
	for _, s := range stats {
		fmt.Printf("%02d 上期出现→本期 %.2f%% (n=%d) | 上期未出→本期 %.2f%% (n=%d)\n", s.Number, 100*s.PAfterPresent, s.PrevPresent, 100*s.PAfterAbsent, s.PrevAbsent)
	}
}
func PrintACF(ds []Draw, maxLag int) {
	fmt.Println("\n===== 红球出现序列自相关（平均值） =====")
	for lag := 1; lag <= maxLag && lag < len(ds); lag++ {
		sum := 0.0
		for n := 1; n <= 33; n++ {
			x := make([]float64, len(ds))
			for t, d := range ds {
				if has(d, n) {
					x[t] = 1
				}
			}
			sum += correlation(x, lag)
		}
		fmt.Printf("滞后%2d期：平均ACF %+0.5f\n", lag, sum/33)
	}
}
func correlation(x []float64, lag int) float64 {
	if lag <= 0 || lag >= len(x) {
		return 0
	}
	m := 0.0
	for _, v := range x {
		m += v
	}
	m /= float64(len(x))
	num, d1, d2 := 0.0, 0.0, 0.0
	for i := 0; i+lag < len(x); i++ {
		a, b := x[i]-m, x[i+lag]-m
		num += a * b
		d1 += a * a
		d2 += b * b
	}
	if d1 == 0 || d2 == 0 {
		return 0
	}
	return num / math.Sqrt(d1*d2)
}
func PrintMonteCarlo(ds []Draw, iters int, seed int64) {
	if iters == 0 {
		return
	}
	obs := frequencyChi(ds)
	r := rand.New(rand.NewSource(seed))
	ge := 0
	for k := 0; k < iters; k++ {
		counts := make([]int, 34)
		for range ds {
			p := r.Perm(33)[:6]
			for _, v := range p {
				counts[v+1]++
			}
		}
		x := chiFromCounts(counts, len(ds))
		if x >= obs {
			ge++
		}
	}
	p := (float64(ge) + 1) / (float64(iters) + 1)
	fmt.Printf("\n===== 红球频数均匀性蒙特卡洛 =====\n观测Pearson统计量 %.4f | 模拟次数 %d | 经验右尾p值 %.5f\n", obs, iters, p)
}
func frequencyChi(ds []Draw) float64 {
	c := make([]int, 34)
	for _, d := range ds {
		for _, v := range d.Red {
			c[v]++
		}
	}
	return chiFromCounts(c, len(ds))
}
func chiFromCounts(c []int, n int) float64 {
	e := float64(n) * 6 / 33
	x := 0.0
	for i := 1; i <= 33; i++ {
		d := float64(c[i]) - e
		x += d * d / e
	}
	return x
}
func PrintCandidates(ds []Draw, stats []NumberStat, count int, seed int64) {
	if count <= 0 {
		return
	}
	w := make([]float64, 34)
	for _, s := range stats {
		w[s.Number] = s.Smoothed
	}
	r := rand.New(rand.NewSource(seed + 7919))
	fmt.Println("\n===== 历史频率加权候选（仅供分析，不代表概率优势） =====")
	seen := map[string]bool{}
	made := 0
	for tries := 0; tries < count*100 && made < count; tries++ {
		pool := make([]int, 0, 33)
		for n := 1; n <= 33; n++ {
			pool = append(pool, n)
		}
		chosen := make([]int, 0, 6)
		for k := 0; k < 6; k++ {
			total := 0.0
			for _, v := range pool {
				total += w[v]
			}
			x := r.Float64() * total
			idx := 0
			for i, v := range pool {
				x -= w[v]
				if x <= 0 {
					idx = i
					break
				}
			}
			chosen = append(chosen, pool[idx])
			pool = append(pool[:idx], pool[idx+1:]...)
		}
		sort.Ints(chosen)
		key := fmt.Sprint(chosen)
		if seen[key] {
			continue
		}
		seen[key] = true
		made++
		fmt.Printf("%02d: %02d %02d %02d %02d %02d %02d\n", made, chosen[0], chosen[1], chosen[2], chosen[3], chosen[4], chosen[5])
	}
}
func intersection(a, b [6]int) int {
	n := 0
	for _, x := range a {
		for _, y := range b {
			if x == y {
				n++
				break
			}
		}
	}
	return n
}
func isPrime(n int) bool {
	if n < 2 {
		return false
	}
	for i := 2; i*i <= n; i++ {
		if n%i == 0 {
			return false
		}
	}
	return true
}
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
