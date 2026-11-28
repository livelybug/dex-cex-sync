# 实施计划：Simple Price Keeper on Sepolia

生成时间：2026-05-12 | 更新：2026-05-13 Wave 2 完成确认

## 需求复述

构建三组件系统：
1. **Solidity 部署脚本**（M1+M2）— 一键部署代币+池子+LP销毁+配置输出
2. **Go 价格同步机器人 Keeper**（M3+M4+M5+M6）— 监控偏差+修正执行+链上交互+事件索引+HTTP API
3. **React Web UI**（M7+M8+M9+M10）— 钱包连接+价格展示+普通 swap+用户数据

通过 docker-compose 一键部署所有服务。

## 依赖关系分析

```
M1 (代币合约) ──→ M2 (池子部署+配置输出) ──→ 所有链上操作
                                       │
M5 (链上交互层) ←── M2 导出的合约地址
    │
    ├── M3 (价格监控引擎)
    ├── M4 (价格修正执行引擎)
    └── M6 (HTTP API + 事件索引)

M7 (钱包连接) ←── 可独立开发（mock 合约地址）
    │
    ├── M8 (价格展示) ←── 依赖 M6 API (price_snapshots)
    ├── M9 (普通 swap) ←── 需合约地址
    └── M10 (用户数据) ←── 依赖 M6 API
```

关键依赖链：M1 → M2 → M5 → M3 + M4。前端可使用 mock 地址并行开发，价格走势数据依赖 M6 的 `price_snapshots`。

---

## Wave 状态

| Wave | 状态 | 备注 |
|---|---|---|
| Wave 0 | ✅ 完成 | main 分支 |
| Wave 1 | ✅ 完成 | contracts + UI 直接 merge；keeper 手动提取（目录结构修正） |
| Wave 2 | ✅ 完成 | 三线并行，keeper-engine + keeper-api 合并为一个 commit，ui-pages 独立合并 |
| Wave 3 | 🔲 待开始 | |
| Wave 4 | 🔲 待开始 | |

---

## Wave 1 完成记录

Wave 1 三个线程均已完成并合入 main：
- `contracts/feat/deploy-setup` → 直接 merge（结构正确）
- `ui/feat/base` → 直接 merge（结构正确）
- `origin/keeper/feat/core` → **手动 git show 提取**到 `keeper/` 子目录（远程分支目录结构错误，无法正常 merge）

旧分支已删除（远程+本地），代码已保留在 main 历史中。

### Wave 1 已交付文件

**contracts/**
- `contracts/BTCBeta.sol`, `USDTBeta.sol`, `ETHBeta.sol` — ERC20 代币合约
- `test/BTCBeta.t.sol`, `ETHBeta.t.sol`, `USDTBeta.t.sol` — Foundry 单元测试
- `scripts/deploy.ts` — 代币部署
- `scripts/deploy-pools.ts` — V2/V3/V4 池子创建+流动性
- `scripts/burn-lp.ts` — LP 销毁
- `scripts/distribute-tokens.ts` — 代币分配
- `scripts/export-config.ts` — 合约地址 JSON 输出

**keeper/**
- `cmd/keeper/main.go` — 入口，已连接 config/db/chain/events/monitor
- `internal/chain/interface.go` — PoolQuerier + PoolTrader + ChainClient 接口
- `internal/chain/v2.go` — V2 getReserves + swap + quote
- `internal/chain/v3.go` — V3 slot0 + exactInputSingle + QuoterV2
- `internal/chain/v4.go` — V4 getState + swap + Quoter
- `internal/db/db.go` — SQLite 3 表 + 迁移 + 写入方法
- `internal/events/scanner.go` — V2 Swap 事件增量扫描
- `internal/monitor/wsclient.go` — WebSocket newHeads + 自动重连
- `internal/config/config.go` — JSON 配置加载

**ui/**
- `components/wallet/WalletButton.tsx` + `WalletProvider.tsx` — MetaMask 连接
- `hooks/useWallet.ts` + `useContracts.ts` — 钱包+合约 hooks
- `config/contracts.ts` — 合约地址配置（mock）
- `components/layout/Header.tsx` + `Layout.tsx` — 布局
- `components/ui/Button.tsx` — 通用按钮

---

## Wave 2 完成记录

Wave 2 两个分支已完成并合入 main：

- `wave2/keeper-engine` → merge 到 main（commit `df61abe`）。实际包含 **M3+M4+M5+M6** 全部 keeper 代码（engine + API 合并在一个分支，非独立合并）。
- `wave2/ui-pages` → merge 到 main（commit `7804941`）。

实际合并路径与计划略有不同：计划中 `wave2/keeper-api` 独立合并，实际 keeper-api 内容被纳入 `wave2/keeper-engine` 分支的 commit `6856e83` 中一并合入。`origin/wave2/keeper-api` 远程分支未合并，其内容已通过 `wave2/keeper-engine` 到达 main。

### Wave 2 已交付文件

**keeper/ (engine + api)**
- `internal/binance/binance.go` + `binance_test.go` — Binance REST 价格获取（M3）
- `internal/monitor/deviation.go` + `deviation_test.go` — 偏差计算 + ±1% 阈值判定（M3）
- `internal/monitor/derived.go` + `derived_test.go` — 派生价格计算，运行时检测 token0/token1 排序（M3）
- `internal/monitor/snapshot.go` + `snapshot_test.go` — 每区块 5 池子 price_snapshots 写入（M3）
- `internal/executor/direction.go` + `direction_test.go` — 修正方向判定（M4）
- `internal/executor/search.go` + `search_test.go` — 1e12 wei 起步倍增+二分搜索最优 amount（M4 起，#34 改）
- `internal/executor/limit.go` + `limit_test.go` — sqrtPriceLimitX96 硬止损计算（M4）
- `internal/executor/submit.go` + `submit_test.go` — nonce chan 串行交易提交 + 固定 gas（M4）
- `internal/keeper/keeper.go` — 主循环整合：WS newHeads → 并行检查 5 池子 → 快照 → 修正（M3+M4）
- `internal/chain/integration_test.go` — M5 集成测试（真实 RPC GetPoolPrice + QuoteSwap）
- `internal/api/api.go` + `api_test.go` — 4 个 HTTP API 端点（M6）
- `internal/db/queries.go` + `queries_test.go` — DB 查询层（M6）
- `cmd/keeper/main.go` — 入口更新，集成 API + engine

**ui/ (pages)**
- `components/PriceChart.tsx` — Recharts LineChart + 15s 轮询增量（M8）
- `components/PairSelector.tsx` — 5 池子选择器（M8）
- `components/Balances.tsx` — 持仓页面（M10）
- `components/TransactionHistory.tsx` — 交易历史页面（M10）
- `api/keeper.ts` — Keeper API 调用封装

### Wave 2 验收确认

| 子模块 | 验收项 | 状态 |
|--------|--------|------|
| M3 监控 | deviation_test.go, derived_test.go, snapshot_test.go | ✅ |
| M4 执行 | direction_test.go, search_test.go, limit_test.go, submit_test.go | ✅ |
| M5 集成 | integration_test.go（真实 RPC 只读） | ✅ |
| M6 API | api_test.go（4 端点 JSON 格式） | ✅ |
| M8+M10 UI | PriceChart + PairSelector + Balances + TransactionHistory | ✅ |

---

## Wave 2 详细规划（TDD）

### 设计决策汇总（grill session 结论）

| # | 决策 | 选择 |
|---|---|---|
| D1 | 三线并行策略 | API 从 db 层直接读，不依赖引擎运行 |
| D2 | TDD 范围 | M3/M4 严格 TDD，M5 集成测试（真实 RPC），M6 手工验证，UI 浏览器验证 |
| D3 | M5 集成测试范围 | 只读（GetPoolPrice + QuoteSwap），不花 gas |
| D4 | 分支合并策略 | 先合 keeper-engine，keeper-api 再 rebase 到最新 main |
| D5 | argmin 搜索方向 | 固定规则：偏差正负决定 tokenIn（偏高卖基准代币，偏低买基准代币） |
| D6 | argmin 搜索上限 | 动态：池子储备的 10%，超过则放弃本轮修正 |
| D7 | 派生价格方向 | 运行时检测 token0/token1 排序（根据地址字典序） |
| D8 | 派生价格精度 | float64 + 0.01% 容差吸收浮点误差 |
| D9 | 价格快照范围 | 5 个池子全写（含 V2 BTC/USDT），不清理 |
| D10 | 启动检查分级 | RPC+SQLite+ETH 余额=必须通过（crash）；WS+Binance=警告+重试 |
| D11 | ETH 余额不足 | 直接 crash 退出 |
| D12 | balances 地址来源 | 仅 swap_events 中的地址 |
| D13 | balanceOf 调用 | errgroup 并行，10 并发 |
| D14 | 前端数据更新 | 每 15s 轮询增量，默认 1 小时，`?hours=N` 扩展 |
| D15 | nonce 管理 | chan 串行发交易（检查并行，发送串行） |
| D16 | gas 策略 | 固定 2 Gwei（Sepolia 测试网） |

### 分支规划

| 分支 | 内容 | 基于 |
|---|---|---|
| `wave2/keeper-engine` | M3 价格监控 + M4 修正算法 + M5 集成测试 | main |
| `wave2/keeper-api` | M6 HTTP API + 事件索引完善 | main |
| `wave2/ui-pages` | M8 价格图 + M10 用户数据 | main |

合并顺序：先合 `wave2/keeper-engine` → main，再 `wave2/keeper-api` rebase 到最新 main 后合并。

### 线程1：`wave2/keeper-engine` — M3 + M4 + M5 集成测试

严格 TDD：每个步骤写一个测试 → 实现 → 通过 → 下一步。

| 步骤 | TDD | 内容 | 模块 | 预估 |
|---|---|---|---|---|
| 2A.1 | RED→GREEN | `internal/binance/binance.go`：`FetchPrice(pair string) (float64, error)` — Binance REST API 获取价格 | M3 | 0.3h |
| 2A.2 | RED→GREEN | `internal/monitor/deviation.go`：`CalculateDeviation(chainPrice, binancePrice float64) float64` — 偏差计算 | M3 | 0.2h |
| 2A.3 | RED→GREEN | `internal/monitor/deviation.go`：`IsOverThreshold(deviation float64) bool` — ±1% 阈值判定（含 0.01% 容差） | M3 | 0.2h |
| 2A.4 | RED→GREEN | `internal/monitor/derived.go`：`DerivedPrice(ethUSDT, btcUSDT float64, poolToken0, poolToken1 common.Address) (float64, error)` — 派生价格计算，运行时检测 token0/token1 排序 | M3 | 0.3h |
| 2A.5 | RED→GREEN | `internal/monitor/snapshot.go`：每区块 5 池子写入 price_snapshots（含 V2 BTC/USDT） | M3 | 0.2h |
| 2A.6 | RED→GREEN | `internal/executor/direction.go`：`DetermineDirection(deviation float64, baseToken common.Address) (tokenIn common.Address, isSellBase bool)` — 固定规则：偏高卖基准代币，偏低买基准代币 | M4 | 0.2h |
| 2A.7 | RED→GREEN | `internal/executor/search.go`：`SearchOptimalAmount(ctx, quoter PoolQuerier, pool, direction, targetPrice, reserveLimit) (*big.Int, error)` — argmin 二分搜索：1→2→4→8...倍增到储备 10% 上限，Quoter eth_call 模拟每个 candidate | M4 | 0.7h |
| 2A.8 | RED→GREEN | 全亏场景测试：所有 candidate 都亏钱时，仍选择亏损最小且能修到 ±1% 以内的量 | M4 | 0.3h |
| 2A.9 | RED→GREEN | `internal/executor/limit.go`：`CalculateSqrtPriceLimitX96(targetPrice, isSellBase) *big.Int` — sqrtPriceLimitX96 硬止损保护，防止 overshoot | M4 | 0.2h |
| 2A.10 | RED→GREEN | `internal/executor/submit.go`：`SubmitLoop(txChan <-chan *CorrectionTask, rpc *ethclient.Client, privateKey *ecdsa.PrivateKey)` — nonce 串行管理（chan 消费）+ 固定 2 Gwei gas | M4 | 0.3h |
| 2A.11 | RED→GREEN | 修正日志写入 correction_logs | M4 | 0.1h |
| 2A.12 | RED→GREEN | 主循环整合：`internal/keeper/keeper.go` — WS newHeads → 并行检查 5 池子偏差 → 快照写入 → 并行 argmin 搜索 → 串行提交交易 | M3+M4 | 0.5h |
| 2A.13 | RED→GREEN | 错误处理：RPC/Binance 重试 3 次（5s timeout），失败 skip；连续 10 次 crash | M3+M4 | 0.2h |
| 2A.14 | 集成测试 | `internal/chain/integration_test.go`：真实 RPC 调用 GetPoolPrice + QuoteSwap（V2/V3/V4），不花 gas | M5 | 0.3h |
| 2A.15 | 验证 | `go test -race ./...` + `go build ./...` + `go vet ./...` + Keeper 启动日志验证 | — | 0.2h |

### 线程2：`wave2/keeper-api` — M6 HTTP API

| 步骤 | TDD | 内容 | 模块 | 预估 |
|---|---|---|---|---|
| 2C.1 | RED→GREEN | `internal/db/queries.go`：`QueryPriceHistory(pool, pair string, hours int) ([]PriceSnapshot, error)` — 查询 price_snapshots，按时间排序 | M6 | 0.2h |
| 2C.2 | RED→GREEN | `internal/db/queries.go`：`QuerySwapEvents(address string) ([]SwapEvent, error)` — 查询 swap_events，支持 ?address= 过滤 | M6 | 0.2h |
| 2C.3 | RED→GREEN | `internal/api/api.go`：`GET /api/price-history?pair=&pool=&hours=` — 返回 JSON 数组 | M6 | 0.3h |
| 2C.4 | RED→GREEN | `internal/api/api.go`：`GET /api/transactions?address=` — 返回 JSON 数组 | M6 | 0.3h |
| 2C.5 | RED→GREEN | `internal/api/api.go`：`GET /api/balances` — swap_events 地址集 → errgroup 10 并发 balanceOf → 聚合返回 | M6 | 0.4h |
| 2C.6 | RED→GREEN | `internal/api/api.go`：`GET /api/keeper-status` — 返回各池子当前偏差 + 最后检查区块 | M6 | 0.3h |
| 2C.7 | 验证 | curl 各端点返回 200 + 正确 JSON 格式 | — | 0.2h |

### 线程3：`wave2/ui-pages` — M8 + M10

| 步骤 | TDD | 内容 | 模块 | 预估 |
|---|---|---|---|---|
| 2B.1 | 实现 | M8 `components/PriceChart.tsx`：Recharts `<LineChart>` + 每 15s 轮询 `/api/price-history?since=lastTimestamp` 增量更新 | M8 | 0.5h |
| 2B.2 | 实现 | M8 `components/PairSelector.tsx`：5 个池子选择器（V2/V3/V4 BTC-USDT, V4 ETH-USDT, V4 ETH-BTC） | M8 | 0.3h |
| 2B.3 | 实现 | M10 `components/Balances.tsx`：持仓页面，从 `/api/balances` 读取 | M10 | 0.4h |
| 2B.4 | 实现 | M10 `components/TransactionHistory.tsx`：交易历史页面，从 `/api/transactions` 读取 | M10 | 0.4h |
| 2B.5 | 实现 | `api/keeper.ts`：Keeper API 调用封装（price-history, balances, transactions, keeper-status） | 基础 | 0.2h |
| 2B.6 | 验证 | `npm run build` 无错误 + 浏览器功能验证 | — | 0.2h |

### 验收标准

**keeper-engine 验收（全部通过才算完）：**
1. `go test -race ./internal/monitor/...` — M3 偏差计算、阈值判定、派生价格测试通过
2. `go test -race ./internal/executor/...` — M4 argmin 算法测试通过（含全亏场景、sqrtPriceLimitX96）
3. `go test -race ./internal/chain/...` — M5 集成测试通过（真实 RPC GetPoolPrice + QuoteSwap）
4. `go build ./...` + `go vet ./...` — 编译+静态分析无错误
5. Keeper 启动后能连上 Sepolia WS、收到 newHeads、打印偏差检查日志

**keeper-api 验收（全部通过才算完）：**
1. 4 个端点各返回正确 JSON 格式：`/api/balances`、`/api/transactions`、`/api/keeper-status`、`/api/price-history`
2. `/api/price-history?pair=BTC-USDT&pool=v3` 返回按时间排序的数据点
3. `/api/keeper-status` 返回各池子当前偏差
4. Keeper 运行中 curl 各端点均返回 200

**ui-pages 验收（全部通过才算完）：**
1. 价格走势图能展示至少一个交易对的数据
2. 多交易对选择器能切换
3. 持仓页面能展示地址余额
4. 交易历史页面能展示记录
5. `npm run build` 无错误

---

## Wave 3：P1 功能 + 集成测试（~1.5h）— 双线并行

**线程A：前端 swap 功能**（分支 `wave3/ui-swap`）

| 步骤 | 内容 | 模块 | 预估 |
|---|---|---|---|
| 3A.1 | M9 V2 普通 swap 交易组件：token 选择 + 数量输入 + 价格影响预估 + 执行 | M9 | 0.7h |

**线程B：Keeper 集成测试**（分支 `wave3/keeper-integration`）

| 步骤 | 内容 | 模块 | 预估 |
|---|---|---|---|
| 3B.1 | M3+M4+M5 集成测试：Hardhat 本地分叉，干扰脚本在 V3/V4 上做 swap → 验证 Keeper 在 V3/V4 上修正；V2 上做 swap 后只需在 K 线图上显示价格变化，不需要 Keeper 修正 | 测试 | 0.5h |
| 3B.2 | M6 集成测试：Keeper 运行中 curl 验证 API 端点 + 事件索引数据正确性 | 测试 | 0.3h |
| 3B.3 | 修复集成测试中发现的问题 | 修复 | 0.3h |

**Wave 3 里程碑**：V2 swap 可用 + Keeper 状态页面可用 + 端到端集成测试通过

---

## Wave 4：部署与收尾（~1h）

| 步骤 | 内容 | 分支 |
|---|---|---|
| 4.1 | 合并所有分支到 main | main |
| 4.2 | docker-compose 完善：Keeper 容器 + UI 容器 + 环境变量 + volume 挂载 | main |
| 4.3 | Keeper 启动时 ETH 余额检查（不足则 crash 退出） | main |
| 4.4 | M2 集成测试：Sepolia 完整部署流程验证 | main |
| 4.5 | 部署文档（README.md：环境要求、faucet 步骤、一键部署、配置说明） | main |
| 4.6 | P2 UI 美化（如时间允许） | main |

**Wave 4 里程碑**：docker-compose 一键启动 + 完整部署文档 + 代码交付

---

## 分支策略

### 仓库结构

```
dex-cex-sync/
├── contracts/          # Hardhat 项目（部署脚本）+ Foundry（单元测试）
│   ├── contracts/      # Solidity 合约
│   ├── scripts/        # Hardhat 部署脚本
│   ├── test/           # Foundry 单元测试（forge test）
│   ├── foundry.toml    # Foundry 配置
│   └── hardhat.config.ts
├── keeper/             # Go 价格同步机器人
│   ├── cmd/keeper/      # 入口 main.go
│   ├── internal/
│   │   ├── monitor/    # M3 价格监控引擎（偏差计算、派生价格、快照）
│   │   ├── executor/   # M4 价格修正执行引擎（argmin、方向判定、交易提交）
│   │   ├── chain/      # M5 链上交互层（V2/V3/V4）
│   │   ├── api/        # M6 HTTP API
│   │   ├── binance/    # Binance 价格获取
│   │   ├── events/     # Swap 事件索引
│   │   ├── keeper/     # 主循环整合
│   │   ├── db/         # SQLite 存储
│   │   └── config/     # 配置加载
│   ├── config/         # 配置文件（合约地址等）
│   └── go.mod
├── ui/                 # React 前端
│   ├── src/
│   │   ├── components/ # React 组件
│   │   ├── hooks/      # 自定义 hooks
│   │   ├── api/        # Keeper API 调用
│   │   └── App.tsx
│   └── package.json
├── deploy/             # 部署配置
│   ├── docker-compose.yml
│   └── contracts.json  # 部署脚本输出的合约地址
├── scripts/            # 集成测试脚本
├── docs/
│   ├── PRD.md
│   ├── CONTEXT.md
│   └── PLAN.md
└── README.md
```

### Git 分支（新策略：Wave+Component 命名，单 Wave 生命周期）

| 分支 | 用途 | Wave | 状态 |
|---|---|---|---|
| `main` | 项目骨架、最终合并 | Wave 0, 4 | 活跃 |
| `wave2/keeper-engine` | M3+M4+M5+M6 全部 keeper（engine + API 合并） | Wave 2 | 已合并 |
| `wave2/keeper-api` | M6 HTTP API（远程分支未合并，内容已通过 engine 分支合入） | Wave 2 | 未合并（内容已合入） |
| `wave2/ui-pages` | M8 价格图 + M10 用户数据 | Wave 2 | 已合并 |
| `wave3/ui-swap` | M9 普通 swap 交易 | Wave 3 | 待创建 |
| `wave3/keeper-integration` | 端到端集成测试 | Wave 3 | 待创建 |

### 分支合并策略

- Wave 2 完成：`wave2/keeper-engine`（含 engine + API）→ main，`wave2/ui-pages` → main。实际 `wave2/keeper-api` 未独立合并，内容被纳入 `wave2/keeper-engine` 一并合入。
- Wave 3 完成后：`wave3/ui-swap` + `wave3/keeper-integration` → main
- Wave 4：在 main 分支上完成
- 每个 Wave 完成后分支关闭（不跨 Wave 复用）

---

## Keeper 参数汇总

| 参数 | 值 | 决策来源 |
|---|---|---|
| 初始本金 | 800万 BTC-Beta + 4亿 ETH-Beta + 4亿 USDT-Beta | CONTEXT.md |
| Gas 费用 | 固定 2 Gwei（Sepolia） | D16 |
| 修正策略 | argmin(亏损)，必须修到 ±1% 以内 | CONTEXT.md |
| 修正止损 | sqrtPriceLimitX96 hard stop | CONTEXT.md |
| 搜索方向 | 固定规则：偏差正负决定 tokenIn | D5 |
| 搜索上限 | 池子储备的 10%，超过放弃本轮 | D6 |
| 派生价格方向 | 运行时检测 token0/token1 排序 | D7 |
| 派生价格精度 | float64 + 0.01% 容差 | D8 |
| 价格源 | Binance REST API 轮询 | CONTEXT.md |
| 区块监听 | WebSocket newHeads 订阅 + 自动重连 | CONTEXT.md |
| 价格快照 | 5 池子全写（含 V2），不清理 | D9 |
| 并行修正 | 检查并行，交易串行（chan） | D15 |
| 数据存储 | SQLite（3 表），路径可配 | CONTEXT.md |
| 错误处理 | 重试 3 次/skip，连续 10 次失败 crash | CONTEXT.md |
| 启动检查 | RPC+SQLite+ETH=必须通过；WS+Binance=警告+重试 | D10 |
| ETH 余额不足 | 直接 crash 退出 | D11 |
| API 端口 | 8080 | CONTEXT.md |
| 事件索引 | 从 Keeper 启动时区块开始增量扫描 | CONTEXT.md |
| balances 地址 | 仅 swap_events 中的地址 | D12 |
| balanceOf 并发 | errgroup 10 并发 | D13 |

## 技术栈

| 组件 | 技术栈 |
|---|---|
| 链上合约 | Solidity + Hardhat（部署脚本）+ Foundry（单元测试） |
| 价格同步机器人 | Go（go-ethereum + modernc.org/sqlite（纯 Go，免 CGO） + net/http） |
| 前端 | React + ethers.js + MetaMask + Recharts |
| 部署 | docker-compose |

## 风险评估

| 风险 | 等级 | 缓解措施 |
|---|---|---|
| Uniswap V4 Sepolia 合约地址不稳定 | 高 | 默认可用，不做探测。如有问题 V4 实现可降级 |
| V3 流动性区间被挤出 | 中 | 依赖 V4 兜底；手动重提供脚本作为备选 |
| 1天时间限制 | 高 | Wave 1-2 为 P0 必须，Wave 3 为 P1，Wave 4 为 P2 |
| Sepolia 测试 ETH 不足 | 中 | 提前准备多个 faucet；README 文档化步骤；Keeper 启动时余额检查 |
| Go-ethereum 与 V4 合约交互复杂度 | 中 | M5 接口先定义，V4 实现渐进式开发 |
| M6 事件索引复杂度被低估 | 已缓解 | Wave 1 提前实现事件索引骨架，给足 ~1.5h 开发+调试时间 |
| Binance API / Sepolia RPC 不可用 | 中 | 重试+skip 机制；连续失败 crash + docker 自动重启 |
| keeper-engine + keeper-api 合并冲突 | 中 | 先合 engine，api 再 rebase；主要冲突点在 main.go |

## 时间估算总结

| Wave | 内容 | 预估时间 | 优先级 |
|---|---|---|---|
| Wave 0 | 项目初始化 | 0.5h | P0 ✅ |
| Wave 1 | 链上基础设施（三线并行） | 3h | P0 ✅ |
| Wave 2 | 核心逻辑（三线并行，TDD） | 4.5h | P0 ✅ |
| Wave 3 | P1 功能 + 集成测试（双线并行） | 1.5h | P1 |
| Wave 4 | 部署收尾 | 1h | P2 |
| **总计** | | **~10.5h** | |

## 并行度可视化

```
时间 ──→

Wave 0 (0.5h): main 分支项目骨架 ✅
     │
Wave 1 (3h):   ┌─ contracts/feat/deploy-setup (M1+M2: 代币+池子+LP销毁+配置输出) ✅
               ├─ keeper/feat/core 线程B (M5: 链上交互V2/V3/V4 + M6: SQLite+事件索引) ✅
               └─ ui/feat/base 线程C (M7: MetaMask连接) ✅
     │
Wave 2 (4.5h): ┌─ wave2/keeper-engine (M3+M4: 监控+argmin修正+快照+M5集成测试+M6 API) ✅
               ├─ wave2/keeper-api (M6: API端点+db查询，内容合入 engine 分支) ✅
               └─ wave2/ui-pages (M8+M10: 价格图+用户数据) ✅
     │
Wave 3 (1.5h): ┌─ wave3/ui-swap (M9: V2普通swap)
               └─ wave3/keeper-integration (端到端集成测试)
     │
Wave 4 (1h):   main 分支合并 + docker-compose + 文档
```

最大并行度：Wave 2 期间 3 条开发线同时进行。
