package main

import (
	"encoding/csv"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strconv"
)

type FusionPick struct {
	Red                                     [6]int
	Blue                                    int
	NumberScore, StructureScore, TotalScore float64
	Sum, Odd, Consecutive, Repeat           int
	Zones                                   [3]int
}
type FusionModel struct {
	Red           [34]float64
	Blue          [17]float64
	WindowWeights map[int]float64
	SumDist       map[int]float64
	OddDist       [7]float64
	ZoneDist      map[string]float64
	RepeatDist    [7]float64
	Prev          Draw
}

var defaultWindows = []int{30, 60, 100, 200, 400, 800}

// reliabilityWeights根据窗口样本量和窗口间排名一致性计算权重。
// 它衡量统计稳定性，不是通过未来开奖结果拟合出来的“中奖概率”。
func reliabilityWeights(ds []Draw, windows []int) map[int]float64 {
	out := map[int]float64{}
	if len(windows) == 0 {
		return out
	}
	longN := windows[len(windows)-1]
	if longN > len(ds) {
		longN = len(ds)
	}
	base := make([]float64, 34)
	if longN < 1 {
		longN = 1
	}
	for _, d := range ds[len(ds)-longN:] {
		for _, v := range d.Red {
			base[v]++
		}
	}
	for v := 1; v <= 33; v++ {
		base[v] /= float64(longN)
	}
	raw := map[int]float64{}
	sum := 0.0
	for _, w := range windows {
		n := w
		if n > len(ds) {
			n = len(ds)
		}
		if n < 1 {
			continue
		}
		c := make([]float64, 34)
		for _, d := range ds[len(ds)-n:] {
			for _, v := range d.Red {
				c[v]++
			}
		}
		meanA, meanB := 0.0, 0.0
		for v := 1; v <= 33; v++ {
			c[v] /= float64(n)
			meanA += c[v]
			meanB += base[v]
		}
		meanA /= 33
		meanB /= 33
		num, da, db := 0.0, 0.0, 0.0
		for v := 1; v <= 33; v++ {
			a := c[v] - meanA
			b := base[v] - meanB
			num += a * b
			da += a * a
			db += b * b
		}
		corr := 0.0
		if da > 0 && db > 0 {
			corr = num / math.Sqrt(da*db)
		}
		agreement := 0.5 + 0.5*corr
		reliability := float64(n) / float64(n+60)
		r := reliability * (0.25 + 0.75*agreement)
		raw[w] = r
		sum += r
	}
	for w, v := range raw {
		out[w] = v / sum
	}
	return out
}
func buildFusionModel(ds []Draw, windows []int) FusionModel {
	m := FusionModel{WindowWeights: reliabilityWeights(ds, windows), SumDist: map[int]float64{}, ZoneDist: map[string]float64{}}
	if len(ds) > 0 {
		m.Prev = ds[len(ds)-1]
	}
	for w, weight := range m.WindowWeights {
		n := w
		if n > len(ds) {
			n = len(ds)
		}
		if n == 0 {
			continue
		}
		cnt := make([]int, 34)
		for _, d := range ds[len(ds)-n:] {
			for _, v := range d.Red {
				cnt[v]++
			}
		}
		for v := 1; v <= 33; v++ {
			rate := (float64(cnt[v]) + 0.5) / (float64(n) + 33.0/6.0)
			ratio := rate / (6.0 / 33.0)
			m.Red[v] += weight * math.Max(0, math.Min(1, ratio/2))
		}
	}
	// 蓝球：长期平滑频率与最近30期表现合成。
	blueN := 0
	blueCnt := [17]int{}
	for _, d := range ds {
		if d.Blue >= 1 && d.Blue <= 16 {
			blueCnt[d.Blue]++
			blueN++
		}
	}
	recentN := minInt(30, len(ds))
	recent := [17]int{}
	validRecent := 0
	for _, d := range ds[len(ds)-recentN:] {
		if d.Blue >= 1 && d.Blue <= 16 {
			recent[d.Blue]++
			validRecent++
		}
	}
	for v := 1; v <= 16; v++ {
		long := (float64(blueCnt[v]) + 1) / (float64(blueN) + 16)
		short := (float64(recent[v]) + 0.5) / (float64(validRecent) + 8)
		m.Blue[v] = 0.65*long + 0.35*short
	}
	sumCount := map[int]int{}
	zoneCount := map[string]int{}
	repeatCount := [7]int{}
	oddCount := [7]int{}
	for i, d := range ds {
		sum, odd := 0, 0
		z := [3]int{}
		for _, v := range d.Red {
			sum += v
			if v%2 == 1 {
				odd++
			}
			z[(v-1)/11]++
		}
		sumCount[sum]++
		oddCount[odd]++
		zoneCount[zoneKeyFusion(z)]++
		if i > 0 {
			repeatCount[intersectionFusion(d.Red, ds[i-1].Red)]++
		}
	}
	for k, v := range sumCount {
		m.SumDist[k] = float64(v+1) / float64(len(ds)+180)
	}
	for k, v := range zoneCount {
		m.ZoneDist[k] = float64(v+1) / float64(len(ds)+30)
	}
	for k, v := range oddCount {
		m.OddDist[k] = float64(v+1) / float64(len(ds)+7)
	}
	for k, v := range repeatCount {
		m.RepeatDist[k] = float64(v+1) / float64(max(1, len(ds)-1)+7)
	}
	return m
}
func GenerateAdaptiveFusion(ds []Draw, windows []int, poolN int, seed int64) []FusionPick {
	if poolN < 100 {
		poolN = 100
	}
	m := buildFusionModel(ds, windows)
	r := rand.New(rand.NewSource(seed))
	seen := map[[6]int]bool{}
	pool := make([]FusionPick, 0, poolN)
	for tries := 0; tries < poolN*60 && len(pool) < poolN; tries++ {
		red := weightedFusionRed(m.Red, r)
		if seen[red] {
			continue
		}
		seen[red] = true
		x := scoreFusion(red, m)
		x.Blue = weightedFusionBlue(m.Blue, r)
		pool = append(pool, x)
	}
	sort.Slice(pool, func(i, j int) bool { return pool[i].TotalScore > pool[j].TotalScore })
	out := []FusionPick{}
	for _, x := range pool {
		ok := true
		for _, y := range out {
			if intersectionFusion(x.Red, y.Red) > 3 {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, x)
		}
		if len(out) == 2 {
			break
		}
	}
	return out
}
func weightedFusionRed(w [34]float64, r *rand.Rand) [6]int {
	p := make([]int, 33)
	for i := range p {
		p[i] = i + 1
	}
	var d [6]int
	for k := 0; k < 6; k++ {
		total := 0.0
		for _, v := range p {
			total += math.Max(.001, w[v])
		}
		x := r.Float64() * total
		idx := len(p) - 1
		for i, v := range p {
			x -= math.Max(.001, w[v])
			if x <= 0 {
				idx = i
				break
			}
		}
		d[k] = p[idx]
		p = append(p[:idx], p[idx+1:]...)
	}
	sort.Ints(d[:])
	return d
}
func weightedFusionBlue(w [17]float64, r *rand.Rand) int {
	total := 0.0
	for i := 1; i <= 16; i++ {
		total += w[i]
	}
	x := r.Float64() * total
	for i := 1; i <= 16; i++ {
		x -= w[i]
		if x <= 0 {
			return i
		}
	}
	return 16
}
func scoreFusion(red [6]int, m FusionModel) FusionPick {
	x := FusionPick{Red: red}
	for _, v := range red {
		x.NumberScore += m.Red[v] / 6
		x.Sum += v
		if v%2 == 1 {
			x.Odd++
		}
		x.Zones[(v-1)/11]++
	}
	for i := 1; i < 6; i++ {
		if red[i]-red[i-1] == 1 {
			x.Consecutive++
		}
	}
	x.Repeat = intersectionFusion(red, m.Prev.Red)
	// 结构模型B：按历史结构频率评分；每项使用平滑，避免零频率。
	sum := m.SumDist[x.Sum] * 180
	odd := m.OddDist[x.Odd] * 7
	zone := m.ZoneDist[zoneKeyFusion(x.Zones)] * 30
	repeat := m.RepeatDist[x.Repeat] * 7
	cons := map[int]float64{0: .34, 1: .44, 2: .18, 3: .03, 4: .002}[x.Consecutive]
	x.StructureScore = .22*clipFusion(sum) + .18*clipFusion(odd) + .20*clipFusion(zone) + .12*cons + .12*clipFusion(repeat) + .16*pairStructure(red, m)
	balance := clipFusion(1 - math.Abs(float64(x.Sum)-102)/100)
	x.TotalScore = .40*x.NumberScore + .40*x.StructureScore + .20*balance
	return x
}
func pairStructure(red [6]int, m FusionModel) float64 { _ = m; return .5 } // 当前版本不对稀疏共现对作过拟合奖励。
func clipFusion(x float64) float64 {
	if x < 0 {
		return 0
	}
	if x > 1 {
		return 1
	}
	return x
}
func zoneKeyFusion(z [3]int) string { return fmt.Sprintf("%d:%d:%d", z[0], z[1], z[2]) }
func intersectionFusion(a, b [6]int) int {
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
func PrintAdaptiveFusion(xs []FusionPick) {
	fmt.Println("\n===== V3.1 双模型融合推荐（两组） =====")
	for i, x := range xs {
		fmt.Printf("%d. 红球 %02d %02d %02d %02d %02d %02d + 蓝球 %02d | 总分%.4f 单号%.4f 结构%.4f 和值%d 奇数%d 三区%d:%d:%d 连号%d 重号%d\n", i+1, x.Red[0], x.Red[1], x.Red[2], x.Red[3], x.Red[4], x.Red[5], x.Blue, x.TotalScore, x.NumberScore, x.StructureScore, x.Sum, x.Odd, x.Zones[0], x.Zones[1], x.Zones[2], x.Consecutive, x.Repeat)
	}
}
func WriteAdaptiveFusion(path string, source Draw, xs []FusionPick) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{"source_issue", "rank", "red1", "red2", "red3", "red4", "red5", "red6", "blue", "total_score", "number_score", "structure_score", "sum", "odd", "zones", "consecutive", "repeat"})
	for i, x := range xs {
		r := []string{source.Issue, strconv.Itoa(i + 1)}
		for _, v := range x.Red {
			r = append(r, fmt.Sprintf("%02d", v))
		}
		r = append(r, fmt.Sprintf("%02d", x.Blue), fmt.Sprintf("%.6f", x.TotalScore), fmt.Sprintf("%.6f", x.NumberScore), fmt.Sprintf("%.6f", x.StructureScore), strconv.Itoa(x.Sum), strconv.Itoa(x.Odd), zoneKeyFusion(x.Zones), strconv.Itoa(x.Consecutive), strconv.Itoa(x.Repeat))
		if err := w.Write(r); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}
func RunAdaptiveFusionBacktest(ds []Draw, windows []int, periods, poolN int, seed int64) {
	if periods < 1 {
		return
	}
	periods = min(periods, len(ds)-100)
	if periods < 1 {
		return
	}
	start := len(ds) - periods
	type agg struct{ total, best, at3, at4, at5, blue int }
	var model, random agg
	rng := rand.New(rand.NewSource(seed + 77123))
	for i := start; i < len(ds); i++ {
		pred := GenerateAdaptiveFusion(ds[:i], windows, poolN, seed+int64(i)*7919)
		if len(pred) != 2 {
			continue
		}
		hits := [2]int{}
		for j, p := range pred {
			hits[j] = intersectionFusion(p.Red, ds[i].Red)
			model.total += hits[j]
			if p.Blue == ds[i].Blue && ds[i].Blue > 0 {
				model.blue++
			}
		}
		best := max(hits[0], hits[1])
		model.best += best
		if best >= 3 {
			model.at3++
		}
		if best >= 4 {
			model.at4++
		}
		if best >= 5 {
			model.at5++
		}
		for rep := 0; rep < 200; rep++ {
			a := randomFusion(rng)
			b := randomFusion(rng)
			for tries := 0; intersectionFusion(a, b) > 3 && tries < 50; tries++ {
				b = randomFusion(rng)
			}
			ha, hb := intersectionFusion(a, ds[i].Red), intersectionFusion(b, ds[i].Red)
			random.total += ha + hb
			bm := max(ha, hb)
			random.best += bm
			if bm >= 3 {
				random.at3++
			}
			if bm >= 4 {
				random.at4++
			}
			if bm >= 5 {
				random.at5++
			}
			if rng.Intn(16)+1 == ds[i].Blue {
				random.blue++
			}
			if rng.Intn(16)+1 == ds[i].Blue {
				random.blue++
			}
		}
	}
	n := float64(periods)
	rn := n * 200
	fmt.Println("\n===== V3.1 双模型融合滚动样本外回测 =====")
	fmt.Printf("测试期数%d；每期2组融合候选；随机对照每期200批两组\n", periods)
	fmt.Printf("融合：红球总命中/期%.3f 最佳命中均值%.3f 至少3+ %.2f%% 至少4+ %.2f%% 至少5+ %.2f%% 蓝球命中/组%.2f%%\n", float64(model.total)/n, float64(model.best)/n, float64(model.at3)/n*100, float64(model.at4)/n*100, float64(model.at5)/n*100, float64(model.blue)/(2*n)*100)
	fmt.Printf("随机：红球总命中/期%.3f 最佳命中均值%.3f 至少3+ %.2f%% 至少4+ %.2f%% 至少5+ %.2f%% 蓝球命中/组%.2f%%\n", float64(random.total)/rn, float64(random.best)/rn, float64(random.at3)/rn*100, float64(random.at4)/rn*100, float64(random.at5)/rn*100, float64(random.blue)/(2*rn)*100)
	fmt.Println("说明：该回测用于探索比较；正式调整权重前应保存逐期配对结果并进行区块Bootstrap与多重比较校正。")
}
func randomFusion(r *rand.Rand) [6]int {
	p := make([]int, 33)
	for i := range p {
		p[i] = i + 1
	}
	var d [6]int
	for i := 0; i < 6; i++ {
		j := r.Intn(len(p))
		d[i] = p[j]
		p = append(p[:j], p[j+1:]...)
	}
	sort.Ints(d[:])
	return d
}
