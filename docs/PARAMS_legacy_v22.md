# 双色球统计预测系统 V2.2 使用与实验说明

## 1. 文件与运行环境

- `main_v22.go`：完整 Go 程序，标准库实现，无需第三方依赖。
- Go 1.20 或更新版本建议。
- 历史数据支持：
  - 6列：红球1—红球6；
  - 7列：红球1—红球6、蓝球；
  - 9列：期号、日期、红球1—红球6、蓝球。
- 9列数据格式与 `ssq_history_800.csv` 兼容。历史记录建议按旧到新排列；识别到数字期号倒序时会自动翻转。

## 2. 主要升级内容

1. 修复蓝球贝叶斯先验：`-blue-prior` 现在真正参与模型计算。
2. 红球回测Brier不再使用 `6*w/sum(w)` 作为错误的近似入选概率，而是用与逐次不放回抽样器一致的蒙特卡洛抽样估计33个号码的边际入选概率。
3. 增加蓝球Brier评分，同时保留蓝球Log Loss。
4. 增加20注组合级滚动回测。
5. 每个回测期同时生成20注策略组合与20注随机组合，做同口径比较。
6. 每次正式预测将20组结果追加到预测档案，并为每组保存当次窗口、衰减半衰期、红蓝先验、模拟次数、候选池、重合限制、策略分配及随机种子设置，便于复现实验。
7. 支持导入实际开奖，逐组核对红球、蓝球，并追加保存结算明细。
8. 单期开奖只结算，不自动调整模型参数。

## 3. 生成当期20组预测

```bash
go run main_v22.go \
  -data ssq_history_800.csv \
  -backtest 100 \
  -mc 10000 \
  -change-mc 3000 \
  -bootstrap 2000 \
  -prob-mc 1200 \
  -recent-short 20 \
  -recent-long 60 \
  -decay-half-life 25 \
  -red-prior 5 \
  -blue-prior 2 \
  -candidate-pool 2500 \
  -candidate-attempts 3000 \
  -max-overlap 4 \
  -strategy-counts 2,2,2,3,3,2,3,3 \
  -seed 20261123 \
  -pred-out predictions.csv \
  -archive prediction_archive.csv \
  -backtest-out backtest.csv \
  -portfolio-backtest-out portfolio_backtest.csv
```

如果不指定 `-seed` 或设为0，每次运行使用新的随机种子；使用非0种子可复现实验。

## 4. 开奖后核对真实结果

将实际开奖结果保存为单行CSV，建议9列：

```csv
issue,date,red1,red2,red3,red4,red5,red6,blue
2026134,2026-11-24,1,5,12,18,23,31,6
```

示例期号和号码仅用于说明格式，请替换为真实开奖数据。

运行：

```bash
go run main_v22.go \
  -settle actual_draw.csv \
  -archive prediction_archive.csv
```

程序会：
- 读取预测档案中最近一批20组；
- 与实际红球、蓝球逐组比较；
- 检查实际期号是否晚于预测来源期号；
- 在终端显示命中情况；
- 将明细追加到 `settlement_results.csv`。

结算模式不需要重新运行历史统计，也不需要传入 `-data`。

注意：预测档案是追加式文件。每次预测后都应保留同一份 `prediction_archive.csv`，不要覆盖或清空。结算默认核对档案最后一批预测。

## 5. 输出文件说明

| 文件 | 内容 |
|---|---|
| `predictions.csv` | 当前运行生成的20组候选号码 |
| `prediction_archive.csv` | 历次预测档案，追加保存 |
| `settlement_results.csv` | 每批预测与实际开奖的逐组命中明细 |
| `backtest.csv` | 8种策略的单注滚动回测 |
| `portfolio_backtest.csv` | 20注组合与随机20注基准的组合级回测 |

### backtest.csv 的关键指标

- `avg_red_hits`：单注平均红球命中数。
- `red_inclusion_probability_brier_mc`：基于抽样器蒙特卡洛边际入选概率估计的红球Brier分数，越低越好。
- `blue_brier`：蓝球多分类Brier分数，越低越好。
- `blue_logloss`：蓝球Log Loss，越低越好。

### portfolio_backtest.csv 的关键指标

策略20注与随机20注使用相同测试期：
- 每期20注红球命中总数均值；
- 每期最佳红球命中数均值；
- 至少一注命中3+、4+的比例；
- 20注中蓝球至少命中一次的比例。

组合级随机对照每期重新抽取20注互不重复的随机红球组合，蓝球独立随机抽取。

## 6. 所有实验参数

| 参数 | 默认值 | 含义 | 调整建议 |
|---|---:|---|---|
| `-data` | `data.csv` | 历史开奖CSV | 使用完整、经核验的开奖数据 |
| `-backtest` | 100 | 最近滚动测试期数 | 100—200起步；越大运行越久 |
| `-mc` | 2000 | 红球频率整体蒙特卡洛次数 | 正式分析建议10000以上 |
| `-change-mc` | 300 | 变点整体校准模拟次数 | 正式分析建议3000—10000 |
| `-bootstrap` | 1000 | Bootstrap重复次数 | 1000—5000 |
| `-prob-mc` | 1200 | 回测边际入选概率模拟次数/策略/测试期 | 建议1200—5000；越大越稳定、越慢 |
| `-random-reps` | 100 | 每个测试期随机20注组合基准重复次数 | 建议100—1000；越大基准越稳定、运行越慢 |
| `-random-reps` | 100 | 每个测试期随机20注组合基准重复次数 | 建议100—1000；越大基准越稳定、运行越慢 |
| `-recent-short` | 30 | 短期频率窗口 | 实验10、20、30、40 |
| `-recent-long` | 80 | 长期近期频率窗口 | 必须不小于短窗；实验40、60、80、120 |
| `-decay-half-life` | 30 | 指数衰减半衰期（期） | 实验15、25、30、45、60 |
| `-red-prior` | 5 | 红球Beta先验总强度，先验均值为6/33 | 实验2、5、10、20 |
| `-blue-prior` | 2 | 蓝球Beta先验总强度，先验均值为1/16 | 实验1、2、5、10 |
| `-candidate-pool` | 2500 | 每种策略候选池上限 | 1000—10000；影响搜索范围和耗时 |
| `-candidate-attempts` | 3000 | 每种策略候选生成尝试下限 | 3000—20000；太低可能导致候选不足 |
| `-max-overlap` | 4 | 最终20组之间允许的最大红球重合数 | 3—5；越小越强调组合分散 |
| `-strategy-counts` | `2,2,2,3,3,2,3,3` | A—H策略分配，必须合计20 | 可实验不同分配 |
| `-seed` | 0 | 随机种子 | 非0可复现实验，0每次随机 |
| `-pred-out` | `predictions.csv` | 当前预测输出文件 | 按实验命名保存 |
| `-archive` | `prediction_archive.csv` | 预测历史档案 | 每次预测保持同一路径 |
| `-backtest-out` | `backtest.csv` | 单注回测输出 | 按实验命名保存 |
| `-portfolio-backtest-out` | `portfolio_backtest.csv` | 20注组合回测输出 | 按实验命名保存 |
| `-settle` | 空 | 实际开奖CSV；指定后进入结算模式 | 与 `-archive` 配合使用 |

策略顺序：
- A：随机基准
- B：热号
- C：冷号
- D：冷热均衡
- E：贝叶斯
- F：时间衰减
- G：规则约束
- H：综合集成

## 7. 如何科学调整参数

推荐采用时间顺序切分，避免未来数据泄漏：

1. 训练集：例如前600期，用于建立模型。
2. 验证集：例如第601—700期，用于选择参数。
3. 独立测试集：例如第701—800期，只做最终评估，不参与调参。
4. 新开奖：预测文件先保存，开奖后再结算。

每次只调整一类参数：
- 第一轮只比较 `recent-short` 和 `recent-long`；
- 第二轮固定窗口，再比较 `decay-half-life`；
- 第三轮比较 `red-prior` 和 `blue-prior`；
- 第四轮比较策略分配、候选池和重合约束。

不要根据单期开奖结果立即改参数。至少积累50—100期样本外结果后再复核，且仍要检查置信区间和不同时间段表现。

## 8. 评价口径与重要限制

- 单注红球理论平均命中数为 `6×6/33 = 1.0909`。
- 单注蓝球理论命中率为 `1/16 = 6.25%`。
- 一注红球命中3个及以上的理论概率约为5.77%。
- 任意指定一组红球的理论概率都是 `1/C(33,6) = 1/1,107,568`。
- 20注组合的“至少一注命中3+”概率不能与单注概率直接比较，必须和同样20注的随机组合对照。
- 模型权重和组合评分是启发式排序，不等于下一期真实中奖概率。
- 本版的红球Brier分数使用抽样器蒙特卡洛估计边际入选概率；它仍有模拟误差，`-prob-mc` 越高估计越稳定。
- 20注组合回测中的随机对照每个测试期重复生成 `-random-reps` 批随机20注样本，汇总平均值和比例，以降低随机基准自身的模拟噪声；仍建议延长测试期数。
- 彩票开奖若公平且独立，历史冷热和遗漏不会改变下一期的理论开奖概率。回测优势必须在独立样本外数据中持续出现，才值得进一步研究。

## 9. 建议的正式运行配置

先验证数据和程序流程：

```bash
go run main_v22.go -data ssq_history_800.csv -backtest 100 -mc 2000 -change-mc 300 -bootstrap 1000 -prob-mc 1200 -seed 20261123
```

正式研究时再提高模拟次数：

```bash
go run main_v22.go -data ssq_history_800.csv -backtest 200 -mc 20000 -change-mc 5000 -bootstrap 5000 -prob-mc 5000 -seed 20261123
```

高模拟次数主要提高统计估计精度，不会自动提高选号命中率。


```bash
日常模拟
go run main_v22.go \
  -data ssq_history_800.csv \
  -backtest 100 \
  -mc 10000 \
  -change-mc 3000 \
  -bootstrap 2000 \
  -prob-mc 1200 \
  -random-reps 100 \
  -recent-short 30 \
  -recent-long 100 \
  -decay-half-life 45 \
  -red-prior 10 \
  -blue-prior 5 \
  -seed 20261123
  
  
推荐使用
go run main_v22.go \
  -data ssq_history_800.csv \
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
  -seed 20261123

高计算量
go run main_v22.go \
  -data ssq_history_800.csv \
  -backtest 300 \
  -mc 100000 \
  -change-mc 30000 \
  -bootstrap 30000 \
  -prob-mc 10000 \
  -random-reps 1000 \
  -recent-short 30 \
  -recent-long 100 \
  -decay-half-life 45 \
  -red-prior 10 \
  -blue-prior 5 \
  -seed 20261123
  

```

