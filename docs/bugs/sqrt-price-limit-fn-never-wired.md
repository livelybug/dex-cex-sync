# Bug: `executor.CalculateSqrtPriceLimitX96` 死代码——文档与实现不符、从未接线

- **诊断日期**: 2026-10-16
- **状态**: 已诊断；owner 已选定修复方向 = **真实现方向语义并接线**（设计见 §3，尚未实施）
- **基准**: 分支 `livelybug/fix-chart-price-lines`，HEAD `6b8e497`（SPL 常量修复，已提交未推送）
- **发现背景**: 修复 "submit loop: execute swap: failed to estimate gas: execution reverted: SPL"
  （keeper 买方向修正必崩，根因 `chain/v3.go` TickMath 常量错，已修）期间，顺带定位到
  `executor/limit.go` 这个从未接线的止损函数。SPL 修复与本文档相互独立。

## 1. 症状（为什么这是 bug）

`keeper/internal/executor/limit.go` 的 `CalculateSqrtPriceLimitX96(targetPrice, isSellBase)`：

- **生产代码零调用**——swap 执行路径从未使用任何计算式 limit；
- **文档注释描述了实现根本没有的行为**（方向性、相对当前价）；
- **唯一的"方向"测试是真空的**（不可能失败）。

它不是行为 bug（没被调用就无所谓错误行为），而是**规格先行的脚手架 + 从未交付 +
测试为通过实现而写**——一旦有人照文档接线，立刻复现 SPL 类崩溃（见 §2.5）。

## 2. 诊断（2026-10-16，静态分析，子代理全量核实）

### 2.1 调用方普查

`grep -rn "CalculateSqrtPriceLimitX96" --include='*.go'` 共 10 处，全部在
`limit.go`（定义）与 `limit_test.go`（自测）内。生产路径完全绕开它：

- `chain.PoolTrader` 接口（`chain/interface.go:54`）：
  `ExecuteSwap(ctx, poolAddress, tokenIn, amountIn, minAmountOut)` —— **没有 limit 参数**；
- `executor/submit.go:108` 走上述接口；`CorrectionTask`（submit.go:20-31）带 `TargetPrice`
  但无 limit 字段；
- `chain/v3.go:193-198`、`chain/v4.go:292-295`：按 `zeroForOne` 硬编码
  `MinSqrtRatioPlusOne / maxSqrtRatioMinusOne()`（全距 limit）。

非代码引用仅两处规划文档：`docs/PLAN.md:180`、`docs/wave2-keeper-engine.md:134-138`。

### 2.2 文档 vs 实现的四重背离

文档注释（limit.go:7-14 原文）：

```go
// CalculateSqrtPriceLimitX96 computes the sqrtPriceLimitX96 for a V3/V4 swap
// to prevent overshooting the target price.
//
// For isSellBase=true (pushing price down), the limit is set below the current
// sqrt price to cap how far the price can fall.
// For isSellBase=false (pushing price up), the limit is set above.
//
// Formula: sqrtPriceX96 = sqrt(price) * 2^96
```

实现（limit.go:15-26）：`targetPrice <= 0` 返回 0，否则无条件 `sqrt(targetPrice)*2^96` 截断。

1. **`isSellBase` 从未被读取**——sell→下方 / buy→上方纯属虚构；
2. **承诺相对"当前"sqrt 价，函数拿不到当前价**（只吃 targetPrice）；池价在计算与
   执行之间还会漂移，无钳位、无 buffer；
3. `limit == sqrt(target)` 精确相等时，若执行时 current==target，违反池子
   **严格不等式**检查（v3 'SPL'，v4 PriceLimitAlreadyExceeded）；
4. `targetPrice<=0 → 0` 未在文档提及，而 `sqrtPriceLimitX96=0 always reverts`
   （v3.go:157 自己的注释）。

### 2.3 测试形同虚设

- `TestCalculateSqrtPriceLimitX96`（limit_test.go:9-53）：只断言 `Sign()`——方向参数
  是变化输入却无区分性期望，**默默固化"参数无效"**；
- `TestCalculateSqrtPriceLimitX96Math`（:55-69）：钉死无参数公式本身；
- `TestCalculateSqrtPriceLimitX96SellVsBuy`（:71-83）：**唯一语句是 `t.Logf`，不可能失败**；
  其注释（:77-79）宣称"方向逻辑由调用方处理"——而这样的调用方根本不存在（§2.1）。

### 2.4 出身：出生即死

`git log --follow` 唯一提交 `6856e83`（2026-05-12，"feat(keeper): add Wave 2 HTTP API
endpoints and keeper engine"，25 文件 +3231 行）。limit.go 与 limit_test.go 同提交加入，
从无调用方被加/删——**born dead**。规划文档显示它本应是活的保险机制：

- `PLAN.md:180`（任务 2A.9）: "`CalculateSqrtPriceLimitX96(targetPrice, isSellBase)` ——
  sqrtPriceLimitX96 硬止损保护，防止 overshoot"；
- `wave2-keeper-engine.md:134-138`: "isSellBase=true 时 limit < 当前 sqrtPrice；
  isSellBase=false 时 limit > 当前"。

即规格要求的是**方向感知、相对当前价**的行为——实现只交付了 `sqrt(target)·2^96`，
集成步骤（类似 2A.12 接 DetermineDirection/SearchOptimalAmount 那样）从未发生。

### 2.5 若照文档接线的爆炸半径

v3 池 swap 前置检查 `MIN <= limit < MAX` 且 limit 必须在当前价**移动方向的正前侧**
（v3 'SPL' revert；v4 PriceLimitAlreadyExceeded / PriceLimitOutOfBounds）。例：base=token0、
池价 69000、CEX 目标 70000，若方向/偏差符号翻转使 sell-base 走了
`CalculateSqrtPriceLimitX96(70000, true)`，返回的 `sqrt(70000)·2^96` 在当前价**上方**，
而 sell 推价下行 → 立即 revert、gas 白烧、修正永远不落地——与本仓 2026-10-16 修掉的
SPL 崩溃（`6b8e497`，`chain/v3.go` 常量错误）完全同类。

## 3. 已选修复方向：真实现方向语义并接线（owner 2026-10-16 拍板）

### 3.1 核心洞察：原签名缺两样东西（这正是它从未被接线的结构性原因）

1. **当前价**。方向不该由 `isSellBase` **声明**，而应由 `current` vs `target` **推导**
   （target < current → 价格要降 → limit 在下方；反之在上方），推导即自校验。
   `isSellBase` 参数整个删掉。
2. **token 方向（orientation）**。`sqrtPriceX96 = sqrt(token1/token0)·2^96`，而 keeper 的
   `targetPrice` 是 **quote-per-base**。base 是 token0 还是 token1 决定是否取倒数
   （`eth_btc` 池 token0=BTC、目标却是 ETH/BTC，最容易栽）。计算必须在**池子方向**
   （token1-per-token0）里做，入口先换算。

### 3.2 目标语义：带边止损（band-edge），不是精确目标价

```
limit = sqrt(target·(1±tol))·2^96      （± 取价格移动方向同侧，tol = 1%）
```

- `tol` **必须 ≥ SearchOptimalAmount 的验收容差**（同为 1%）：搜索本就允许最终价落在
  目标 ±1% 带内。若 limit 钉在 target 精确值，估计略微过冲的候选会被池子提前截断 →
  部分成交 → `amountOut < MinAmountOut` → router revert，修正会变脆。两处容差抽成
  **共享常量**（如 `executor.AcceptanceTolerance`）防漂移。
- 正常路径：搜索出的 amountIn 落在带内，全额成交，limit 不触发。
- 异常路径（搜索与执行之间链价漂移）：swap 在带边缘**物理停止**，部分成交被
  `MinAmountOut`（当前即零滑点全量报价）挡下 → revert——硬止损语义：宁可不做，不过冲。

### 3.3 接线架构（v2 零改动）

```
keeper.go processBlock（任务构建处，已有 pp/tokenIn/targetPrice）
   │  换算 target → 池子方向（base≠token0 则取倒数）
   │  limit, err := CalculateSqrtPriceLimitX96(current1Per0, target1Per0, tol)
   │  方向自检：zeroForOne=(tokenIn==token0)，zeroForOne ⇒ limit 必须 < 当前 sqrtPrice
   ▼
CorrectionTask += SqrtPriceLimitX96 字段
   ▼
SubmitLoop.processTask：type-assert 可选能力接口（不碰 PoolTrader 公共接口）
   │  type LimitedTrader interface { ExecuteSwapWithLimit(..., limit *big.Int) }
   │  实现（v3/v4）→ 带 limit 执行；未实现（v2）→ 原路径
   ▼
v3.go / v4.go：ExecuteSwapWithLimit(limit)   ← limit 为 nil 时回退 MIN+1/MAX-1
   执行前预检：limit 与当前 slot0 的相对侧 + TickMath 边界
   └ 错侧（竞态：别人已把价格修过目标）→ 返回哨兵错误 ErrLimitPassed
      → SubmitLoop 记 correction_logs(success=false)，不走 errs channel、不崩 keeper
```

两个设计理由：

- **可选接口而非改 `PoolTrader.ExecuteSwap` 签名**：V2 路由没有 `sqrtPriceLimitX96`
  概念，改公共接口会逼 v2 吞无意义参数。
- **错侧竞态"跳过不崩"**：submit loop 的错误会直达 `Keeper.Run()` 杀掉进程（SPL 崩溃
  的机制）。limit 错侧是可预期的日常竞态（搜索与执行隔着 submit 队列），应记日志跳过。

### 3.4 具体改动清单（6 文件，估 ~250 行含测试）

| 文件 | 改动 |
|---|---|
| `executor/limit.go` | 重写：`CalculateSqrtPriceLimitX96(current1Per0, target1Per0, tol float64) (*big.Int, error)`；big.Float 全程；方向推导+自校验；TickMath 边界钳位（极端 target 钳到 MAX-1/MIN+1）；target==current → error |
| `executor/search.go` | 内联的 `0.01` 抽成共享常量（与 limit 的 tol 同源） |
| `executor/submit.go` | `CorrectionTask` 加字段；`LimitedTrader` + `ErrLimitPassed`；processTask 路由与跳过 |
| `chain/v3.go` | ExecuteSwap 拆出带 limit 的内部方法；实现 `ExecuteSwapWithLimit`；slot0 相对侧预检 |
| `chain/v4.go` | 同上（边界用 `4295128740 / 1461446…0341`，见 §4.2 的草案版警告） |
| `keeper.go` | 任务构建处方向换算 + 算 limit + 方向自检（失败 log+skip，~15 行） |

### 3.5 测试计划

1. **limit.go 单测（红先行）**：方向推导（target 高/低于 current）、带边位置
   （≈√(1.01) 偏移）、target==current 报错、极端值钳位、golden 值精度；
2. **方向不变量测试（最重要的新防线）**：对每个 (pool, tokenIn) 组合断言
   `zeroForOne ⇔ limit < 当前 sqrtPrice`——纯本地可判；**eth_btc 反向池专门出 case**；
3. **submit_test**：带 limit 任务路由到 `ExecuteSwapWithLimit`（fake trader）；
   `ErrLimitPassed` → 记日志、errs channel 无消息；
4. **v3/v4 打包测试**：自定义 limit 正确进 calldata；nil 回退全距；
5. **实网验证**：`keeper/debug/repro-spl` 加 `-limit target` 档（用真实 target 算带边
   limit）跑 v3 btc_usdt 的 estimateGas——偏差存在时即真场景。

### 3.6 决策点（推荐值；实施前 owner 可改）

| # | 决策 | 推荐 | 理由 |
|---|---|---|---|
| 1 | limit 位置 | 带边缘 `target·(1±1%)` | 精确 target 会让带内过冲候选被截断→脆 |
| 2 | 错侧竞态处理 | 预检+记日志跳过 | revert 沿现有语义会崩 keeper；竞态属日常 |
| 3 | 接口形态 | 可选能力接口 `LimitedTrader` | 改公共签名连累 v2（无 limit 概念） |

### 3.7 实施顺序（每步独立可测，小提交链）

① limit.go 重写+单测 → ② v3/v4 `ExecuteSwapWithLimit`+打包测试 →
③ submit/keeper 接线+路由测试 → ④ 实网 harness 验证。

## 4. 周边事实（捡起此任务必读）

### 4.1 TickMath 边界（SPL 修复 `6b8e497` 已落的常量）

v3-core 与现行 v4-core 的边界相同：`MIN_SQRT_RATIO=4295128739`，
`MAX_SQRT_RATIO=1461446703485210103287273052203988822378723970342`；池子强制
`MIN < limit < MAX`。keeper 现用"全距"值 `4295128740 / 1461446…0341`
（`chain/v3.go`，v3/v4 共享）。教训：**2^160−1 是早期 v4 草案值**，曾导致所有买方向
修正必 revert 'SPL'（见 `keeper/debug/repro-spl/` 与 commit `6b8e497` 的 message）。

### 4.2 官方 Sepolia v4 manager 是草案版字节码（影响 v4 侧实证）

`0xE03A1074c86CFeDd5C142C4F04F1a1536e203543`（区块 7258946 部署）的
`Initialize` 事件是 `Initialize(bytes32,address,address,uint24,int24,address,uint160,int24)`
（topic0 `0xdd466e67…`，3 indexed + 5 data 字），**非现行 v4-core 的
`Initialize(bytes32,uint160,int24)`**；其 `ModifyLiquidity` 签名也不同（现行签名的
topic `0xf208f491…` 链上从不命中）。含义：v4 侧 limit 常数按**现行** v4-core 推导，
草案版 TickMath 若不同，需等 #16 流动性落地后**首笔真实 v4 swap 实证**（失败只是
revert，不损失资金）。v3 侧已实证无误（`repro-spl` 实网 gas estimate 通过）。

### 4.3 v4 三池从未有过流动性（#16）

签名无关全生命周期扫描（topic1=本仓 poolId，区块 10842723→11924811）：唯一事件是
3 个 `Initialize`（2026-05-1x，区块 10842723-25）；零 `ModifyLiquidity`、零 `Swap`；
`state.liquidity=0` ×3；quote 全部 `NotEnoughLiquidity(poolId)`。因此本设计的 v4 侧
接线**无法实网验证**，只能靠单测+打包测试；实网验证与 #16 的流动性播种绑定。
探针：`keeper/debug/repro-v4-liquidity/`（未提交）。

### 4.4 eth_btc 反向池

`eth_btc` 池部署时价格方向倒置（token0=BTC；keeper.go:306-319 有 inverted-pool 探测
与显示侧调整 hack）。limit 计算只在**池子方向**做（token1-per-token0），与该 hack
无关，但 §3.5-2 的方向不变量测试必须给这个池专门出 case。

### 4.5 工具与提交状态

- `keeper/debug/repro-spl/`：SPL 复现回路（estimate-only，已提交）；
- `keeper/debug/repro-v4-liquidity/`：v4 流动性取证探针（未提交，owner 定去留）；
- `6b8e497` SPL 常量修复已提交、未推送。

## 5. 快速复现 / 验证命令

```bash
cd keeper
set -a && source ../deploy/.env && set +a

# SPL 回路（红/绿判定，v3 实证）
go run ./debug/repro-spl -limit current

# v4 流动性取证（quick 模式 + 全生命周期扫描）
go run ./debug/repro-v4-liquidity -quick -scanliq

# 本 bug 的静态证据
grep -rn "CalculateSqrtPriceLimitX96" --include='*.go' internal
```

## 6. 更新（2026-10-17）：#16 已落地，v4 侧实证解锁 + 新事实

- 三池流动性已播种（区块 11933765 起），quoter 双向绿——§4.3 的"v4 侧接线无法实网
  验证"已解锁；实施本设计时可用 `contracts/scripts/e2e-fork-v4-swap.ts` 做 fork 实证。
- **新事实（fork 实测，影响本设计）**：该草案版字节码 `swap()` 的 **负
  amountSpecified = exact-input，正 = exact-output**（与现行 v4 相反）。keeper
  `v4.go` ExecuteSwap 已改为 `Neg(amountIn)`；未来 `ExecuteSwapWithLimit` 接线必须
  沿用该符号约定（limit 判断不受影响，amountSpecified 符号会）。
- settle 需 `sync(currency)` + 转账进 PoolManager（`0x5212cba1`），V4SwapRouter 已
  修复并重新部署（见 DEPLOYMENT.md §12）；`state.liquidity` 在 extsload 基槽 +3。
