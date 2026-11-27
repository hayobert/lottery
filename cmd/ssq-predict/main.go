// 双色球统计预测系统（V3.1项目内保留V2.4预测引擎）
//
// 本程序用于研究双色球历史开奖数据的统计特征、构造多种候选选号策略，
// 并通过逐期滚动回测及真实开奖结算记录模型表现。
//
// 重要边界：
//  1. 双色球每期红球为33选6且不放回，蓝球为16选1。
//  2. 在公平、独立开奖假设下，历史冷热、遗漏和上期结果不会改变下一期理论概率。
//  3. 本程序中的模型权重和组合分数主要用于候选排序，不等于真实中奖概率。
//  4. 任何策略是否优于随机基准，都必须由严格的样本外数据验证，不能由单期开奖判断。
//  5. 固定随机种子可复现实验；随机种子为0时使用当前时间生成种子。
//
// 数据输入支持：
//   - 6列：红球1,红球2,红球3,红球4,红球5,红球6
//   - 7列：上述6个红球 + 蓝球
//   - 9列：期号,日期,红球1,...,红球6,蓝球
//
// 推荐数据顺序为旧期在前、新期在后。程序能识别数字期号倒序时会自动翻转。
//
// 常规运行：
//
//	go run main_v23.go -data ssq_history_800.csv
//
// 开奖后结算：
//
//	go run main_v23.go -settle actual_draw.csv -archive prediction_archive.csv
package main

import (
	"bufio"
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"math/rand"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	PoolSize  = 33
	PickSize  = 6
	BlueSize  = 16
	TotalComb = 1107568 // C(33,6)
)

// Draw 表示一期开奖结果的6个红球；内部统一保存为升序整数。
type Draw [PickSize]int

type Record struct {
	Issue string // 开奖期号；若数据源没有期号则为空。
	Date  string // 开奖日期；若数据源没有日期则为空。
	Red   Draw   // 六个红球，范围1—33且不重复。
	Blue  int    // 蓝球，范围1—16；0表示该记录没有蓝球数据。
}

type Strategy struct {
	ID    string // 策略标识A—H。
	Name  string // 控制台显示的中文策略名称。
	Count int    // 默认分配给该策略的候选注数；实际可由命令行覆盖。
}

// Config 集中管理可实验调节的参数。默认值见 DefaultConfig()，
// 命令行参数可覆盖这些默认值；固定的数学定义常量不在此处调整。
type Config struct {
	RecentShort       int     // 短期频率窗口长度（期）。
	RecentLong        int     // 长期近期频率窗口长度（期），应不小于短期窗口。
	DecayHalfLife     float64 // 指数时间衰减半衰期；越小越强调最近开奖。
	RedPriorStrength  float64 // 红球Beta先验总强度；先验均值固定为6/33。
	BluePriorStrength float64 // 蓝球Beta先验总强度；先验均值固定为1/16。
	BootstrapIter     int     // Bootstrap重抽样次数。
	CandidatePool     int     // 每个策略候选池规模上限。
	CandidateAttempts int     // 每个策略至少尝试生成候选组合的次数。
	MaxOverlap        int     // 不同最终候选注之间允许的最大红球重合数。
	StrategyCounts    [8]int  // A—H八种策略的分配注数，总和必须为20。
}

// DefaultConfig 返回全部实验参数的默认配置。参数含义和推荐实验范围见 PARAMS_V23.md。
func DefaultConfig() Config {
	return Config{
		RecentShort: 30, RecentLong: 80, DecayHalfLife: 30,
		RedPriorStrength: 5, BluePriorStrength: 2,
		BootstrapIter: 1000, CandidatePool: 2500,
		CandidateAttempts: 3000, MaxOverlap: 3,
		StrategyCounts: [8]int{2, 2, 2, 3, 3, 2, 3, 3},
	}
}

// experiment 保存本次运行最终采用的参数配置；main()解析命令行后会更新它。
var experiment = DefaultConfig()

// strategies 定义八种候选生成策略及其默认注数分配；实际分配以-strategy-counts为准。
var strategies = []Strategy{
	{"A", "随机基准", 2},
	{"B", "热号策略", 2},
	{"C", "冷号策略", 2},
	{"D", "冷热均衡", 3},
	{"E", "贝叶斯策略", 3},
	{"F", "时间衰减", 2},
	{"G", "规则约束", 3},
	{"H", "综合集成", 3},
}

type Model struct {
	Weights [PoolSize + 1]float64 // 红球1—33的抽样/排序权重；下标0不使用。
	Blue    [BlueSize + 1]float64 // 蓝球1—16的抽样权重；下标0不使用。
}

type Ticket struct {
	Red        Draw    // 候选红球组合。
	Blue       int     // 候选蓝球。
	Strategy   string  // 生成该注的策略ID（A—H）。
	Score      float64 // 启发式候选分数，不是中奖概率。
	Sum        int     // 红球和值。
	Odd        int     // 奇数个数。
	Zones      [3]int  // 1—11、12—22、23—33三区数量。
	Consec     int     // 相邻连号对数。
	PrevRepeat int     // 与训练样本最后一期的红球重号数。
}

type BacktestStat struct {
	Name           string  // 策略名称。
	N              int     // 有效测试期数。
	HitSum         int     // 全部测试期红球命中数量累计值。
	Hit0           int     // 红球命中0个的测试期数。
	Hit1           int     // 红球命中1个的测试期数。
	Hit2           int     // 红球命中2个的测试期数。
	Hit3           int     // 红球命中3个的测试期数。
	Hit4           int     // 红球命中4个的测试期数。
	Hit5           int     // 红球命中5个的测试期数。
	Hit6           int     // 红球命中6个的测试期数。
	BestSum        int     // 各测试期最佳命中数累计值。
	BlueHit        int     // 蓝球命中次数。
	BlueN          int     // 有效蓝球测试期数。
	Brier          float64 // 红球边际入选概率的Brier分数；越低越好。
	BlueBrier      float64 // 蓝球多分类Brier分数；越低越好。
	LogLoss        float64 // 蓝球Log Loss；越低越好。
	BrierSkill     float64 // 红球Brier技能分，相对均匀基准；大于0优于基准。
	BlueBrierSkill float64 // 蓝球Brier技能分，相对均匀基准；大于0优于基准。
}

// ---------------- 数据读取 ----------------
// 支持：
// 1) 6列：red1,...,red6
// 2) 7列：red1,...,red6,blue
// 3) 9列：issue,date,red1,...,red6,blue（download_ssq_800.py 输出格式）
// 4) 含列名的上述格式。数据要求按旧到新排列；若能识别期号且为倒序则自动翻转。
// loadRecords 读取并校验历史开奖CSV。它负责格式解析、红球去重与范围校验、蓝球范围校验，
// 并在期号可解析且首尾显示倒序时，将记录调整为旧到新。它不会验证数据源是否真实可靠。
func loadRecords(path string) ([]Record, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := csv.NewReader(bufio.NewReader(f))
	r.FieldsPerRecord = -1
	r.TrimLeadingSpace = true
	var records []Record
	lineNo := 0
	for {
		row, e := r.Read()
		if e == io.EOF {
			break
		}
		lineNo++
		if e != nil {
			return nil, fmt.Errorf("第%d行CSV读取失败: %w", lineNo, e)
		}
		if len(row) == 0 {
			continue
		}
		for i := range row {
			row[i] = strings.TrimSpace(strings.TrimPrefix(row[i], "\ufeff"))
		}
		if strings.TrimSpace(strings.Join(row, "")) == "" || strings.HasPrefix(row[0], "#") {
			continue
		}
		// 表头行跳过一次。
		if len(records) == 0 && rowHasHeader(row) {
			continue
		}
		var rec Record
		switch len(row) {
		case 6, 7:
			for i := 0; i < 6; i++ {
				n, pe := strconv.Atoi(row[i])
				if pe != nil {
					return nil, fmt.Errorf("第%d行第%d列不是整数: %q", lineNo, i+1, row[i])
				}
				rec.Red[i] = n
			}
			if len(row) == 7 {
				n, pe := strconv.Atoi(row[6])
				if pe != nil {
					return nil, fmt.Errorf("第%d行蓝球格式错误: %q", lineNo, row[6])
				}
				rec.Blue = n
			}
		case 9:
			rec.Issue, rec.Date = row[0], row[1]
			for i := 0; i < 6; i++ {
				n, pe := strconv.Atoi(row[i+2])
				if pe != nil {
					return nil, fmt.Errorf("第%d行红球格式错误: %q", lineNo, row[i+2])
				}
				rec.Red[i] = n
			}
			n, pe := strconv.Atoi(row[8])
			if pe != nil {
				return nil, fmt.Errorf("第%d行蓝球格式错误: %q", lineNo, row[8])
			}
			rec.Blue = n
		default:
			return nil, fmt.Errorf("第%d行列数为%d；支持6、7或9列", lineNo, len(row))
		}
		sort.Ints(rec.Red[:])
		for i, n := range rec.Red {
			if n < 1 || n > PoolSize {
				return nil, fmt.Errorf("第%d行红球超出1-%d: %d", lineNo, PoolSize, n)
			}
			if i > 0 && rec.Red[i-1] == n {
				return nil, fmt.Errorf("第%d行红球重复: %d", lineNo, n)
			}
		}
		if rec.Blue < 0 || rec.Blue > BlueSize {
			return nil, fmt.Errorf("第%d行蓝球超出1-%d: %d", lineNo, BlueSize, rec.Blue)
		}
		records = append(records, rec)
	}
	if len(records) == 0 {
		return nil, errors.New("没有读取到有效开奖数据")
	}
	// 有期号时检查重复，并在全体期号均为数字的情况下验证整体顺序。
	seenIssues := make(map[string]int, len(records))
	allNumeric := true
	issueNums := make([]int, len(records))
	for i, rec := range records {
		if rec.Issue == "" {
			allNumeric = false
			continue
		}
		if prev, ok := seenIssues[rec.Issue]; ok {
			return nil, fmt.Errorf("期号重复：%s（记录位置%d和%d）", rec.Issue, prev+1, i+1)
		}
		seenIssues[rec.Issue] = i
		n, e := strconv.Atoi(rec.Issue)
		if e != nil {
			allNumeric = false
		} else {
			issueNums[i] = n
		}
	}
	if allNumeric && len(records) >= 2 {
		if issueNums[0] > issueNums[len(issueNums)-1] {
			reverseRecords(records)
			fmt.Println("提示：检测到期号倒序，已自动调整为旧到新。")
			for i := range issueNums {
				issueNums[i] = 0
			}
			for i := range records {
				issueNums[i], _ = strconv.Atoi(records[i].Issue)
			}
		}
		for i := 1; i < len(issueNums); i++ {
			if issueNums[i] <= issueNums[i-1] {
				return nil, fmt.Errorf("期号顺序异常：第%d条记录期号%s不晚于前一条期号%s", i+1, records[i].Issue, records[i-1].Issue)
			}
		}
	}
	return records, nil
}

// rowHasHeader 粗略识别CSV表头，避免把列名误当成开奖号码解析。
func rowHasHeader(row []string) bool {
	for _, s := range row {
		if strings.Contains(strings.ToLower(s), "issue") || strings.Contains(strings.ToLower(s), "red") || strings.Contains(s, "期号") {
			return true
		}
	}
	return false
}

// reverseRecords 原地反转开奖记录顺序。
func reverseRecords(x []Record) {
	for i, j := 0, len(x)-1; i < j; i, j = i+1, j-1 {
		x[i], x[j] = x[j], x[i]
	}
}

// redDraws 从完整开奖记录中提取红球序列，供只关注红球的统计函数使用。
func redDraws(rs []Record) []Draw {
	d := make([]Draw, len(rs))
	for i := range rs {
		d[i] = rs[i].Red
	}
	return d
}

// ---------------- 基础特征 ----------------
// sumOf 计算一注红球的和值。
func sumOf(d Draw) int {
	s := 0
	for _, n := range d {
		s += n
	}
	return s
}

// oddCount 统计一注红球中的奇数个数。
func oddCount(d Draw) int {
	c := 0
	for _, n := range d {
		if n%2 == 1 {
			c++
		}
	}
	return c
}

// bigCount 按本程序的固定口径统计大号个数：17—33为大号。
func bigCount(d Draw) int {
	c := 0
	for _, n := range d {
		if n >= 17 {
			c++
		}
	}
	return c
}

// zoneCounts 按固定三区口径统计号码数量：一区1—11、二区12—22、三区23—33。
func zoneCounts(d Draw) [3]int {
	var z [3]int
	for _, n := range d {
		switch {
		case n <= 11:
			z[0]++
		case n <= 22:
			z[1]++
		default:
			z[2]++
		}
	}
	return z
}

// consecutivePairs 统计相邻差为1的连号对数；例如03、04、05计为2对。
func consecutivePairs(d Draw) int {
	c := 0
	for i := 1; i < len(d); i++ {
		if d[i]-d[i-1] == 1 {
			c++
		}
	}
	return c
}

// contains 判断号码n是否出现在当前六红球中。
func contains(d Draw, n int) bool {
	for _, x := range d {
		if x == n {
			return true
		}
	}
	return false
}

// repeatWithPrev 统计两注红球的交集数量；用于计算与上一期重号或预测命中数。
func repeatWithPrev(a, b Draw) int {
	c := 0
	for _, n := range b {
		if contains(a, n) {
			c++
		}
	}
	return c
}

// drawKey 将已排序的红球组合编码成固定宽度字符串，便于去重和查找。
func drawKey(d Draw) string {
	var b strings.Builder
	for _, n := range d {
		b.WriteString(fmt.Sprintf("%02d", n))
	}
	return b.String()
}

// ---------------- 随机数 ----------------
type RNG struct{ r *rand.Rand }

// newRNG 创建独立随机数发生器。seed=0时采用当前纳秒时间；非0时可复现实验。
func newRNG(seed int64) *RNG {
	if seed == 0 {
		seed = time.Now().UnixNano()
	}
	return &RNG{rand.New(rand.NewSource(seed))}
}

// deriveSeed 从主Seed派生用途独立的随机数流，避免统计模拟次数变化影响最终选号。
func deriveSeed(seed int64, stream int64) int64 {
	x := uint64(seed) + uint64(stream)*0x9e3779b97f4a7c15
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	x ^= x >> 31
	return int64(x)
}

// randomDraw 从1—33中等概率、不放回抽取6个红球，并升序返回。
func (g *RNG) randomDraw() Draw {
	p := g.r.Perm(PoolSize)
	var d Draw
	for i := 0; i < PickSize; i++ {
		d[i] = p[i] + 1
	}
	sort.Ints(d[:])
	return d
}

// randomBlue 从1—16中等概率抽取一个蓝球。
func (g *RNG) randomBlue() int { return g.r.Intn(BlueSize) + 1 }

// ---------------- 频率与概率工具 ----------------
// numberFreq 统计每个红球在给定历史样本中出现的总次数。数组下标0不使用。
func numberFreq(draws []Draw) [PoolSize + 1]int {
	var f [PoolSize + 1]int
	for _, d := range draws {
		for _, n := range d {
			f[n]++
		}
	}
	return f
}

// blueFreq 统计蓝球频数和有效蓝球开奖期数；缺失蓝球（0）不计入分母。
func blueFreq(records []Record) ([BlueSize + 1]int, int) {
	var f [BlueSize + 1]int
	t := 0
	for _, r := range records {
		if r.Blue > 0 {
			f[r.Blue]++
			t++
		}
	}
	return f, t
}

// choose 计算组合数C(n,k)。采用乘法递推，避免直接计算阶乘造成溢出。
func choose(n, k int) float64 {
	if k < 0 || k > n {
		return 0
	}
	if k > n-k {
		k = n - k
	}
	v := 1.0
	for i := 1; i <= k; i++ {
		v *= float64(n-k+i) / float64(i)
	}
	return v
}

// hypergeomPMF 计算超几何分布概率：总体pop个对象中有success个目标，抽draws个，恰好命中k个目标。
func hypergeomPMF(pop, success, draws, k int) float64 {
	den := choose(pop, draws)
	if den == 0 {
		return 0
	}
	return choose(success, k) * choose(pop-success, draws-k) / den
}

// 正则化不完全伽马Q，用于卡方分布尾概率，无需第三方依赖。
// gammaQ 计算正则化不完全伽马函数Q(a,x)，用于得到卡方分布右尾概率。
// 该实现使用级数展开或连分数，避免引入第三方统计库。
func gammaQ(a, x float64) float64 {
	if a <= 0 || x < 0 {
		return math.NaN()
	}
	if x == 0 {
		return 1
	}
	const eps = 1e-14
	const maxIter = 10000
	const tiny = 1e-300
	lg, _ := math.Lgamma(a)
	logFactor := -x + a*math.Log(x) - lg
	if x < a+1 {
		ap := a
		sum := 1 / a
		del := sum
		for i := 1; i < maxIter; i++ {
			ap++
			del *= x / ap
			sum += del
			if math.Abs(del) < math.Abs(sum)*eps {
				break
			}
		}
		p := sum * math.Exp(logFactor)
		return math.Max(0, math.Min(1, 1-p))
	}
	b := x + 1 - a
	c := 1 / tiny
	d := 1 / b
	h := d
	for i := 1; i < maxIter; i++ {
		an := -float64(i) * (float64(i) - a)
		b += 2
		d = an*d + b
		if math.Abs(d) < tiny {
			d = tiny
		}
		c = b + an/c
		if math.Abs(c) < tiny {
			c = tiny
		}
		d = 1 / d
		del := d * c
		h *= del
		if math.Abs(del-1) < eps {
			break
		}
	}
	return math.Max(0, math.Min(1, math.Exp(logFactor)*h))
}

// chiSquarePValue 将卡方统计量转换为理论卡方分布右尾概率。固定每期抽6个红球时，
// 号码频数存在负相关，因此此理论P值仅作参考；总体显著性优先看合法开奖蒙特卡洛检验。
func chiSquarePValue(x float64, df int) float64 {
	if df <= 0 {
		return 1
	}
	return gammaQ(float64(df)/2, x/2)
}

// chiSquareStatFreq 计算号码频数相对均匀期望的Pearson型卡方统计量。
// 期望频数为t*picks/pool；本函数只返回统计量，不自行断言其理论分布成立。
func chiSquareStatFreq(freq []int, t, pool, picks int) float64 {
	if t <= 0 {
		return 0
	}
	exp := float64(t*picks) / float64(pool)
	s := 0.0
	for n := 1; n <= pool; n++ {
		d := float64(freq[n]) - exp
		s += d * d / exp
	}
	return s
}

// blueChiSquare 计算蓝球频数相对均匀分布的Pearson卡方统计量。
func blueChiSquare(freq [BlueSize + 1]int, t int) float64 {
	if t == 0 {
		return 0
	}
	exp := float64(t) / BlueSize
	s := 0.0
	for n := 1; n <= BlueSize; n++ {
		d := float64(freq[n]) - exp
		s += d * d / exp
	}
	return s
}

// 正则化不完全Beta函数与分位数，用于Beta后验可信区间。
// betaContinuedFraction 计算不完全Beta函数的连分数部分，是正则化Beta函数的数值核心。
func betaContinuedFraction(a, b, x float64) float64 {
	const maxIter = 20000
	const eps = 3e-14
	const tiny = 1e-300
	qab, qap, qam := a+b, a+1, a-1
	c := 1.0
	d := 1 - qab*x/qap
	if math.Abs(d) < tiny {
		d = tiny
	}
	d = 1 / d
	h := d
	for m := 1; m <= maxIter; m++ {
		mf := float64(m)
		m2 := 2 * mf
		aa := mf * (b - mf) * x / ((qam + m2) * (a + m2))
		d = 1 + aa*d
		if math.Abs(d) < tiny {
			d = tiny
		}
		c = 1 + aa/c
		if math.Abs(c) < tiny {
			c = tiny
		}
		d = 1 / d
		h *= d * c
		aa = -(a + mf) * (qab + mf) * x / ((a + m2) * (qap + m2))
		d = 1 + aa*d
		if math.Abs(d) < tiny {
			d = tiny
		}
		c = 1 + aa/c
		if math.Abs(c) < tiny {
			c = tiny
		}
		d = 1 / d
		delta := d * c
		h *= delta
		if math.Abs(delta-1) < eps {
			break
		}
	}
	return h
}

// regularizedBeta 计算正则化不完全Beta函数I_x(a,b)，作为Beta分布累积分布函数。
func regularizedBeta(x, a, b float64) float64 {
	if x <= 0 {
		return 0
	}
	if x >= 1 {
		return 1
	}
	lgA, _ := math.Lgamma(a)
	lgB, _ := math.Lgamma(b)
	lgAB, _ := math.Lgamma(a + b)
	bt := math.Exp(lgAB - lgA - lgB + a*math.Log(x) + b*math.Log1p(-x))
	if x < (a+1)/(a+b+2) {
		return bt * betaContinuedFraction(a, b, x) / a
	}
	return 1 - bt*betaContinuedFraction(b, a, 1-x)/b
}

// betaQuantile 用二分法求Beta(a,b)分布的p分位数。
func betaQuantile(p, a, b float64) float64 {
	lo, hi := 0.0, 1.0
	for i := 0; i < 90; i++ {
		mid := (lo + hi) / 2
		if regularizedBeta(mid, a, b) < p {
			lo = mid
		} else {
			hi = mid
		}
	}
	return (lo + hi) / 2
}

// betaCredibleInterval 返回Beta后验的中央95%可信区间（2.5%与97.5%分位数）。
func betaCredibleInterval(a, b float64) (float64, float64) {
	return betaQuantile(0.025, a, b), betaQuantile(0.975, a, b)
}

// ---------------- 精确理论联合分布枚举 ----------------
type ExactStats struct {
	Sum    [199]int64
	Odd    [7]int64
	Big    [7]int64
	Consec [7]int64
	Zone   map[string]int64
	SumOdd map[string]int64
}

// exactDistribution 穷举全部C(33,6)=1,107,568种红球组合，精确统计和值、奇偶、大小、连号、三区比，
// 以及和值×奇数个数的联合分布。这里是理论组合空间枚举，不使用历史开奖数据。
func exactDistribution() ExactStats {
	x := ExactStats{Zone: map[string]int64{}, SumOdd: map[string]int64{}}
	for a := 1; a <= 28; a++ {
		for b := a + 1; b <= 29; b++ {
			for c := b + 1; c <= 30; c++ {
				for d := c + 1; d <= 31; d++ {
					for e := d + 1; e <= 32; e++ {
						for f := e + 1; f <= 33; f++ {
							v := [6]int{a, b, c, d, e, f}
							sum := a + b + c + d + e + f
							odd := 0
							big := 0
							cons := 0
							z0, z1, z2 := 0, 0, 0
							for i, n := range v {
								if n%2 == 1 {
									odd++
								}
								if n >= 17 {
									big++
								}
								if i > 0 && n-v[i-1] == 1 {
									cons++
								}
								if n <= 11 {
									z0++
								} else if n <= 22 {
									z1++
								} else {
									z2++
								}
							}
							x.Sum[sum]++
							x.Odd[odd]++
							x.Big[big]++
							x.Consec[cons]++
							zk := fmt.Sprintf("%d:%d:%d", z0, z1, z2)
							x.Zone[zk]++
							x.SumOdd[fmt.Sprintf("%d|%d", sum, odd)]++
						}
					}
				}
			}
		}
	}
	return x
}

// printExactStats 输出精确枚举得到的理论结构分布，展示常见结构，不代表这些结构更容易预测下一期。
func printExactStats(x ExactStats) {
	fmt.Println("\n===== 精确组合理论分布（穷举全部33选6） =====")
	for _, k := range []int{0, 1, 2, 3, 4, 5, 6} {
		fmt.Printf("奇数%d个：理论 %.3f%%\n", k, 100*float64(x.Odd[k])/TotalComb)
	}
	fmt.Println("连号对数理论分布：")
	for k := 0; k <= 4; k++ {
		fmt.Printf(" %d对：%.3f%%\n", k, 100*float64(x.Consec[k])/TotalComb)
	}
	keys := make([]string, 0, len(x.Zone))
	for k := range x.Zone {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	fmt.Println("三区比理论分布（出现概率最高的10种）：")
	type kv struct {
		k string
		v int64
	}
	arr := make([]kv, 0, len(keys))
	for _, k := range keys {
		arr = append(arr, kv{k, x.Zone[k]})
	}
	sort.Slice(arr, func(i, j int) bool { return arr[i].v > arr[j].v })
	for i := 0; i < 10 && i < len(arr); i++ {
		fmt.Printf(" %s：%.3f%%\n", arr[i].k, 100*float64(arr[i].v)/TotalComb)
	}
	type jv struct {
		key   string
		count int64
	}
	joint := make([]jv, 0, len(x.SumOdd))
	for k, v := range x.SumOdd {
		joint = append(joint, jv{k, v})
	}
	sort.Slice(joint, func(i, j int) bool { return joint[i].count > joint[j].count })
	fmt.Println("和值×奇数个数联合分布（概率最高的8种结构）：")
	for i := 0; i < 8 && i < len(joint); i++ {
		fmt.Printf(" 和值/奇数=%s：%.3f%%\n", joint[i].key, 100*float64(joint[i].count)/TotalComb)
	}
	fmt.Println("和值理论概率最高的5个和值：")
	type sv struct {
		s int
		c int64
	}
	sums := make([]sv, 0)
	for s, c := range x.Sum {
		if c > 0 {
			sums = append(sums, sv{s, c})
		}
	}
	sort.Slice(sums, func(i, j int) bool { return sums[i].c > sums[j].c })
	for i := 0; i < 5 && i < len(sums); i++ {
		fmt.Printf(" 和值%d：%.3f%%\n", sums[i].s, 100*float64(sums[i].c)/TotalComb)
	}
}

// ---------------- 理论和值分布与描述统计 ----------------
// theoreticalMoments 计算33选6不放回抽样下红球和值的理论均值和标准差。
func theoreticalMoments() (float64, float64) {
	mean := float64(PickSize) * float64(PoolSize+1) / 2
	popVar := (float64(PoolSize*PoolSize) - 1) / 12
	variance := float64(PickSize) * float64(PoolSize-PickSize) / float64(PoolSize-1) * popVar
	return mean, math.Sqrt(variance)
}

// printHist 将整数型统计结果按取值升序打印，同时显示样本数和样本占比。
func printHist(title string, counts map[int]int, total int) {
	keys := make([]int, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	fmt.Println("\n" + title)
	for _, k := range keys {
		fmt.Printf(" %3d：%5d（%6.2f%%）\n", k, counts[k], 100*float64(counts[k])/float64(total))
	}
}

// hist 将整数切片转换为频数表。
func hist(xs []int) map[int]int {
	m := map[int]int{}
	for _, v := range xs {
		m[v]++
	}
	return m
}

// mean 计算整数样本均值；空样本返回0。
func mean(xs []int) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := 0
	for _, v := range xs {
		s += v
	}
	return float64(s) / float64(len(xs))
}

// ---------------- 多重检验 ----------------
// normalTwoSidedP 根据标准正态近似计算双侧P值。
func normalTwoSidedP(z float64) float64 { return math.Erfc(math.Abs(z) / math.Sqrt2) }

type PItem struct {
	N     int
	P     float64
	QHolm float64
	QBH   float64
}

// adjustP 对一组P值同时计算Holm家族错误率校正值和Benjamini-Hochberg FDR校正值。
// 返回结果按原始P值从小到大排序；QHolm和QBH不是新的原始P值。
func adjustP(items []PItem) []PItem {
	x := append([]PItem(nil), items...)
	sort.Slice(x, func(i, j int) bool { return x[i].P < x[j].P })
	m := float64(len(x))
	running := 0.0
	for i := range x {
		v := math.Min(1, (m-float64(i))*x[i].P)
		if v > running {
			running = v
		}
		x[i].QHolm = running
	}
	// BH q-values: reverse cumulative minimum.
	run := 1.0
	for i := len(x) - 1; i >= 0; i-- {
		rank := float64(i + 1)
		v := math.Min(1, x[i].P*m/rank)
		if v < run {
			run = v
		}
		x[i].QBH = run
	}
	return x
}

// ---------------- 检验：红球频率蒙特卡洛、游程、变点 ----------------
// monteCarloFrequency 在公平开奖零假设下重复生成与真实样本同长度的合法33选6开奖，
// 比较模拟卡方统计量是否不小于观测值，返回带加一修正的经验P值。
func monteCarloFrequency(draws []Draw, iter int, g *RNG) float64 {
	t := len(draws)
	freq := numberFreq(draws)
	obs := chiSquareStatFreq(freq[:], t, PoolSize, PickSize)
	ge := 0
	for k := 0; k < iter; k++ {
		var f [PoolSize + 1]int
		for i := 0; i < t; i++ {
			d := g.randomDraw()
			for _, n := range d {
				f[n]++
			}
		}
		if chiSquareStatFreq(f[:], t, PoolSize, PickSize) >= obs {
			ge++
		}
	}
	return float64(ge+1) / float64(iter+1)
}

// runsZ 对指定号码的逐期出现/未出现二元序列执行游程检验，返回带连续性修正的Z统计量。
// 样本过少或方差无效时返回0；多号码同时检验时应结合多重比较校正。
func runsZ(draws []Draw, n int) float64 {
	t := len(draws)
	n1 := 0
	for _, d := range draws {
		if contains(d, n) {
			n1++
		}
	}
	n0 := t - n1
	if n1 < 5 || n0 < 5 || t < 2 {
		return 0
	}
	r := 1
	prev := contains(draws[0], n)
	for i := 1; i < t; i++ {
		cur := contains(draws[i], n)
		if cur != prev {
			r++
		}
		prev = cur
	}
	a, b, T := float64(n1), float64(n0), float64(t)
	mu := 2*a*b/T + 1
	v := 2 * a * b * (2*a*b - T) / (T * T * (T - 1))
	if v <= 0 {
		return 0
	}
	delta := math.Abs(float64(r)-mu) - 0.5
	if delta < 0 {
		delta = 0
	}
	return math.Copysign(delta/math.Sqrt(v), float64(r)-mu)
}

// splitChangeStats 对每个红球扫描所有允许的时间分割点，寻找前后出现率差异最大的标准化统计量。
func splitChangeStats(draws []Draw) [PoolSize + 1]float64 {
	var best [PoolSize + 1]float64
	t := len(draws)
	if t < 30 {
		return best
	}
	for n := 1; n <= PoolSize; n++ {
		total := 0
		for _, d := range draws {
			if contains(d, n) {
				total++
			}
		}
		max := 0.0
		cum := 0
		for k := 10; k <= t-10; k++ {
			if contains(draws[k-1], n) {
				cum++
			}
			p1 := float64(cum) / float64(k)
			p2 := float64(total-cum) / float64(t-k)
			p := (p1*float64(k) + p2*float64(t-k)) / float64(t)
			den := math.Sqrt(math.Max(1e-12, p*(1-p)*(1/float64(k)+1/float64(t-k))))
			z := math.Abs(p1-p2) / den
			if z > max {
				max = z
			}
		}
		best[n] = max
	}
	return best
}

// monteCarloChange 在公平开奖模拟下校准最大变点统计量，返回总体经验P值和各号码观测统计量。
func monteCarloChange(draws []Draw, iter int, g *RNG) (float64, [PoolSize + 1]float64) {
	obs := splitChangeStats(draws)
	maxObs := 0.0
	for n := 1; n <= PoolSize; n++ {
		if obs[n] > maxObs {
			maxObs = obs[n]
		}
	}
	ge := 0
	for i := 0; i < iter; i++ {
		sim := make([]Draw, len(draws))
		for j := range sim {
			sim[j] = g.randomDraw()
		}
		s := splitChangeStats(sim)
		m := 0.0
		for n := 1; n <= PoolSize; n++ {
			if s[n] > m {
				m = s[n]
			}
		}
		if m >= maxObs {
			ge++
		}
	}
	return float64(ge+1) / float64(iter+1), obs
}

// ---------------- 预测模型：8种独立策略 ----------------
// normalizeWeights 将号码权重归一化为总和1；若总权重无效，则回退到均匀权重。
func normalizeWeights(w *[PoolSize + 1]float64) {
	sum := 0.0
	for n := 1; n <= PoolSize; n++ {
		if w[n] < 0.001 {
			w[n] = 0.001
		}
		sum += w[n]
	}
	for n := 1; n <= PoolSize; n++ {
		w[n] /= sum
	}
}

// rankValues 将数值映射为相对排名分数，供不同量纲的特征进行排序融合。
func rankValues(values []float64) [PoolSize + 1]float64 {
	var r [PoolSize + 1]float64
	idx := make([]int, 0, PoolSize)
	for n := 1; n <= PoolSize; n++ {
		idx = append(idx, n)
	}
	sort.Slice(idx, func(i, j int) bool { return values[idx[i]] > values[idx[j]] })
	for rank, n := range idx {
		r[n] = float64(PoolSize-rank) / PoolSize
	}
	return r
}

// invertValues 对数值取反，用于构造与长期频率相反的冷号排名。
func invertValues(values []float64) []float64 {
	out := make([]float64, len(values))
	for i, v := range values {
		out[i] = -v
	}
	return out
}

// buildModels 根据历史红球和蓝球数据构造A—H八种策略所需的权重模型。
// 权重用于候选抽样与组合排序，不是严格校准的下一期号码真实概率。
func buildModels(draws []Draw, records []Record) map[string]Model {
	var freq [PoolSize + 1]int
	freq = numberFreq(draws)
	t := len(draws)
	var recentShort, recentLong, decay [PoolSize + 1]float64
	wShort := minInt(experiment.RecentShort, t)
	wLong := minInt(experiment.RecentLong, t)
	decayDen := 0.0
	for i := t - wShort; i < t; i++ {
		for _, n := range draws[i] {
			recentShort[n]++
		}
	}
	for i := t - wLong; i < t; i++ {
		for _, n := range draws[i] {
			recentLong[n]++
		}
	}
	for i, d := range draws {
		age := t - 1 - i
		w := math.Pow(0.5, float64(age)/experiment.DecayHalfLife)
		decayDen += w
		for _, n := range d {
			decay[n] += w
		}
	}
	p0 := float64(PickSize) / PoolSize
	var hot, cold, balanced, bayes, decayW, rule, ensemble Model
	longVals := make([]float64, PoolSize+1)
	recentVals := make([]float64, PoolSize+1)
	decayVals := make([]float64, PoolSize+1)
	bayesVals := make([]float64, PoolSize+1)
	for n := 1; n <= PoolSize; n++ {
		longVals[n] = float64(freq[n]) / float64(t)
		recentVals[n] = 0.65*float64(recentShort[n])/float64(wShort) + 0.35*float64(recentLong[n])/float64(wLong)
		decayVals[n] = decay[n] / math.Max(decayDen, 1e-12)
		a := float64(freq[n]) + experiment.RedPriorStrength*p0
		b := float64(t-freq[n]) + experiment.RedPriorStrength*(1-p0)
		bayesVals[n] = a / (a + b)
	}
	hotRank := rankValues(longVals)
	coldRank := rankValues(invertValues(longVals))
	neutralVals := make([]float64, PoolSize+1)
	for n := 1; n <= PoolSize; n++ {
		neutralVals[n] = -math.Abs(longVals[n] - p0)
	}
	neutralRank := rankValues(neutralVals)
	recentRank := rankValues(recentVals)
	decayRank := rankValues(decayVals)
	bayesRank := rankValues(bayesVals)
	for n := 1; n <= PoolSize; n++ {
		hot.Weights[n] = 0.15 + 0.85*(0.40*hotRank[n]+0.60*recentRank[n])
		cold.Weights[n] = 0.15 + 0.85*(0.75*coldRank[n]+0.25*(1-recentRank[n]))
		// 冷热均衡偏向长期频率接近理论均值的号码，同时保留近期变化信号。
		balanced.Weights[n] = 0.15 + 0.85*(0.65*neutralRank[n]+0.35*recentRank[n])
		// Beta后验均值用于收缩频率估计；它仍是频数的单调变换，不把它包装成独立信息源。
		bayes.Weights[n] = 0.15 + 0.85*bayesRank[n]
		decayW.Weights[n] = 0.15 + 0.85*decayRank[n]
		rule.Weights[n] = 0.20 + 0.80*(0.30*hotRank[n]+0.25*recentRank[n]+0.20*bayesRank[n]+0.25*decayRank[n])
		// 集成策略对长期冷热、近期、后验收缩和时间衰减分别赋权。
		ensemble.Weights[n] = 0.15 + 0.85*(0.22*hotRank[n]+0.13*coldRank[n]+0.20*recentRank[n]+0.20*bayesRank[n]+0.25*decayRank[n])
	}
	for _, m := range []*Model{&hot, &cold, &balanced, &bayes, &decayW, &rule, &ensemble} {
		normalizeWeights(&m.Weights)
	}
	var random Model
	for n := 1; n <= PoolSize; n++ {
		random.Weights[n] = 1.0 / PoolSize
	}
	bf, bt := blueFreq(records)
	for n := 1; n <= BlueSize; n++ {
		a := float64(bf[n]) + experiment.BluePriorStrength/BlueSize
		b := float64(bt-bf[n]) + experiment.BluePriorStrength*(1-1.0/BlueSize)
		bayesP := a / (a + b)
		var decayBlue, den float64
		for i, r := range records {
			if r.Blue > 0 {
				age := len(records) - 1 - i
				ww := math.Pow(0.5, float64(age)/experiment.DecayHalfLife)
				if r.Blue == n {
					decayBlue += ww
				}
				den += ww
			}
		}
		if den == 0 {
			den = 1
		}
		bayes.Blue[n] = bayesP
		decayW.Blue[n] = 0.5*bayesP + 0.5*decayBlue/den
		hot.Blue[n] = float64(bf[n]+1) / float64(bt+BlueSize)
		cold.Blue[n] = 1 / (1 + float64(bf[n]))
		balanced.Blue[n] = 0.5*hot.Blue[n] + 0.5*cold.Blue[n]
		rule.Blue[n] = bayesP
		ensemble.Blue[n] = 0.35*hot.Blue[n] + 0.20*cold.Blue[n] + 0.25*bayesP + 0.20*decayW.Blue[n]
		random.Blue[n] = 1.0 / BlueSize
	}
	for _, m := range []*Model{&hot, &cold, &balanced, &bayes, &decayW, &rule, &ensemble, &random} {
		sum := 0.0
		for n := 1; n <= BlueSize; n++ {
			if m.Blue[n] <= 0 {
				m.Blue[n] = 1.0 / BlueSize
			}
			sum += m.Blue[n]
		}
		for n := 1; n <= BlueSize; n++ {
			m.Blue[n] /= sum
		}
	}

	return map[string]Model{"A": random, "B": hot, "C": cold, "D": balanced, "E": bayes, "F": decayW, "G": rule, "H": ensemble}
}

// minInt 返回两个整数中的较小值。
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// weightedDraw 按权重进行逐次不放回抽样，抽满6个后升序返回。
// 因为是逐次抽取并移除已选号码，给定权重不等于最终边际入选概率。
func weightedDraw(w [PoolSize + 1]float64, g *RNG) Draw {
	var d Draw
	used := [PoolSize + 1]bool{}
	for i := 0; i < PickSize; i++ {
		total := 0.0
		for n := 1; n <= PoolSize; n++ {
			if !used[n] {
				total += w[n]
			}
		}
		x := g.r.Float64() * total
		chosen := 0
		for n := 1; n <= PoolSize; n++ {
			if used[n] {
				continue
			}
			x -= w[n]
			if x <= 0 {
				chosen = n
				break
			}
		}
		if chosen == 0 {
			for n := 1; n <= PoolSize; n++ {
				if !used[n] {
					chosen = n
					break
				}
			}
		}
		d[i] = chosen
		used[chosen] = true
	}
	sort.Ints(d[:])
	return d
}

// structureScore 根据和值、奇偶、三区、连号、重号等结构特征给候选组合打启发式分数。
// 分数只用于候选排序，不能解释为组合中奖概率。
func structureScore(d Draw, prev *Draw, modelID string) float64 {
	s := sumOf(d)
	odd := oddCount(d)
	z := zoneCounts(d)
	con := consecutivePairs(d)
	score := 0.0
	// 宽松结构偏好，仅作为组合多样性/排序启发，不作为开奖概率。
	if s >= 75 && s <= 150 {
		score += 0.6
	} else {
		score -= 0.15 * math.Abs(float64(s)-112.5) / 20
	}
	if odd >= 2 && odd <= 4 {
		score += 0.25
	} else {
		score -= 0.12
	}
	if z[0] >= 1 && z[1] >= 1 && z[2] >= 1 {
		score += 0.25
	}
	if z[0] >= 1 && z[0] <= 3 && z[1] >= 1 && z[1] <= 3 && z[2] >= 1 && z[2] <= 3 {
		score += 0.2
	}
	if con == 1 {
		score += 0.15
	} else if con > 2 {
		score -= 0.1 * float64(con-2)
	}
	if prev != nil {
		rep := repeatWithPrev(*prev, d)
		if rep == 1 {
			score += 0.12
		} else if rep >= 3 {
			score -= 0.05 * float64(rep-2)
		}
	}
	if modelID == "G" { // 规则策略稍微强化常见结构，但不硬性排除其他结构。
		if s >= 85 && s <= 140 {
			score += 0.25
		}
		if odd == 3 {
			score += 0.12
		}
		if con <= 2 {
			score += 0.08
		}
	}
	return score
}

// modelLogScore 汇总组合中各号码权重的对数分数，避免直接连乘导致数值过小。
func modelLogScore(d Draw, w [PoolSize + 1]float64) float64 {
	s := 0.0
	for _, n := range d {
		s += math.Log(math.Max(w[n], 1e-12))
	}
	return s
}

// generateForStrategy 为指定策略生成count注候选组合，执行去重并计算结构/模型评分。
// existing用于跨策略共享红球组合去重，防止20组中出现相同红球组合。
func generateStrategyPool(id string, model Model, prev *Draw, g *RNG) []Ticket {
	pool := make([]Ticket, 0, experiment.CandidatePool)
	seen := map[string]bool{}
	attempts := maxInt(experiment.CandidateAttempts, experiment.CandidatePool*2)
	for i := 0; i < attempts && len(pool) < experiment.CandidatePool; i++ {
		d := weightedDraw(model.Weights, g)
		key := drawKey(d)
		if seen[key] {
			continue
		}
		seen[key] = true
		score := modelLogScore(d, model.Weights)
		if id == "A" {
			// A策略是纯随机基准，不叠加和值、奇偶、连号等结构偏好。
			score = g.r.Float64()
		} else if id == "G" || id == "H" {
			// 只有规则策略和综合策略应用组合结构启发式评分。
			score += structureScore(d, prev, id)
		}
		pool = append(pool, Ticket{Red: d, Strategy: id, Score: score, Sum: sumOf(d), Odd: oddCount(d), Zones: zoneCounts(d), Consec: consecutivePairs(d)})
	}
	sort.Slice(pool, func(i, j int) bool { return pool[i].Score > pool[j].Score })
	return pool
}

func selectStrategyTickets(pool []Ticket, count int, prev *Draw, g *RNG, existing map[string]Draw) []Ticket {
	if count <= 0 || len(pool) == 0 {
		return nil
	}
	selected := make([]Ticket, 0, count)
	local := map[string]bool{}
	for _, cand := range pool {
		key := drawKey(cand.Red)
		if local[key] {
			continue
		}
		diverse := true
		for _, prior := range existing {
			if repeatWithPrev(prior, cand.Red) > experiment.MaxOverlap {
				diverse = false
				break
			}
		}
		if diverse {
			for _, prior := range selected {
				if repeatWithPrev(prior.Red, cand.Red) > experiment.MaxOverlap {
					diverse = false
					break
				}
			}
		}
		if !diverse {
			continue
		}
		local[key] = true
		selected = append(selected, cand)
		if len(selected) == count {
			break
		}
	}
	// 多样性限制导致不足时，再从同一候选池补齐；不放宽重合限制。
	for _, cand := range pool {
		if len(selected) >= count {
			break
		}
		key := drawKey(cand.Red)
		if local[key] {
			continue
		}
		valid := true
		for _, prior := range existing {
			if repeatWithPrev(prior, cand.Red) > experiment.MaxOverlap {
				valid = false
				break
			}
		}
		if !valid {
			continue
		}
		for _, prior := range selected {
			if repeatWithPrev(prior.Red, cand.Red) > experiment.MaxOverlap {
				valid = false
				break
			}
		}
		if !valid {
			continue
		}
		local[key] = true
		selected = append(selected, cand)
	}
	for i := range selected {
		if prev != nil {
			selected[i].PrevRepeat = repeatWithPrev(*prev, selected[i].Red)
		}
	}
	return selected
}

func selectStrategyTicketsWithModel(pool []Ticket, count int, model Model, prev *Draw, g *RNG, existing map[string]Draw) []Ticket {
	xs := selectStrategyTickets(pool, count, prev, g, existing)
	for i := range xs {
		xs[i].Blue = weightedBlue(model.Blue, g)
	}
	return xs
}

// generateForStrategy 为指定策略生成count注候选组合，执行去重并计算结构/模型评分。
func generateForStrategy(id string, count int, model Model, prev *Draw, g *RNG, existing map[string]Draw) []Ticket {
	pool := generateStrategyPool(id, model, prev, g)
	return selectStrategyTicketsWithModel(pool, count, model, prev, g, existing)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// topBlue 返回蓝球权重最高的号码；若权重并列，按实现中的遍历规则确定。
func topBlue(w [BlueSize + 1]float64) int {
	best := 1
	for n := 2; n <= BlueSize; n++ {
		if w[n] > w[best] {
			best = n
		}
	}
	return best
}

// weightedBlue 按蓝球权重进行一次加权抽样。
func weightedBlue(w [BlueSize + 1]float64, g *RNG) int {
	total := 0.0
	for n := 1; n <= BlueSize; n++ {
		total += w[n]
	}
	x := g.r.Float64() * total
	for n := 1; n <= BlueSize; n++ {
		x -= w[n]
		if x <= 0 {
			return n
		}
	}
	return BlueSize
}

// generate20 按A—H策略分配生成总计20组候选号码，并应用组合去重和重合限制。
func generate20(draws []Draw, records []Record, g *RNG) []Ticket {
	models := buildModels(draws, records)
	var prev *Draw
	if len(draws) > 0 {
		p := draws[len(draws)-1]
		prev = &p
	}
	all := make([]Ticket, 0, 20)
	used := make(map[string]Draw, 20)
	for i, st := range strategies {
		want := experiment.StrategyCounts[i]
		xs := generateForStrategy(st.ID, want, models[st.ID], prev, g, used)
		for _, x := range xs {
			key := drawKey(x.Red)
			used[key] = x.Red
			all = append(all, x)
		}
	}
	// 未达到20注时，继续从各模型候选池补充；仍严格遵守全局重合上限，不静默放宽。
	if len(all) < 20 {
		for _, id := range []string{"H", "G", "B", "C", "D", "E", "F", "A"} {
			if len(all) >= 20 {
				break
			}
			extra := generateForStrategy(id, 20-len(all), models[id], prev, g, used)
			for _, x := range extra {
				key := drawKey(x.Red)
				used[key] = x.Red
				all = append(all, x)
			}
		}
	}
	return all
}

// ---------------- 回测：逐期只使用过去数据 ----------------
// probabilityForecast 使用与 weightedDraw 相同的逐次不放回抽样器，
// 通过蒙特卡洛估计每个号码的边际入选概率；不再把6*w/sum误当成精确概率。
// probabilityForecast 通过重复调用模型的逐次不放回抽样器，估计每个红球最终被纳入一注的边际概率。
// 该估计依赖抽样次数iter，属于模型抽样分布，不等于真实开奖概率。
func probabilityForecast(m Model, iter int, g *RNG) [PoolSize + 1]float64 {
	var p [PoolSize + 1]float64
	if iter < 200 {
		iter = 200
	}
	for i := 0; i < iter; i++ {
		d := weightedDraw(m.Weights, g)
		for _, n := range d {
			p[n]++
		}
	}
	for n := 1; n <= PoolSize; n++ {
		p[n] /= float64(iter)
	}
	return p
}

// brierRed 计算33个红球二元入选事件的平均Brier分数，实际出现号码记1，其余记0；越低越好。
func brierRed(p [PoolSize + 1]float64, actual Draw) float64 {
	hit := [PoolSize + 1]bool{}
	for _, n := range actual {
		hit[n] = true
	}
	s := 0.0
	for n := 1; n <= PoolSize; n++ {
		y := 0.0
		if hit[n] {
			y = 1
		}
		d := p[n] - y
		s += d * d
	}
	return s / PoolSize
}

// brierBlue 计算蓝球16分类Brier分数；actual为0时表示蓝球缺失，不应计分。
func brierBlue(p [BlueSize + 1]float64, actual int) float64 {
	s := 0.0
	for n := 1; n <= BlueSize; n++ {
		y := 0.0
		if n == actual {
			y = 1
		}
		d := p[n] - y
		s += d * d
	}
	return s / BlueSize
}

// evaluateBacktest 执行逐期向前滚动的单注策略回测：每个测试期只使用该期之前的数据建模。
// 统计红球命中分布、蓝球命中以及概率评分；测试期不得参与当期模型训练。
func evaluateBacktest(records []Record, requested, probabilityMC int, g *RNG) []BacktestStat {
	if len(records) < 60 {
		return nil
	}
	tests := minInt(requested, len(records)-50)
	start := len(records) - tests
	if start < 50 {
		start = 50
	}
	stats := map[string]*BacktestStat{}
	for _, st := range strategies {
		stats[st.ID] = &BacktestStat{Name: st.Name}
	}
	for idx := start; idx < len(records); idx++ {
		trainRec := records[:idx]
		train := redDraws(trainRec)
		models := buildModels(train, trainRec)
		actual := records[idx].Red
		actualBlue := records[idx].Blue
		var prev *Draw
		if idx > 0 {
			p := records[idx-1].Red
			prev = &p
		}
		for _, st := range strategies {
			m := models[st.ID]
			candidates := generateForStrategy(st.ID, 1, m, prev, g, nil)
			if len(candidates) == 0 {
				continue
			}
			ticket := candidates[0].Red
			hits := repeatWithPrev(ticket, actual)
			s := stats[st.ID]
			s.N++
			s.HitSum += hits
			switch hits {
			case 0:
				s.Hit0++
			case 1:
				s.Hit1++
			case 2:
				s.Hit2++
			}
			if hits >= 3 {
				s.Hit3++
			}
			if hits >= 4 {
				s.Hit4++
			}
			if hits >= 5 {
				s.Hit5++
			}
			if hits == 6 {
				s.Hit6++
			}
			if hits > s.BestSum {
				s.BestSum = hits
			}
			if actualBlue > 0 {
				s.BlueN++
				if topBlue(m.Blue) == actualBlue {
					s.BlueHit++
				}
				s.LogLoss -= math.Log(math.Max(m.Blue[actualBlue], 1e-12))
				s.BlueBrier += brierBlue(m.Blue, actualBlue)
			}
			p := probabilityForecast(m, probabilityMC, g)
			s.Brier += brierRed(p, actual)
		}
		// 每个测试期同步记录随机基准。
		if stats["A"].N == idx-start+1 { /* A已是随机策略，无需额外重复 */
		}
	}
	out := make([]BacktestStat, 0, len(stats))
	for _, st := range strategies {
		v := *stats[st.ID]
		if v.N > 0 {
			v.Brier /= float64(v.N)
			// 与无信息均匀基准比较：红球单号边际概率6/33，蓝球均匀概率1/16。
			redBaseline := (6.0 / 33.0) * (1.0 - 6.0/33.0)
			v.BrierSkill = 1 - v.Brier/redBaseline
			if v.BlueN > 0 {
				v.LogLoss /= float64(v.BlueN)
				v.BlueBrier /= float64(v.BlueN)
				blueBaseline := ((15.0/16.0)*(15.0/16.0) + 15*(1.0/16.0)*(1.0/16.0)) / 16.0
				v.BlueBrierSkill = 1 - v.BlueBrier/blueBaseline
			}
		}
		out = append(out, v)
	}
	return out
}

// countBlue 返回含有效蓝球记录的期数。
func countBlue(r []Record) int {
	n := 0
	for _, x := range r {
		if x.Blue > 0 {
			n++
		}
	}
	return n
}

// writeBacktestCSV 将各策略的单注滚动回测指标写入CSV文件。
func writeBacktestCSV(path string, stats []BacktestStat) error {
	f, e := os.Create(path)
	if e != nil {
		return e
	}
	defer f.Close()
	w := csv.NewWriter(f)
	defer w.Flush()
	_ = w.Write([]string{"strategy", "test_periods", "avg_red_hits", "hit0", "hit1", "hit2", "hit3_or_more", "hit4_or_more", "hit5_or_more", "hit6", "blue_hits", "blue_test_periods", "red_inclusion_probability_brier_mc", "blue_brier", "blue_logloss", "red_brier_skill_vs_uniform", "blue_brier_skill_vs_uniform"})
	for _, s := range stats {
		avg := 0.0
		if s.N > 0 {
			avg = float64(s.HitSum) / float64(s.N)
		}
		_ = w.Write([]string{s.Name, strconv.Itoa(s.N), fmt.Sprintf("%.4f", avg), strconv.Itoa(s.Hit0), strconv.Itoa(s.Hit1), strconv.Itoa(s.Hit2), strconv.Itoa(s.Hit3), strconv.Itoa(s.Hit4), strconv.Itoa(s.Hit5), strconv.Itoa(s.Hit6), strconv.Itoa(s.BlueHit), strconv.Itoa(s.BlueN), fmt.Sprintf("%.6f", s.Brier), fmt.Sprintf("%.6f", s.BlueBrier), fmt.Sprintf("%.6f", s.LogLoss), fmt.Sprintf("%.6f", s.BrierSkill), fmt.Sprintf("%.6f", s.BlueBrierSkill)})
	}
	return w.Error()
}

// ---------------- Bootstrap：历史号码频率区间 ----------------
// bootstrapNumberFreq 对历史期次进行有放回重抽样，估计指定号码出现频率的Bootstrap区间。
// Bootstrap描述样本频率不确定性，不会创造未来开奖信息。
func bootstrapNumberFreq(draws []Draw, number, iter int, g *RNG) (float64, float64) {
	if len(draws) == 0 || iter <= 0 {
		return 0, 0
	}
	vals := make([]float64, iter)
	for b := 0; b < iter; b++ {
		cnt := 0
		for i := 0; i < len(draws); i++ {
			d := draws[g.r.Intn(len(draws))]
			if contains(d, number) {
				cnt++
			}
		}
		vals[b] = float64(cnt) / float64(len(draws))
	}
	sort.Float64s(vals)
	lo := vals[int(0.025*float64(iter))]
	hi := vals[minInt(iter-1, int(0.975*float64(iter)))]
	return lo, hi
}

// ---------------- 输出文件 ----------------
// writePredictions 将本次20组候选号码及结构特征写入预测CSV。
func writePredictions(path string, tickets []Ticket) error {
	f, e := os.Create(path)
	if e != nil {
		return e
	}
	defer f.Close()
	w := csv.NewWriter(f)
	defer w.Flush()
	_ = w.Write([]string{"group", "strategy_id", "strategy", "red1", "red2", "red3", "red4", "red5", "red6", "blue", "sum", "odd_count", "zone_ratio", "consecutive_pairs", "prev_repeat", "heuristic_score"})
	for i, t := range tickets {
		z := fmt.Sprintf("%d:%d:%d", t.Zones[0], t.Zones[1], t.Zones[2])
		row := []string{strconv.Itoa(i + 1), t.Strategy, strategyName(t.Strategy)}
		for _, n := range t.Red {
			row = append(row, fmt.Sprintf("%02d", n))
		}
		row = append(row, fmt.Sprintf("%02d", t.Blue), strconv.Itoa(t.Sum), strconv.Itoa(t.Odd), z, strconv.Itoa(t.Consec), strconv.Itoa(t.PrevRepeat), fmt.Sprintf("%.6f", t.Score))
		_ = w.Write(row)
	}
	return w.Error()
}

// strategyName 将策略ID转换为中文名称。
func strategyName(id string) string {
	for _, s := range strategies {
		if s.ID == id {
			return s.Name
		}
	}
	return id
}

// parseStrategyCounts 格式：A,B,C,D,E,F,G,H；必须恰好合计20组。
// parseStrategyCounts 解析A—H八种策略的组数配置，并检查每项非负且总数恰好为20。
func parseStrategyCounts(raw string) ([8]int, error) {
	var out [8]int
	parts := strings.Split(raw, ",")
	if len(parts) != len(out) {
		return out, fmt.Errorf("strategy-counts需要8个逗号分隔的非负整数，对应A-H策略")
	}
	total := 0
	for i, part := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || n < 0 {
			return out, fmt.Errorf("strategy-counts第%d项必须是非负整数", i+1)
		}
		out[i] = n
		total += n
	}
	if total != 20 {
		return out, fmt.Errorf("8种策略分配总数必须等于20，目前为%d", total)
	}
	return out, nil
}

// ---------------- 主程序 ----------------
// main 负责命令行参数解析、数据加载、统计报告、预测生成、回测导出及开奖结算入口。
func main() {
	dataPath := flag.String("data", "data.csv", "历史数据CSV路径")
	backtestN := flag.Int("backtest", 100, "滚动回测期数；0表示跳过")
	mcN := flag.Int("mc", 2000, "红球总体频率蒙特卡洛次数（建议>=2000）")
	changeMC := flag.Int("change-mc", 300, "变点扫描蒙特卡洛次数（建议>=1000）")
	seed := flag.Int64("seed", 0, "随机种子；0表示每次随机，非0可复现实验")
	predPath := flag.String("pred-out", "predictions.csv", "20组候选组合输出CSV")
	btPath := flag.String("backtest-out", "backtest.csv", "回测汇总CSV")
	shortWindow := flag.Int("recent-short", 30, "短期频率窗口期数")
	longWindow := flag.Int("recent-long", 80, "长期近期频率窗口期数")
	decayHalfLife := flag.Float64("decay-half-life", 30, "时间衰减半衰期（期）；越小越重视近期")
	redPrior := flag.Float64("red-prior", 5, "红球Beta先验总强度；越大越向理论概率6/33收缩")
	bluePrior := flag.Float64("blue-prior", 2, "蓝球Beta先验总强度；越大越向理论概率1/16收缩")
	bootstrapN := flag.Int("bootstrap", 1000, "Bootstrap重复抽样次数")
	probabilityMC := flag.Int("prob-mc", 1200, "回测中红球边际入选概率的模拟次数/策略/测试期")
	candidatePool := flag.Int("candidate-pool", 2500, "每种策略内部生成并评分的候选池上限")
	candidateAttempts := flag.Int("candidate-attempts", 3000, "每种策略候选生成的尝试次数下限")
	maxOverlap := flag.Int("max-overlap", 3, "最终20组任意两组允许的最大红球重合数；默认3")
	strategyCountsRaw := flag.String("strategy-counts", "2,2,2,3,3,2,3,3", "A-H策略组数分配，逗号分隔且合计必须为20")
	archivePath := flag.String("archive", "prediction_archive.csv", "逐期预测档案；每次运行追加一批20组")
	actualPath := flag.String("settle", "", "实际开奖CSV；指定后核对预测档案中最近一批预测")
	portfolioBTPath := flag.String("portfolio-backtest-out", "portfolio_backtest.csv", "20组组合级滚动回测CSV")
	randomReps := flag.Int("random-reps", 100, "每个测试期随机20注组合基准重复次数")
	validateMode := flag.Bool("validate", false, "执行V2.9严格滚动样本外验证，不生成当期预测")
	testPeriods := flag.Int("test-periods", 200, "V2.9滚动验证测试期数")
	minTrain := flag.Int("min-train", 100, "V2.9每个测试期最少训练期数")
	blockLength := flag.Int("block-length", 5, "V2.9移动区块Bootstrap区块长度")
	validationFoldOut := flag.String("validation-fold-out", "outputs/validation/v29_fold_results.csv", "V2.9逐期结果CSV")
	validationSummaryOut := flag.String("validation-summary-out", "outputs/validation/v29_summary.csv", "V2.9汇总CSV")
	validationReportOut := flag.String("validation-report-out", "outputs/validation/v29_report.md", "V2.9报告Markdown")
	strategyAnalysisMode := flag.Bool("strategy-analysis", false, "执行V3.0 A-H策略独立评估与逐策略消融分析")
	strategySoloFoldOut := flag.String("strategy-solo-fold-out", "outputs/strategy-analysis/v30_solo_folds.csv", "V3.0单策略逐期CSV")
	strategySoloSummaryOut := flag.String("strategy-solo-summary-out", "outputs/strategy-analysis/v30_solo_summary.csv", "V3.0单策略汇总CSV")
	strategyAblationFoldOut := flag.String("strategy-ablation-fold-out", "outputs/strategy-analysis/v30_ablation_folds.csv", "V3.0消融逐期CSV")
	strategyAblationSummaryOut := flag.String("strategy-ablation-summary-out", "outputs/strategy-analysis/v30_ablation_summary.csv", "V3.0消融汇总CSV")
	strategyReportOut := flag.String("strategy-report-out", "outputs/strategy-analysis/v30_report.md", "V3.0分析报告Markdown")
	flag.Parse()

	if *backtestN < 0 || *mcN < 100 || *changeMC < 50 || *shortWindow < 1 || *longWindow < *shortWindow || *decayHalfLife <= 0 || *redPrior <= 0 || *bluePrior <= 0 || *bootstrapN < 100 || *probabilityMC < 200 || *candidatePool < 20 || *candidateAttempts < 100 || *maxOverlap < 0 || *maxOverlap > 6 || *randomReps < 1 {
		fmt.Fprintln(os.Stderr, "参数错误：请检查窗口、模拟次数、先验强度、候选池和重合数。mc>=100、change-mc>=50、bootstrap>=100、prob-mc>=200、recent-long>=recent-short。")
		os.Exit(2)
	}
	counts, countErr := parseStrategyCounts(*strategyCountsRaw)
	if countErr != nil {
		fmt.Fprintln(os.Stderr, "参数错误：", countErr)
		os.Exit(2)
	}
	experiment = Config{
		RecentShort: *shortWindow, RecentLong: *longWindow, DecayHalfLife: *decayHalfLife,
		RedPriorStrength: *redPrior, BluePriorStrength: *bluePrior,
		BootstrapIter: *bootstrapN, CandidatePool: *candidatePool,
		CandidateAttempts: *candidateAttempts, MaxOverlap: *maxOverlap,
		StrategyCounts: counts,
	}
	for i := range strategies {
		strategies[i].Count = counts[i]
	}

	masterSeed := *seed
	if masterSeed == 0 {
		masterSeed = time.Now().UnixNano()
	}
	gStats := newRNG(deriveSeed(masterSeed, 1))
	gChange := newRNG(deriveSeed(masterSeed, 2))
	gBootstrap := newRNG(deriveSeed(masterSeed, 3))
	gPrediction := newRNG(deriveSeed(masterSeed, 4))
	gBacktest := newRNG(deriveSeed(masterSeed, 5))
	gPortfolio := newRNG(deriveSeed(masterSeed, 6))
	fmt.Printf("主Seed=%d | 实验参数：短窗=%d，长窗=%d，衰减半衰期=%.1f，红球先验=%.2f，蓝球先验=%.2f，Bootstrap=%d，概率MC=%d，随机组合重复=%d，候选池=%d，最大重合=%d，策略分配=%v\n", masterSeed, experiment.RecentShort, experiment.RecentLong, experiment.DecayHalfLife, experiment.RedPriorStrength, experiment.BluePriorStrength, experiment.BootstrapIter, *probabilityMC, *randomReps, experiment.CandidatePool, experiment.MaxOverlap, experiment.StrategyCounts)
	if (*validateMode || *strategyAnalysisMode) && *actualPath != "" {
		fmt.Fprintln(os.Stderr, "参数冲突：验证模式不能与 -settle 同时使用")
		os.Exit(2)
	}
	if *actualPath != "" {
		actual, e := loadRecords(*actualPath)
		if e != nil {
			fmt.Fprintln(os.Stderr, "读取实际开奖结果失败：", e)
			os.Exit(1)
		}
		if len(actual) == 0 {
			fmt.Fprintln(os.Stderr, "实际开奖文件没有有效记录")
			os.Exit(1)
		}
		if e := settleLatestArchive(*archivePath, actual[len(actual)-1]); e != nil {
			fmt.Fprintln(os.Stderr, "核对预测档案失败：", e)
			os.Exit(1)
		}
		return
	}
	records, err := loadRecords(*dataPath)
	if err != nil {
		fmt.Println("读取失败:", err)
		os.Exit(1)
	}
	if *strategyAnalysisMode {
		runStrategyAnalysis(records, StrategyAnalysisOptions{
			Data: *dataPath, TestPeriods: *testPeriods, MinTrain: *minTrain,
			RandomReps: *randomReps, Bootstrap: *bootstrapN, BlockLength: *blockLength,
			Seed: masterSeed, SoloFoldOut: *strategySoloFoldOut, SoloSummaryOut: *strategySoloSummaryOut,
			AblationFoldOut: *strategyAblationFoldOut, AblationSummaryOut: *strategyAblationSummaryOut,
			ReportOut: *strategyReportOut, StrategyCounts: counts,
			ShortWindow: *shortWindow, LongWindow: *longWindow, DecayHalfLife: *decayHalfLife,
			RedPrior: *redPrior, BluePrior: *bluePrior, CandidatePool: *candidatePool,
			CandidateAttempts: *candidateAttempts, MaxOverlap: *maxOverlap,
		})
		return
	}
	if *validateMode {
		runStrictValidation(records, ValidationOptions{
			Data: *dataPath, TestPeriods: *testPeriods, MinTrain: *minTrain,
			RandomReps: *randomReps, Bootstrap: *bootstrapN, BlockLength: *blockLength,
			Seed: masterSeed, FoldOut: *validationFoldOut, SummaryOut: *validationSummaryOut,
			ReportOut: *validationReportOut, ShortWindow: *shortWindow, LongWindow: *longWindow,
			DecayHalfLife: *decayHalfLife, RedPrior: *redPrior, BluePrior: *bluePrior,
			CandidatePool: *candidatePool, CandidateAttempts: *candidateAttempts,
			MaxOverlap: *maxOverlap, StrategyCounts: counts,
		})
		return
	}
	draws := redDraws(records)
	t := len(draws)
	fmt.Printf("\n========== 双色球统计预测系统（V3.1项目内保留V2.4预测引擎） ==========\n数据：%s | 期数：%d | 期序：旧→新\n历史起点：期号%s 日期%s | 最新截止：期号%s 日期%s | 预测目标：下一期\n", *dataPath, t, records[0].Issue, records[0].Date, records[len(records)-1].Issue, records[len(records)-1].Date)
	if t < 100 {
		fmt.Println("提示：历史样本少于100期，模型估计与回测结果不稳定。")
	}

	// 1 红球频率与理论基准。
	freq := numberFreq(draws)
	exp := float64(t) * PickSize / PoolSize
	fmt.Printf("\n===== 1. 红球频率（理论期望每号 %.2f 次） =====\n", exp)
	for n := 1; n <= PoolSize; n++ {
		fmt.Printf("%02d:%4d(%+6.1f)  ", n, freq[n], float64(freq[n])-exp)
		if n%4 == 0 {
			fmt.Println()
		}
	}
	fmt.Println()

	// 2 和值。
	sums, odds, bigs, cons := make([]int, t), make([]int, t), make([]int, t), make([]int, t)
	zoneHist := map[string]int{}
	consecDraws := 0
	for i, d := range draws {
		sums[i] = sumOf(d)
		odds[i] = oddCount(d)
		bigs[i] = bigCount(d)
		cons[i] = consecutivePairs(d)
		z := zoneCounts(d)
		zoneHist[fmt.Sprintf("%d:%d:%d", z[0], z[1], z[2])]++
		if cons[i] > 0 {
			consecDraws++
		}
	}
	mu, sd := theoreticalMoments()
	fmt.Printf("\n===== 2. 和值分布 =====\n实际均值 %.3f | 理论均值 %.3f | 理论标准差 %.3f\n", mean(sums), mu, sd)
	for lo := 21; lo <= 181; lo += 20 {
		hi := lo + 19
		c := 0
		for _, v := range sums {
			if v >= lo && v <= hi {
				c++
			}
		}
		theory := 0.0
		for s := lo; s <= hi; s++ {
			theory += float64(exactSumCount(s)) / TotalComb
		}
		fmt.Printf("%3d-%3d 实际%6.2f%% 理论%6.2f%%\n", lo, hi, 100*float64(c)/float64(t), 100*theory)
	}
	printHist("奇数个数（奇偶结构）", hist(odds), t)
	printHist("大号个数（大号17-33）", hist(bigs), t)
	printHist("连号对数", hist(cons), t)
	fmt.Printf("含连号期数：%d/%d（%.2f%%）\n", consecDraws, t, 100*float64(consecDraws)/float64(t))
	fmt.Println("三区比（1-11 / 12-22 / 23-33）：")
	keys := make([]string, 0, len(zoneHist))
	for k := range zoneHist {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Printf(" %s：%d（%.2f%%）\n", k, zoneHist[k], 100*float64(zoneHist[k])/float64(t))
	}
	if t > 1 {
		reps := make([]int, 0, t-1)
		for i := 1; i < t; i++ {
			reps = append(reps, repeatWithPrev(draws[i-1], draws[i]))
		}
		printHist("与上期重号数", hist(reps), len(reps))
	}

	// 3 超几何理论。
	fmt.Println("\n===== 3. 超几何分布：三区单区号码数（每区11个） =====")
	for k := 0; k <= 6; k++ {
		fmt.Printf("单一区间恰好%d个：%.3f%%\n", k, 100*hypergeomPMF(33, 11, 6, k))
	}
	fmt.Println("说明：这是指定一个11号码区间的理论分布；三区联合结构由后续穷举计算给出。")

	// 4 卡方描述+合法开奖MC作为主要检验。
	chi := chiSquareStatFreq(freq[:], t, PoolSize, PickSize)
	approxP := chiSquarePValue(chi, PoolSize-1)
	fmt.Printf("\n===== 4. 红球总体频率偏离 =====\nPearson统计量 %.4f；普通卡方近似p=%.5f（仅作参考，固定每期抽6个会引入号码负相关）\n", chi, approxP)
	fmt.Printf("合法33选6蒙特卡洛检验（%d次）...\n", *mcN)
	mcP := monteCarloFrequency(draws, maxInt(100, *mcN), gStats)
	fmt.Printf("模拟p值=%.5f；这是主要整体显著性参考。\n", mcP)

	// 5 残差与Holm/FDR校正。
	items := make([]PItem, 0, PoolSize)
	for n := 1; n <= PoolSize; n++ {
		z := (float64(freq[n]) - exp) / math.Sqrt(float64(t)*float64(PickSize)/PoolSize*(1-float64(PickSize)/PoolSize))
		items = append(items, PItem{N: n, P: normalTwoSidedP(z)})
	}
	adj := adjustP(items)
	sort.Slice(adj, func(i, j int) bool { return adj[i].P < adj[j].P })
	fmt.Println("\n===== 5. 单号频率偏差（前8名；Holm/FDR校正） =====")
	for i := 0; i < 8; i++ {
		a := adj[i]
		fmt.Printf("%02d：频数%4d，未校正p=%.5f，Holm=%.5f，BH-FDR=%.5f\n", a.N, freq[a.N], a.P, a.QHolm, a.QBH)
	}

	// 6 游程检验。
	var runItems []PItem
	for n := 1; n <= PoolSize; n++ {
		z := runsZ(draws, n)
		if z != 0 {
			runItems = append(runItems, PItem{N: n, P: normalTwoSidedP(z)})
		}
	}
	runAdj := adjustP(runItems)
	sort.Slice(runAdj, func(i, j int) bool { return runAdj[i].P < runAdj[j].P })
	fmt.Println("\n===== 6. 游程检验（最异常5个号码） =====")
	for i := 0; i < minInt(5, len(runAdj)); i++ {
		a := runAdj[i]
		fmt.Printf("%02d：p=%.5f，Holm=%.5f\n", a.N, a.P, a.QHolm)
	}

	// 7 双侧变点扫描，整体最大统计量MC校准。
	fmt.Printf("\n===== 7. 双侧变点扫描（整体模拟校准 %d 次） =====\n", *changeMC)
	changeP, cp := monteCarloChange(draws, maxInt(50, *changeMC), gChange)
	idx := make([]int, 0, PoolSize)
	for n := 1; n <= PoolSize; n++ {
		idx = append(idx, n)
	}
	sort.Slice(idx, func(i, j int) bool { return cp[idx[i]] > cp[idx[j]] })
	for i := 0; i < 5; i++ {
		n := idx[i]
		fmt.Printf("%02d：最大分割统计量 %.3f\n", n, cp[n])
	}
	fmt.Printf("跨33号码最大变点统计量的模拟p值=%.5f（整体校准）\n", changeP)

	// 8 贝叶斯边际估计和Bootstrap频率区间。
	fmt.Println("\n===== 8. 红球贝叶斯后验（边际概率估计） =====")
	type be struct {
		n       int
		m, l, h float64
	}
	bes := make([]be, 0, PoolSize)
	p0 := float64(PickSize) / PoolSize
	for n := 1; n <= PoolSize; n++ {
		a := float64(freq[n]) + experiment.RedPriorStrength*p0
		b := float64(t-freq[n]) + experiment.RedPriorStrength*(1-p0)
		lo, hi := betaCredibleInterval(a, b)
		bes = append(bes, be{n, a / (a + b), lo, hi})
	}
	sort.Slice(bes, func(i, j int) bool { return bes[i].m > bes[j].m })
	for i := 0; i < 5; i++ {
		v := bes[i]
		fmt.Printf("%02d：后验均值 %.4f，95%%可信区间[%.4f, %.4f]（理论边际 %.4f）\n", v.n, v.m, v.l, v.h, p0)
	}
	fmt.Println("后验均值最高5个号码的Bootstrap 95%历史频率区间：")
	for i := 0; i < 5; i++ {
		n := bes[i].n
		lo, hi := bootstrapNumberFreq(draws, n, experiment.BootstrapIter, gBootstrap)
		fmt.Printf("%02d：[%.4f, %.4f]\n", n, lo, hi)
	}

	// 9 精确组合分布。
	fmt.Println("\n正在穷举全部1,107,568种合法红球组合，建立精确联合结构分布……")
	exact := exactDistribution()
	var exactTotal int64
	for _, c := range exact.Sum {
		exactTotal += c
	}
	fmt.Printf("精确枚举校验：%d种组合（理论应为%d）\n", exactTotal, TotalComb)
	printExactStats(exact)

	// 10 蓝球。
	bf, bt := blueFreq(records)
	fmt.Println("\n===== 10. 蓝球独立分析 =====")
	if bt == 0 {
		fmt.Println("输入文件没有蓝球列，跳过蓝球历史频率分析；预测文件仍会按均匀基准生成蓝球。")
	} else {
		fmt.Printf("有效蓝球期数%d；每号理论期望%.2f次；Pearson卡方%.4f，df=15，p=%.5f\n", bt, float64(bt)/BlueSize, blueChiSquare(bf, bt), chiSquarePValue(blueChiSquare(bf, bt), BlueSize-1))
		for n := 1; n <= BlueSize; n++ {
			fmt.Printf("%02d:%4d  ", n, bf[n])
			if n%4 == 0 {
				fmt.Println()
			}
		}
	}

	// 11 策略生成20组。
	fmt.Println("\n===== 11. 八种策略并行生成20组候选 =====")
	tickets := generate20(draws, records, gPrediction)
	for i, x := range tickets {
		fmt.Printf("%02d [%s] 红球 %02d %02d %02d %02d %02d %02d + 蓝球 %02d | 和值%d 奇数%d 三区%d:%d:%d 连号%d 重号%d\n", i+1, strategyName(x.Strategy), x.Red[0], x.Red[1], x.Red[2], x.Red[3], x.Red[4], x.Red[5], x.Blue, x.Sum, x.Odd, x.Zones[0], x.Zones[1], x.Zones[2], x.Consec, x.PrevRepeat)
	}
	if len(tickets) != 20 {
		fmt.Printf("警告：在全局最大重合数%d约束下仅生成%d组，未静默放宽限制。\n", experiment.MaxOverlap, len(tickets))
	}
	covered := make(map[int]bool)
	maxSeenOverlap := 0
	for i, tk := range tickets {
		for _, n := range tk.Red {
			covered[n] = true
		}
		for j := 0; j < i; j++ {
			if h := repeatWithPrev(tickets[j].Red, tk.Red); h > maxSeenOverlap {
				maxSeenOverlap = h
			}
		}
	}
	fmt.Printf("组合诊断：红球覆盖%d/33个；实际最大两注重合%d个；配置上限%d个。\n", len(covered), maxSeenOverlap, experiment.MaxOverlap)
	if err := writePredictions(*predPath, tickets); err != nil {
		fmt.Println("写入预测CSV失败：", err)
	} else {
		fmt.Println("候选组合已保存：", *predPath)
	}
	if e := appendPredictionArchive(*archivePath, records[len(records)-1], tickets, *probabilityMC, *randomReps, masterSeed); e != nil {
		fmt.Println("追加预测档案失败：", e)
	} else {
		fmt.Println("逐期预测档案已追加：", *archivePath)
	}

	// 12 滚动回测。
	if *backtestN > 0 {
		fmt.Printf("\n===== 12. 滚动样本外回测（最近最多%d期；每期模型只使用此前数据） =====\n", *backtestN)
		stats := evaluateBacktest(records, *backtestN, *probabilityMC, gBacktest)
		if len(stats) == 0 {
			fmt.Println("历史数据少于60期，暂不执行回测。")
		} else {
			fmt.Printf("%-12s %6s %9s %5s %5s %5s %6s %6s %6s %5s %6s %9s %9s %9s\n", "策略", "期数", "平均红球", "0中", "1中", "2中", "≥3", "≥4", "≥5", "6中", "蓝球", "Brier", "红球Skill", "蓝球Skill")
			for _, s := range stats {
				avg := float64(s.HitSum) / float64(s.N)
				fmt.Printf("%-12s %6d %9.4f %5d %5d %5d %6d %6d %6d %5d %6d %9.5f %9.4f %9.4f\n", s.Name, s.N, avg, s.Hit0, s.Hit1, s.Hit2, s.Hit3, s.Hit4, s.Hit5, s.Hit6, s.BlueHit, s.Brier, s.BrierSkill, s.BlueBrierSkill)
			}
			if err := writeBacktestCSV(*btPath, stats); err != nil {
				fmt.Println("写入回测CSV失败：", err)
			} else {
				fmt.Println("回测汇总已保存：", *btPath)
			}
			fmt.Println("注：上表是单注策略横向比较；以下另行报告20组组合级回测。")
			portfolio := evaluatePortfolioBacktest(records, *backtestN, *randomReps, gPortfolio)
			if portfolio.N > 0 {
				if e := writePortfolioBacktest(*portfolioBTPath, portfolio); e != nil {
					fmt.Println("写入20组组合回测失败：", e)
				} else {
					fmt.Println("20组组合级回测已保存：", *portfolioBTPath)
					fmt.Printf("组合回测期数%d，平均20注红球命中总均值%.4f，至少一注命中3+比例%.2f%%，至少一注命中4+比例%.2f%%，5+比例%.2f%%，平均每期最佳命中%.4f，20注蓝球至少命中一次比例%.2f%%\n",
						portfolio.N, portfolio.AvgTotalHits, 100*portfolio.AtLeast3Rate, 100*portfolio.AtLeast4Rate, 100*portfolio.AtLeast5Rate, portfolio.AvgBestHits, 100*portfolio.BlueAnyRate)
					fmt.Printf("同约束随机20注：平均总红球命中%.4f，平均最佳命中%.4f，3+比例%.2f%%，4+比例%.2f%%，5+比例%.2f%%，蓝球至少命中一次%.2f%%\n", portfolio.RandomAvgTotalHits, portfolio.RandomAvgBestHits, 100*portfolio.RandomAtLeast3Rate, 100*portfolio.RandomAtLeast4Rate, 100*portfolio.RandomAtLeast5Rate, 100*portfolio.RandomBlueAnyRate)
					fmt.Printf("无约束随机20注：平均总红球命中%.4f，平均最佳命中%.4f，3+比例%.2f%%，4+比例%.2f%%，5+比例%.2f%%，蓝球至少命中一次%.2f%%\n", portfolio.UnconstrainedAvgTotalHits, portfolio.UnconstrainedAvgBestHits, 100*portfolio.UnconstrainedAtLeast3Rate, 100*portfolio.UnconstrainedAtLeast4Rate, 100*portfolio.UnconstrainedAtLeast5Rate, 100*portfolio.UnconstrainedBlueAnyRate)
					fmt.Printf("配对区块Bootstrap（模型-同约束随机）：总命中差 %.4f [%.4f, %.4f], p=%.4f；最佳命中差 %.4f [%.4f, %.4f], p=%.4f\n", portfolio.DiffAvgTotalHits, portfolio.DiffAvgTotalLow, portfolio.DiffAvgTotalHigh, portfolio.DiffAvgTotalP, portfolio.DiffAvgBestHits, portfolio.DiffAvgBestLow, portfolio.DiffAvgBestHigh, portfolio.DiffAvgBestP)
					fmt.Printf("至少一注4+差 %.4f [%.4f, %.4f], p=%.4f；5+差 %.4f [%.4f, %.4f], p=%.4f\n", portfolio.DiffAtLeast4, portfolio.DiffAtLeast4Low, portfolio.DiffAtLeast4High, portfolio.DiffAtLeast4P, portfolio.DiffAtLeast5, portfolio.DiffAtLeast5Low, portfolio.DiffAtLeast5High, portfolio.DiffAtLeast5P)
				}
			}
		}
	}

	fmt.Println("\n===== 结论与使用边界 =====")
	if mcP < 0.05 {
		fmt.Println("红球总体频率检验提示历史频率可能偏离公平随机模型；应复核数据源、开奖规则和多重检验，不能据此断言未来可预测。")
	} else {
		fmt.Println("未发现红球总体频率显著偏离公平随机模型的充分证据。")
	}
	fmt.Printf("单注红球组合空间：%d；任意指定红球组合理论概率均为1/%d。\n", TotalComb, TotalComb)
	fmt.Println("所有策略分数是选号启发式排序，不是下一期真实概率；模型只有在严格样本外回测中持续优于随机基准，才值得进一步研究。")
}

// exactSumCount 通过枚举计数某个和值对应的红球组合数量；用于精确和值分布相关计算。
func exactSumCount(sum int) int64 {
	var count int64
	for a := 1; a <= 28; a++ {
		for b := a + 1; b <= 29; b++ {
			for c := b + 1; c <= 30; c++ {
				for d := c + 1; d <= 31; d++ {
					for e := d + 1; e <= 32; e++ {
						f := sum - a - b - c - d - e
						if f > e && f <= 33 {
							count++
						}
					}
				}
			}
		}
	}
	return count
}

// ---------------- V2.3：逐期预测档案与真实开奖核对 ----------------
// appendPredictionArchive 将本次20组预测追加到长期档案，并保存来源期号、生成时间和关键参数快照。
// 档案采用追加写入，后续结算通过batch_id定位最近一批预测。
func appendPredictionArchive(path string, last Record, tickets []Ticket, probabilityMC, randomReps int, seedSetting int64) error {
	newFile := false
	if _, err := os.Stat(path); os.IsNotExist(err) {
		newFile = true
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	if newFile {
		if err := w.Write([]string{"batch_id", "source_issue", "source_date", "generated_at", "group", "strategy_id", "strategy", "red1", "red2", "red3", "red4", "red5", "red6", "blue", "score", "recent_short", "recent_long", "decay_half_life", "red_prior_strength", "blue_prior_strength", "bootstrap_iter", "probability_mc", "random_reps", "candidate_pool", "candidate_attempts", "max_overlap", "strategy_counts", "seed_setting"}); err != nil {
			return err
		}
	}
	batch := fmt.Sprintf("%s-%s", last.Issue, time.Now().Format("20060102T150405"))
	now := time.Now().Format(time.RFC3339)
	for i, t := range tickets {
		row := []string{batch, last.Issue, last.Date, now, strconv.Itoa(i + 1), t.Strategy, strategyName(t.Strategy)}
		for _, n := range t.Red {
			row = append(row, strconv.Itoa(n))
		}
		row = append(row, strconv.Itoa(t.Blue), fmt.Sprintf("%.8f", t.Score),
			strconv.Itoa(experiment.RecentShort), strconv.Itoa(experiment.RecentLong),
			fmt.Sprintf("%.4f", experiment.DecayHalfLife), fmt.Sprintf("%.4f", experiment.RedPriorStrength), fmt.Sprintf("%.4f", experiment.BluePriorStrength),
			strconv.Itoa(experiment.BootstrapIter), strconv.Itoa(probabilityMC), strconv.Itoa(randomReps),
			strconv.Itoa(experiment.CandidatePool), strconv.Itoa(experiment.CandidateAttempts), strconv.Itoa(experiment.MaxOverlap),
			fmt.Sprintf("%d,%d,%d,%d,%d,%d,%d,%d", experiment.StrategyCounts[0], experiment.StrategyCounts[1], experiment.StrategyCounts[2], experiment.StrategyCounts[3], experiment.StrategyCounts[4], experiment.StrategyCounts[5], experiment.StrategyCounts[6], experiment.StrategyCounts[7]), strconv.FormatInt(seedSetting, 10))
		if err := w.Write(row); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}

// settleLatestArchive 将实际开奖与预测档案中最近一批20组逐组比对，输出红球/蓝球命中并追加结算明细。
// 此函数只负责结算，不自动修改模型参数；必须保证传入的actual确实是预测之后的真实开奖。
func settleLatestArchive(path string, actual Record) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	r := csv.NewReader(f)
	rows, err := r.ReadAll()
	if err != nil {
		return err
	}
	if len(rows) < 2 {
		return fmt.Errorf("预测档案没有可核对记录")
	}
	header := map[string]int{}
	for i, v := range rows[0] {
		header[v] = i
	}
	required := []string{"batch_id", "source_issue", "group", "strategy_id", "red1", "red2", "red3", "red4", "red5", "red6", "blue"}
	for _, k := range required {
		if _, ok := header[k]; !ok {
			return fmt.Errorf("档案缺少字段%s", k)
		}
	}
	latest := rows[len(rows)-1][header["batch_id"]]
	sourceIssue := ""
	for _, row := range rows[1:] {
		if len(row) > header["batch_id"] && row[header["batch_id"]] == latest {
			sourceIssue = row[header["source_issue"]]
			break
		}
	}
	if sourceIssue != "" && actual.Issue != "" {
		si, se := strconv.Atoi(sourceIssue)
		ai, ae := strconv.Atoi(actual.Issue)
		if se == nil && ae == nil && ai <= si {
			return fmt.Errorf("实际开奖期号%s不晚于预测来源期号%s，拒绝核对", actual.Issue, sourceIssue)
		}
	}
	type result struct {
		group, strategy string
		hits            int
		blueHit         bool
		pred            Draw
		blue            int
	}
	results := []result{}
	for _, row := range rows[1:] {
		if len(row) <= header["blue"] || row[header["batch_id"]] != latest {
			continue
		}
		var d Draw
		for i := 0; i < 6; i++ {
			n, e := strconv.Atoi(row[header[fmt.Sprintf("red%d", i+1)]])
			if e != nil {
				return e
			}
			d[i] = n
		}
		sort.Ints(d[:])
		bn, _ := strconv.Atoi(row[header["blue"]])
		results = append(results, result{row[header["group"]], row[header["strategy_id"]], repeatWithPrev(d, actual.Red), actual.Blue > 0 && bn == actual.Blue, d, bn})
	}
	if len(results) == 0 {
		return fmt.Errorf("最近一批预测为空")
	}
	fmt.Printf("\n========== V2.4 实际开奖核对 ==========\n实际期号：%s 日期：%s\n实际红球：%02d %02d %02d %02d %02d %02d + 蓝球%02d\n",
		actual.Issue, actual.Date, actual.Red[0], actual.Red[1], actual.Red[2], actual.Red[3], actual.Red[4], actual.Red[5], actual.Blue)
	total, best, blueHits := 0, 0, 0
	for _, x := range results {
		total += x.hits
		if x.hits > best {
			best = x.hits
		}
		if x.blueHit {
			blueHits++
		}
		fmt.Printf("第%s组 [%s] 红球命中%d个；蓝球%s\n", x.group, strategyName(x.strategy), x.hits, map[bool]string{true: "命中", false: "未中"}[x.blueHit])
	}
	fmt.Printf("本批%d组：平均红球命中%.3f，最佳命中%d，至少一组命中3+：%t，蓝球命中%d组。\n",
		len(results), float64(total)/float64(len(results)), best, best >= 3, blueHits)
	fmt.Println("说明：单期开奖仅用于记录，不据此自动调参；需累计多期样本外结果后再评估。")
	outPath := "settlement_results.csv"
	exists := false
	if _, e := os.Stat(outPath); e == nil {
		exists = true
	}
	sf, e := os.OpenFile(outPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if e != nil {
		return e
	}
	sw := csv.NewWriter(sf)
	if !exists {
		_ = sw.Write([]string{"actual_issue", "actual_date", "batch_id", "group", "strategy_id", "red_hits", "blue_hit", "predicted_red", "predicted_blue"})
	}
	for _, x := range results {
		red := drawKey(x.pred)
		_ = sw.Write([]string{actual.Issue, actual.Date, latest, x.group, x.strategy, strconv.Itoa(x.hits), strconv.FormatBool(x.blueHit), red, fmt.Sprintf("%02d", x.blue)})
	}
	sw.Flush()
	e = sw.Error()
	ce := sf.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	return nil
}

// ---------------- V2.4：20注组合级滚动回测与配对区块Bootstrap ----------------
type PortfolioStat struct {
	N                         int
	AvgTotalHits              float64
	AvgBestHits               float64
	AtLeast3Rate              float64
	AtLeast4Rate              float64
	AtLeast5Rate              float64
	BlueAnyRate               float64
	AvgBlueHits               float64
	RandomAvgTotalHits        float64
	RandomAvgBestHits         float64
	RandomAtLeast3Rate        float64
	RandomAtLeast4Rate        float64
	RandomAtLeast5Rate        float64
	RandomBlueAnyRate         float64
	UnconstrainedAvgTotalHits float64
	UnconstrainedAvgBestHits  float64
	UnconstrainedAtLeast3Rate float64
	UnconstrainedAtLeast4Rate float64
	UnconstrainedAtLeast5Rate float64
	UnconstrainedBlueAnyRate  float64
	DiffAvgTotalHits          float64
	DiffAvgTotalLow           float64
	DiffAvgTotalHigh          float64
	DiffAvgTotalP             float64
	DiffAvgBestHits           float64
	DiffAvgBestLow            float64
	DiffAvgBestHigh           float64
	DiffAvgBestP              float64
	DiffAtLeast4              float64
	DiffAtLeast4Low           float64
	DiffAtLeast4High          float64
	DiffAtLeast4P             float64
	DiffAtLeast5              float64
	DiffAtLeast5Low           float64
	DiffAtLeast5High          float64
	DiffAtLeast5P             float64
}

// evaluatePortfolioBacktest 执行20注组合级滚动回测，并与同一测试期内重复生成的随机20注组合比较。
// 每个测试期只用此前记录生成预测；randomReps控制随机基准重复次数，降低基准模拟噪声。
func evaluatePortfolioBacktest(records []Record, requested, randomReps int, g *RNG) PortfolioStat {
	var out PortfolioStat
	if len(records) < 60 || requested <= 0 {
		return out
	}
	if randomReps < 1 {
		randomReps = 1
	}
	tests := minInt(requested, len(records)-50)
	start := len(records) - tests
	totalHits, bestHits, at3, at4, at5, blueAny, blueHitSum := 0, 0, 0, 0, 0, 0, 0
	rTotal, rBest, rAt3, rAt4, rAt5, rBlueAny := 0, 0, 0, 0, 0, 0
	uTotal, uBest, uAt3, uAt4, uAt5, uBlueAny := 0, 0, 0, 0, 0, 0
	diffTotal, diffBest, diffAt4, diffAt5 := make([]float64, 0, tests), make([]float64, 0, tests), make([]float64, 0, tests), make([]float64, 0, tests)
	for idx := start; idx < len(records); idx++ {
		trainRec := records[:idx]
		tickets := generate20(redDraws(trainRec), trainRec, g)
		actual := records[idx]
		sumHits, best, blueHits := 0, 0, 0
		periodRandomTotal, periodRandomBest, periodRandomAt4, periodRandomAt5 := 0.0, 0.0, 0.0, 0.0
		for _, tk := range tickets {
			h := repeatWithPrev(tk.Red, actual.Red)
			sumHits += h
			if h > best {
				best = h
			}
			if actual.Blue > 0 && tk.Blue == actual.Blue {
				blueHits++
			}
		}
		for rep := 0; rep < randomReps; rep++ {
			// 约束随机基准：与模型组合采用相同的全局最大重合数和唯一组合规则。
			constrained := make([]Draw, 0, 20)
			for attempts := 0; len(constrained) < 20 && attempts < 200000; attempts++ {
				d := g.randomDraw()
				ok := true
				for _, prior := range constrained {
					if repeatWithPrev(prior, d) > experiment.MaxOverlap {
						ok = false
						break
					}
				}
				if ok {
					constrained = append(constrained, d)
				}
			}
			if len(constrained) != 20 { // 极端约束下不允许用不足20注的样本冒充完整组合。
				fmt.Printf("警告：最大重合约束=%d时，随机基准无法生成完整20注；组合回测中止，未输出偏差样本。\n", experiment.MaxOverlap)
				return out
			}
			ctotal, cbest, cblue := 0, 0, 0
			for _, d := range constrained {
				h := repeatWithPrev(d, actual.Red)
				ctotal += h
				if h > cbest {
					cbest = h
				}
				if actual.Blue > 0 && g.randomBlue() == actual.Blue {
					cblue++
				}
			}
			rTotal += ctotal
			rBest += cbest
			periodRandomTotal += float64(ctotal)
			periodRandomBest += float64(cbest)
			if cbest >= 4 {
				periodRandomAt4++
			}
			if cbest >= 5 {
				periodRandomAt5++
			}
			if cbest >= 3 {
				rAt3++
			}
			if cbest >= 4 {
				rAt4++
			}
			if cbest >= 5 {
				rAt5++
			}
			if cblue > 0 {
				rBlueAny++
			}
			// 无约束随机基准：只要求20注红球组合不重复。
			seen := map[string]bool{}
			utotal, ubest, ublue := 0, 0, 0
			for len(seen) < 20 {
				d := g.randomDraw()
				key := drawKey(d)
				if seen[key] {
					continue
				}
				seen[key] = true
				h := repeatWithPrev(d, actual.Red)
				utotal += h
				if h > ubest {
					ubest = h
				}
				if actual.Blue > 0 && g.randomBlue() == actual.Blue {
					ublue++
				}
			}
			uTotal += utotal
			uBest += ubest
			if ubest >= 3 {
				uAt3++
			}
			if ubest >= 4 {
				uAt4++
			}
			if ubest >= 5 {
				uAt5++
			}
			if ublue > 0 {
				uBlueAny++
			}
		}
		out.N++
		totalHits += sumHits
		bestHits += best
		if best >= 3 {
			at3++
		}
		if best >= 4 {
			at4++
		}
		if best >= 5 {
			at5++
		}
		if blueHits > 0 {
			blueAny++
		}
		blueHitSum += blueHits
		diffTotal = append(diffTotal, float64(sumHits)-periodRandomTotal/float64(randomReps))
		diffBest = append(diffBest, float64(best)-periodRandomBest/float64(randomReps))
		modelAt4, modelAt5 := 0.0, 0.0
		if best >= 4 {
			modelAt4 = 1
		}
		if best >= 5 {
			modelAt5 = 1
		}
		diffAt4 = append(diffAt4, modelAt4-periodRandomAt4/float64(randomReps))
		diffAt5 = append(diffAt5, modelAt5-periodRandomAt5/float64(randomReps))
	}
	if out.N > 0 {
		out.AvgTotalHits = float64(totalHits) / float64(out.N)
		out.AvgBestHits = float64(bestHits) / float64(out.N)
		out.AtLeast3Rate = float64(at3) / float64(out.N)
		out.AtLeast4Rate = float64(at4) / float64(out.N)
		out.AtLeast5Rate = float64(at5) / float64(out.N)
		out.BlueAnyRate = float64(blueAny) / float64(out.N)
		out.AvgBlueHits = float64(blueHitSum) / float64(out.N)
		denom := float64(out.N * randomReps)
		out.RandomAvgTotalHits = float64(rTotal) / denom
		out.RandomAvgBestHits = float64(rBest) / denom
		out.RandomAtLeast3Rate = float64(rAt3) / denom
		out.RandomAtLeast4Rate = float64(rAt4) / denom
		out.RandomAtLeast5Rate = float64(rAt5) / denom
		out.RandomBlueAnyRate = float64(rBlueAny) / denom
		out.UnconstrainedAvgTotalHits = float64(uTotal) / denom
		out.UnconstrainedAvgBestHits = float64(uBest) / denom
		out.UnconstrainedAtLeast3Rate = float64(uAt3) / denom
		out.UnconstrainedAtLeast4Rate = float64(uAt4) / denom
		out.UnconstrainedAtLeast5Rate = float64(uAt5) / denom
		out.UnconstrainedBlueAnyRate = float64(uBlueAny) / denom
		out.DiffAvgTotalHits, out.DiffAvgTotalLow, out.DiffAvgTotalHigh, out.DiffAvgTotalP = blockBootstrapMeanDiff(diffTotal, 2000, 5, g.r.Int63())
		out.DiffAvgBestHits, out.DiffAvgBestLow, out.DiffAvgBestHigh, out.DiffAvgBestP = blockBootstrapMeanDiff(diffBest, 2000, 5, g.r.Int63())
		out.DiffAtLeast4, out.DiffAtLeast4Low, out.DiffAtLeast4High, out.DiffAtLeast4P = blockBootstrapMeanDiff(diffAt4, 2000, 5, g.r.Int63())
		out.DiffAtLeast5, out.DiffAtLeast5Low, out.DiffAtLeast5High, out.DiffAtLeast5P = blockBootstrapMeanDiff(diffAt5, 2000, 5, g.r.Int63())
	}
	return out
}

// blockBootstrapMeanDiff 对逐期配对差值执行循环移动区块Bootstrap。
// 返回模型-随机基准的平均差、95%区间及以零差为原假设的双侧近似p值。
func blockBootstrapMeanDiff(diff []float64, reps, blockLength int, seed int64) (mean, low, high, pValue float64) {
	if len(diff) == 0 {
		return 0, math.NaN(), math.NaN(), 1
	}
	for _, v := range diff {
		mean += v
	}
	mean /= float64(len(diff))
	if len(diff) < 30 {
		return mean, math.NaN(), math.NaN(), 1 // 少于30个时间点不报告推断性区间或显著性。
	}
	if reps < 100 {
		reps = 100
	}
	if blockLength < 1 {
		blockLength = 1
	}
	if blockLength > len(diff) {
		blockLength = len(diff)
	}
	r := rand.New(rand.NewSource(seed))
	samples := make([]float64, reps)
	extreme := 0
	minDiff, maxDiff := diff[0], diff[0]
	for _, v := range diff {
		if v < minDiff {
			minDiff = v
		}
		if v > maxDiff {
			maxDiff = v
		}
	}
	for b := 0; b < reps; b++ {
		sum, count, nullSum := 0.0, 0, 0.0
		for count < len(diff) {
			start := r.Intn(len(diff))
			for j := 0; j < blockLength && count < len(diff); j++ {
				v := diff[(start+j)%len(diff)]
				sum += v
				nullSum += v - mean
				count++
			}
		}
		samples[b] = sum / float64(len(diff))
		if math.Abs(nullSum/float64(len(diff))) >= math.Abs(mean) {
			extreme++
		}
	}
	sort.Float64s(samples)
	if maxDiff-minDiff < 1e-12 {
		pValue = 1
	} else {
		pValue = float64(extreme+1) / float64(reps+1)
	}
	low = samples[int(0.025*float64(reps))]
	high = samples[minInt(reps-1, int(0.975*float64(reps)))]
	return
}

// writePortfolioBacktest 将20注组合策略与随机基准的汇总指标写入CSV。
func writePortfolioBacktest(path string, s PortfolioStat) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{"test_periods", "model_avg_total_red_hits_per_20", "model_avg_best_red_hits", "model_rate_any_ticket_3plus", "model_rate_any_ticket_4plus", "model_rate_any_ticket_5plus", "model_rate_any_blue_hit", "model_avg_blue_hits_per_20", "constrained_random_avg_total_red_hits_per_20", "constrained_random_avg_best_red_hits", "constrained_random_rate_any_ticket_3plus", "constrained_random_rate_any_ticket_4plus", "constrained_random_rate_any_ticket_5plus", "constrained_random_rate_any_blue_hit", "unconstrained_random_avg_total_red_hits_per_20", "unconstrained_random_avg_best_red_hits", "unconstrained_random_rate_any_ticket_3plus", "unconstrained_random_rate_any_ticket_4plus", "unconstrained_random_rate_any_ticket_5plus", "unconstrained_random_rate_any_blue_hit", "diff_avg_total_model_minus_random", "diff_avg_total_ci_low", "diff_avg_total_ci_high", "diff_avg_total_p", "diff_avg_best_model_minus_random", "diff_avg_best_ci_low", "diff_avg_best_ci_high", "diff_avg_best_p", "diff_any4_model_minus_random", "diff_any4_ci_low", "diff_any4_ci_high", "diff_any4_p", "diff_any5_model_minus_random", "diff_any5_ci_low", "diff_any5_ci_high", "diff_any5_p"})
	vals := []string{strconv.Itoa(s.N), fmt.Sprintf("%.6f", s.AvgTotalHits), fmt.Sprintf("%.6f", s.AvgBestHits), fmt.Sprintf("%.6f", s.AtLeast3Rate), fmt.Sprintf("%.6f", s.AtLeast4Rate), fmt.Sprintf("%.6f", s.AtLeast5Rate), fmt.Sprintf("%.6f", s.BlueAnyRate), fmt.Sprintf("%.6f", s.AvgBlueHits), fmt.Sprintf("%.6f", s.RandomAvgTotalHits), fmt.Sprintf("%.6f", s.RandomAvgBestHits), fmt.Sprintf("%.6f", s.RandomAtLeast3Rate), fmt.Sprintf("%.6f", s.RandomAtLeast4Rate), fmt.Sprintf("%.6f", s.RandomAtLeast5Rate), fmt.Sprintf("%.6f", s.RandomBlueAnyRate), fmt.Sprintf("%.6f", s.UnconstrainedAvgTotalHits), fmt.Sprintf("%.6f", s.UnconstrainedAvgBestHits), fmt.Sprintf("%.6f", s.UnconstrainedAtLeast3Rate), fmt.Sprintf("%.6f", s.UnconstrainedAtLeast4Rate), fmt.Sprintf("%.6f", s.UnconstrainedAtLeast5Rate), fmt.Sprintf("%.6f", s.UnconstrainedBlueAnyRate), fmt.Sprintf("%.6f", s.DiffAvgTotalHits), fmt.Sprintf("%.6f", s.DiffAvgTotalLow), fmt.Sprintf("%.6f", s.DiffAvgTotalHigh), fmt.Sprintf("%.6f", s.DiffAvgTotalP), fmt.Sprintf("%.6f", s.DiffAvgBestHits), fmt.Sprintf("%.6f", s.DiffAvgBestLow), fmt.Sprintf("%.6f", s.DiffAvgBestHigh), fmt.Sprintf("%.6f", s.DiffAvgBestP), fmt.Sprintf("%.6f", s.DiffAtLeast4), fmt.Sprintf("%.6f", s.DiffAtLeast4Low), fmt.Sprintf("%.6f", s.DiffAtLeast4High), fmt.Sprintf("%.6f", s.DiffAtLeast4P), fmt.Sprintf("%.6f", s.DiffAtLeast5), fmt.Sprintf("%.6f", s.DiffAtLeast5Low), fmt.Sprintf("%.6f", s.DiffAtLeast5High), fmt.Sprintf("%.6f", s.DiffAtLeast5P)}
	_ = w.Write(vals)
	w.Flush()
	return w.Error()
}
