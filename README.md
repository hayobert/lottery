# 双色球分析项目

项目包含两个独立 Go 程序：预测回测程序、历史规律统计程序。V3.1完整保留V3.0的预测、V2.9严格滚动验证、V3.0策略贡献度与消融分析；历史统计程序新增30/60/100/200/400/800多周期排行、基于窗口样本量与跨窗口稳定性的自适应权重，以及双模型融合两组推荐和滚动样本外回测。

## 目录结构

```text
lottery/
├── go.mod
├── cmd/
│   ├── ssq-predict/
│   │   ├── main.go                 # V2.4 预测、组合生成、滚动回测、开奖结算
│   │   ├── validation.go           # V2.9 严格滚动验证
│   │   ├── validation_test.go      # V2.9验证测试
│   │   ├── strategy_analysis.go    # V3.0策略独立评估与消融
│   │   └── strategy_analysis_test.go
│   └── ssq-analysis/
│       ├── main.go                 # 历史规律与概率统计
│       ├── cycle.go                # V3.1多周期滚动排行
│       └── cycle_test.go           # 周期窗口与统计边界测试
├── scripts/
│   ├── download_ssq_800.py         # 下载并校验历史数据
│   └── run_strategy_analysis_v30.sh # 一键运行V3.0策略分析
├── data/
│   ├── raw/
│   │   └── ssq_history_800.csv     # 完整原始开奖数据：期号、日期、6红、1蓝
│   └── processed/
│       └── red_only_legacy.csv     # 旧版仅红球数据，兼容旧格式，非首选数据源
├── outputs/
│   ├── predictions/                # 预测号码与预测档案
│   ├── backtests/                  # 原有单注及组合回测
│   ├── validation/                 # V2.9逐期严格滚动验证结果
│   ├── strategy-analysis/          # V3.0单策略及消融结果
│   └── analysis/                   # 规律分析报告
└── docs/
    └── PARAMS_legacy_v22.md        # 旧版参数说明，供查阅
```

## 两个程序的职责

### 1. 预测与回测程序

入口：`cmd/ssq-predict/main.go`

负责：
- 预测策略及20组候选组合
- 红球、蓝球模型评分
- 滚动样本外回测
- 随机基准比较
- 预测档案追加
- 开奖后结算

### 2. 历史规律分析程序

入口：`cmd/ssq-analysis/main.go`

负责：
- 红球33个号码、蓝球16个号码历史频率排行
- 冷热、遗漏及条件频率
- 连号、重号、和值、跨度、奇偶、大小、三区
- 尾数、模3、模4、质数
- 共现、自相关、马尔可夫及随机对照
- 统计规律报告

两个程序目前保持独立源码，避免同一目录下两个 `package main` 的入口冲突。后续若要共享数据结构和统计函数，再抽取到 `internal/`，本次不做大规模重构。

## 首次准备

在项目根目录执行：

```bash
python3 scripts/download_ssq_800.py
```

脚本会将完整数据写入 `data/raw/ssq_history_800.csv`，旧版红球-only兼容文件写入 `data/processed/red_only_legacy.csv`。

注意：下载脚本中的补录期号和来源快照是脚本当前写死的历史补录信息。每次下载后应检查终端显示的最新、最早期号，并核对数据源；不要把旧补录记录当成永远最新的开奖数据。

## 运行：预测与回测

```bash
go run ./cmd/ssq-predict   -data data/raw/ssq_history_800.csv   -backtest 200   -mc 50000   -change-mc 10000   -bootstrap 10000   -prob-mc 5000   -random-reps 500   -recent-short 30   -recent-long 100   -decay-half-life 45   -red-prior 10   -blue-prior 5   -max-overlap 3   -seed 20261126   -pred-out outputs/predictions/predictions.csv   -archive outputs/predictions/prediction_archive.csv   -backtest-out outputs/backtests/backtest.csv   -portfolio-backtest-out outputs/backtests/portfolio_backtest.csv
```

## 运行：历史规律分析与V3.1双模型融合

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

V3.1新增参数：
- `-cycle-windows`：多周期窗口，默认30、60、100、200、400、800期。
- `-cycle-out`：每个红球在各窗口中的频数、频率、理论频率比、排名和遗漏CSV。
- `-fusion-candidates`：双模型融合候选池规模。
- `-fusion-backtest`：最近N期逐期扩展窗口回测；每期只使用目标期开奖前数据。
- `-fusion-out`：当前期两组融合候选CSV。

周期窗口不是自然开奖周期。30/60/100/200/400期用于观察短中长期变化，800期及以上作为长期历史基准；窗口权重按样本量和与长期频率横截面的稳定性计算，不把权重称为真实中奖概率，也不使用目标期未来数据。双模型融合分数为排序启发式，不改变公平独立开奖的组合理论概率。

## 运行：严格滚动样本外验证 V2.9

验证模式复用预测程序的同一份模型代码，不复制一套预测实现，也不自动调参。每个目标期只使用此前开奖训练；随机对照组与模型组均为20注，并采用相同最大重合约束。

```bash
go run ./cmd/ssq-predict -validate \\
  -data data/raw/ssq_history_800.csv \\
  -test-periods 200 \\
  -min-train 100 \\
  -random-reps 500 \\
  -bootstrap 10000 \\
  -block-length 5 \\
  -recent-short 30 \\
  -recent-long 100 \\
  -decay-half-life 45 \\
  -red-prior 10 \\
  -blue-prior 5 \\
  -candidate-pool 2500 \\
  -candidate-attempts 3000 \\
  -max-overlap 3 \\
  -strategy-counts 2,2,2,3,3,2,3,3 \\
  -seed 20261126
```

默认输出：
- `outputs/validation/v29_fold_results.csv`：逐期模型与随机基准结果。
- `outputs/validation/v29_summary.csv`：总体配对差异、移动区块Bootstrap区间及Holm校正p值。
- `outputs/validation/v29_report.md`：完整实验报告。

当前802期历史数据已用于此前模型观察和调试，因此这次属于严格按时间切分的历史滚动评估，但不是从未查看过的封存测试集。未来应冻结版本和参数，逐期保存开奖前预测，进行真正前瞻性验证。

## 运行：策略贡献度分析 V3.0

V3.0不改变V2.4预测模型的权重，也不自动挑选或修改策略。它执行两类独立实验：

1. A-H八种策略分别独立生成20注，与同约束随机20注比较。
2. 对当前20注混合组合逐一移除A-H某一种策略，把空出的注数按剩余策略原始配比重新分配，仍保持20注，测量该策略在当前组合中的边际贡献。

每个目标期只用此前历史训练；每种策略的候选池在该期只生成一次，并由独立策略实验和消融实验复用，以减少重复计算并保持组合间可比性。分析不会自动改变正式预测参数。

```bash
go run ./cmd/ssq-predict -strategy-analysis \\
  -data data/raw/ssq_history_800.csv \\
  -test-periods 200 \\
  -min-train 100 \\
  -random-reps 500 \\
  -bootstrap 10000 \\
  -block-length 5 \\
  -recent-short 30 \\
  -recent-long 100 \\
  -decay-half-life 45 \\
  -red-prior 10 \\
  -blue-prior 5 \\
  -candidate-pool 2500 \\
  -candidate-attempts 3000 \\
  -max-overlap 3 \\
  -strategy-counts 2,2,2,3,3,2,3,3 \\
  -seed 20261126
```

默认输出：
- `outputs/strategy-analysis/v30_solo_folds.csv`：A-H单策略逐期数据。
- `outputs/strategy-analysis/v30_solo_summary.csv`：A-H独立策略对照、置信区间和Holm校正。
- `outputs/strategy-analysis/v30_ablation_folds.csv`：逐策略移除后的逐期数据。
- `outputs/strategy-analysis/v30_ablation_summary.csv`：逐策略消融汇总及显著性校正。
- `outputs/strategy-analysis/v30_report.md`：完整V3.0报告。

单策略比较的区块Bootstrap同时重抽随机基准重复样本，以计入基准自身的蒙特卡洛不确定性；每个分析家族分别对8种策略×6项指标进行Holm校正。历史数据曾用于此前实验，不是完全未查看的封存测试集；V3.0结果仅用于策略诊断，不可直接宣称未来有预测优势。

## V3.1 多周期统计分析

V3.1不把800期硬定义为一个开奖周期。它将窗口长度视为滚动观察尺度：

| 窗口 | 用途 |
|---:|---|
| 30期 | 短期波动 |
| 60期 | 短中期变化 |
| 100期 | 中期观察 |
| 200期 | 阶段性表现 |
| 400期 | 长期阶段参照 |
| 800期 | 当前数据集的长历史基准；数据增加后继续扩展 |

窗口会随最新开奖滚动。例如最新数据增加一期，最近30期窗口就向前滚动一期。每个窗口分别输出33个红球的出现次数、出现率、相对理论边际率(6/33)的比值、窗口内排名和当前遗漏，并写入CSV。

运行命令：

```bash
go run ./cmd/ssq-analysis \\
  -data data/raw/ssq_history_800.csv \\
  -window 30 \\
  -top 33 \\
  -mc 10000 \\
  -bootstrap 10000 \\
  -block-length 5 \\
  -cycle-windows 30,60,100,200,400,800 \\
  -cycle-out outputs/analysis/v31_cycle_ranking.csv \\
  -seed 20261126
```

历史不足某个窗口长度时，程序使用现有全部期数，并在报告中明确显示实际样本量，不补造历史。`-cycle-windows`可自定义窗口，例如`30,60,100,200,400,800`。

重要解释：30/60/100/200/400/800是人为设定的观察窗口，不是已证明的开奖自然周期。每期红球边际理论概率仍为6/33；遗漏、冷热和周期排名不能证明号码“该出”或“该回归”。窗口之间高度重叠，因此各窗口不是独立样本，不能把多个窗口同时显著当成多份独立证据。

## 开奖后结算

将实际开奖保存为符合预测程序支持格式的 CSV，然后执行：

```bash
go run ./cmd/ssq-predict   -settle path/to/actual_draw.csv   -archive outputs/predictions/prediction_archive.csv
```

## 输出文件归属

| 输出 | 目录 |
|---|---|
| 当期20组预测 | `outputs/predictions/` |
| 长期预测档案 | `outputs/predictions/` |
| 单注回测 | `outputs/backtests/` |
| 20注组合回测 | `outputs/backtests/` |
| 规律分析报告 | `outputs/analysis/`（后续可增加文件输出） |

## 重要约定

- 完整数据统一使用 `data/raw/ssq_history_800.csv`。
- 完整记录包含期号、日期、红球6个、蓝球1个。
- 预测生成、V2.9验证与V3.0策略分析均通过 `cmd/ssq-predict` 的不同模式运行；历史规律分析独立运行 `cmd/ssq-analysis`；V3.1周期排行由该程序输出。
- 历史出现率、条件频率和平滑估计不是下一期确定中奖概率。
- 每期预测必须使用开奖前的数据；开奖后再结算，不能把目标期开奖号码混入训练数据。
- `go.mod` 沿用压缩包中的模块与 Go 版本声明，本次目录整理不擅自升级依赖。

## 命令手册

所有下载、预测、统计分析、开奖核对和维护命令统一见 [`docs/RUN_COMMANDS.md`](docs/RUN_COMMANDS.md)。

## 当前版本

- 预测程序：V2.4，保留八策略、20注候选、滚动回测、随机基准、预测档案与开奖结算；新增组合级配对区块Bootstrap推断及红/蓝Brier Skill Score。
- 统计程序：V2.8，保留V2.7的遗漏、冷热、连号、重号、马尔可夫、共现等分析；未来3/5期滑动窗口改用移动区块Bootstrap区间。
- 验证模式：V2.9，复用V2.4预测器，执行逐期扩展窗口验证、同约束随机对照、配对移动区块Bootstrap及Holm多重比较校正。
- 策略分析模式：V3.0，评估A-H八种策略的独立表现，并执行逐策略移除/配比重分配消融分析；不自动调参、不自动修改预测策略。
- 统计程序新增 `-bootstrap` 与 `-block-length` 参数。
- 预测程序组合回测新增模型相对同约束随机组合的差值、95%区间与近似p值。
- 新增预测程序测试，覆盖配对区块Bootstrap的可复现性和零差值情况。

验证命令：

```bash
gofmt -w cmd/ssq-predict/*.go cmd/ssq-analysis/*.go
go test ./...
go vet ./...
go build ./...
```
