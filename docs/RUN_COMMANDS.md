# 双色球项目运行命令手册

本文档集中保存项目常用命令。所有命令均在项目根目录 `lottery/` 下执行。

## 1. 环境检查

```bash
go version
python3 --version
```

## 2. 更新历史开奖数据

```bash
python3 scripts/download_ssq_800.py
```

数据文件位置：

- 完整双色球数据：`data/raw/ssq_history_800.csv`
- 旧版红球-only兼容数据：`data/processed/red_only_legacy.csv`

下载后先检查脚本输出的最新期号，并确认数据截止期号。预测目标期不能提前混入历史数据。

## 3. 运行预测与回测程序

入口：`cmd/ssq-predict/main.go`

```bash
go run ./cmd/ssq-predict \
  -data data/raw/ssq_history_800.csv \
  -backtest 200 \
  -mc 50000 \
  -change-mc 10000 \
  -bootstrap 10000 \
  -prob-mc 5000 \
  -random-reps 500 \
  -recent-short 30 \
  -recent-long 100 \
  -decay-half-life 45 \
  -red-prior 10 \
  -blue-prior 5 \
  -max-overlap 3 \
  -seed 20261126 \
  -pred-out outputs/predictions/predictions.csv \
  -archive outputs/predictions/prediction_archive.csv \
  -backtest-out outputs/backtests/backtest.csv \
  -portfolio-backtest-out outputs/backtests/portfolio_backtest.csv
```

### 常用参数说明

| 参数 | 含义 |
|---|---|
| `-data` | 历史开奖数据文件 |
| `-backtest` | 滚动样本外回测期数 |
| `-mc` | 蒙特卡洛模拟次数 |
| `-change-mc` | 变点检测模拟次数 |
| `-bootstrap` | Bootstrap重抽样次数 |
| `-prob-mc` | 概率模拟次数 |
| `-random-reps` | 随机组合基准重复次数 |
| `-recent-short` | 短期统计窗口 |
| `-recent-long` | 长期统计窗口 |
| `-decay-half-life` | 时间衰减半衰期 |
| `-red-prior` | 红球先验强度 |
| `-blue-prior` | 蓝球先验强度 |
| `-max-overlap` | 组合之间允许的最大红球重合数 |
| `-seed` | 随机种子，固定后便于复现实验 |
| `-pred-out` | 当期预测结果输出路径 |
| `-archive` | 预测历史档案路径 |
| `-backtest-out` | 单注回测结果路径 |
| `-portfolio-backtest-out` | 组合回测结果路径 |

## 4. 运行历史规律分析程序（V3.1）

入口：`cmd/ssq-analysis/main.go`

```bash
go run ./cmd/ssq-analysis \
  -data data/raw/ssq_history_800.csv \
  -window 30 \
  -top 33 \
  -mc 10000 \
  -seed 20261126 \
  -candidates 20 \
  -bootstrap 2000 \
  -block-length 5
```

### 常用参数说明

| 参数 | 含义 |
|---|---|
| `-data` | 历史开奖数据文件 |
| `-window` | 近期统计窗口期数 |
| `-top` | 排行榜展示数量；红球全部展示可设为33 |
| `-mc` | 蒙特卡洛模拟次数 |
| `-seed` | 固定随机种子 |
| `-candidates` | 统计规则候选组合数量 |
| `-bootstrap` | 未来3/5期滑动窗口区间的移动区块Bootstrap次数 |
| `-block-length` | 移动区块长度（期），默认5 |

## 5. 开奖后核对预测档案

预测程序支持 `-settle` 和 `-archive` 参数。将实际开奖整理成程序支持的开奖 CSV 后执行：

```bash
go run ./cmd/ssq-predict \
  -settle path/to/actual_draw.csv \
  -archive outputs/predictions/prediction_archive.csv
```

请先确认实际开奖 CSV 的字段格式符合当前 `-settle` 解析逻辑。

## 6. 常用维护命令

格式化两个 Go 入口：

```bash
gofmt -w cmd/ssq-predict/main.go cmd/ssq-analysis/main.go
```

运行编译与测试检查：

```bash
go test ./...
```

静态检查：

```bash
go vet ./...
```

## 7. 实验记录建议

- 比较不同参数时，固定历史数据截止期、回测区间和随机种子。
- 每期预测必须使用开奖前的数据。
- 不要将目标期开奖号码混入训练数据。
- 保留每次运行的命令、Seed、数据截止期和输出 CSV。
- 历史出现率、遗漏条件频率和平滑估计不等于下一期确定中奖概率。


## V2.8 统计区间参数

```bash
go run ./cmd/ssq-analysis \
  -data data/raw/ssq_history_800.csv \
  -window 30 -top 33 -mc 10000 \
  -bootstrap 2000 -block-length 5 -seed 20261126
```

`-bootstrap` 控制未来窗口区间的移动区块Bootstrap次数；`-block-length` 控制连续抽样区块长度，默认5期。

## V2.4 组合差值推断

预测程序在 `portfolio_backtest.csv` 增加模型相对同约束随机组合的配对差值、95%移动区块Bootstrap区间及近似p值。建议正式评估至少使用100—200个样本外测试期；少于30期时不输出推断性区间。单注回测CSV新增红球和蓝球Brier Skill Score。


## V2.9 严格滚动样本外验证

```bash
go run ./cmd/ssq-predict -validate \
  -data data/raw/ssq_history_800.csv \
  -test-periods 200 \
  -min-train 100 \
  -random-reps 500 \
  -bootstrap 10000 \
  -block-length 5 \
  -recent-short 30 \
  -recent-long 100 \
  -decay-half-life 45 \
  -red-prior 10 \
  -blue-prior 5 \
  -candidate-pool 2500 \
  -candidate-attempts 3000 \
  -max-overlap 3 \
  -strategy-counts 2,2,2,3,3,2,3,3 \
  -seed 20261126
```

参数说明：
- `-test-periods`：从历史末尾取多少期逐期回测。
- `-min-train`：最少训练期数；实际首个训练窗口会随测试期数和数据量自动确定。
- `-random-reps`：每个测试期独立生成多少批同约束随机20注，越大随机基准均值越稳定。
- `-bootstrap`：移动区块Bootstrap次数。
- `-block-length`：按时间抽取的连续区块长度，默认5期。
- `-max-overlap`：模型组和随机组都使用的红球最大两注重合数。
- 其余模型参数与预测程序V2.4一致。验证程序不会进行参数搜索或自动调参。

输出写入 `outputs/validation/`，包括逐期结果、总体统计和Markdown报告。


## 8. V3.0 A-H策略贡献度分析

```bash
go run ./cmd/ssq-predict -strategy-analysis \
  -data data/raw/ssq_history_800.csv \
  -test-periods 200 \
  -min-train 100 \
  -random-reps 500 \
  -bootstrap 10000 \
  -block-length 5 \
  -recent-short 30 \
  -recent-long 100 \
  -decay-half-life 45 \
  -red-prior 10 \
  -blue-prior 5 \
  -candidate-pool 2500 \
  -candidate-attempts 3000 \
  -max-overlap 3 \
  -strategy-counts 2,2,2,3,3,2,3,3 \
  -seed 20261126
```

V3.0包括两组实验：

- **单策略对照**：A-H每种策略在每个目标期分别生成20注，与同一目标期的随机20注均值比较。
- **逐策略消融**：先按正式分配生成20注基线组合；每次移除一个策略，将空出的注数按其余策略原始配比使用最大余数法重分配，仍生成20注。差值定义为“基线减去移除后组合”，正数代表移除该策略后表现下降。

所有目标期均采用扩展窗口，只使用目标期开奖前的数据。每个策略候选池在该目标期只生成一次，供单策略和消融组合复用。随机对照与策略组合采用相同的红球最大重合限制。置信区间和p值使用移动区块Bootstrap；单策略比较还在每个抽样期内重抽随机基准重复样本，以计入随机基准的蒙特卡洛不确定性；单策略与消融两个检验家族分别对8策略×6指标执行Holm校正。

输出：
- `outputs/strategy-analysis/v30_solo_folds.csv`
- `outputs/strategy-analysis/v30_solo_summary.csv`
- `outputs/strategy-analysis/v30_ablation_folds.csv`
- `outputs/strategy-analysis/v30_ablation_summary.csv`
- `outputs/strategy-analysis/v30_report.md`

V3.0只诊断策略表现，不自动改变权重或策略注数。若据此提出新的策略配置，必须在新的前瞻性开奖数据上重新验证，不能在同一历史测试集反复调参后再宣称有效。

### 一键运行脚本

项目根目录执行：

```bash
bash scripts/run_strategy_analysis_v30.sh
```

该脚本固定使用本次V3.0报告对应的参数和随机种子，结果写入 `outputs/strategy-analysis/`。


## V3.1 多周期滚动排行

```bash
go run ./cmd/ssq-analysis \
  -data data/raw/ssq_history_800.csv \
  -window 30 \
  -top 33 \
  -mc 10000 \
  -bootstrap 10000 \
  -block-length 5 \
  -cycle-windows 30,60,100,200,400,800 \
  -cycle-out outputs/analysis/v31_cycle_ranking.csv \
  -seed 20261126
```

`-cycle-windows`可按期数调整；默认使用30、60、100、200、400、800期。窗口为滚动统计尺度，不代表已证实的开奖自然周期。


## 8. V3.1 多周期、自适应权重与双模型融合

```bash
go run ./cmd/ssq-analysis \\
  -data data/raw/ssq_history_800.csv \\
  -window 30 -top 33 -mc 10000 \\
  -seed 20261126 -candidates 20 \\
  -bootstrap 2000 -block-length 5 \\
  -cycle-windows 30,60,100,200,400,800 \\
  -cycle-out outputs/analysis/v31_cycle_ranking.csv \\
  -fusion-candidates 5000 \\
  -fusion-backtest 200 \\
  -fusion-out outputs/analysis/v31_fusion_recommendations.csv
```

### V3.1周期与融合说明

- 30/60/100/200/400期为滚动观察窗口；800期及以上是长期历史参照，不代表开奖存在固定周期。
- 各窗口权重按样本量可靠性与窗口频率相对长期基准的一致程度归一化；它是统计稳定性权重，不是通过未来开奖拟合的预测概率。
- 模型A：多窗口号码频率平滑评分；模型B：和值、奇偶、三区、连号、上期重号等历史结构评分。
- 当前融合组合评分为40%号码评分、40%结构评分、20%和值平衡项。蓝球单独使用长期平滑频率与最近30期频率。
- 每期回测采用扩展窗口，只使用开奖前记录生成两组组合；同期开奖与随机两组对照。当前报告为描述性对照，尚不应据此宣称融合模型具有预测优势。
- 输出：`outputs/analysis/v31_cycle_ranking.csv`、`outputs/analysis/v31_fusion_recommendations.csv`。
- V3.0 A-H策略预测、策略消融和V2.9严格验证入口均保留，未被本次分析脚本替换。
