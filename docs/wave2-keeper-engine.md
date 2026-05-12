# Wave 2 实施提示词：keeper-engine

分支：`wave2/keeper-engine`
模块：M3 价格监控 + M4 修正算法 + M5 集成测试

---

## 项目背景

在 Sepolia 测试网上构建简易 DEX 系统，包含代币、多版本 Uniswap 池子、价格同步机器人（Keeper）、Web UI。Wave 0 和 Wave 1 已完成并合入 main。

## 你的分支

```bash
git checkout wave2/keeper-engine
```

## 当前代码状态

keeper/ 目录已有 Wave 1 骨架：

- `cmd/keeper/main.go` — 入口，已连接 config/db/chain/events/monitor
- `internal/chain/interface.go` — PoolQuerier + PoolTrader + ChainClient 接口
- `internal/chain/v2.go`, `v3.go`, `v4.go` — V2/V3/V4 实现
- `internal/db/db.go` — SQLite 3 表 + 迁移 + 写入方法（InsertSwapEvent/InsertPriceSnapshot/InsertCorrectionLog/GetLastScannedBlock）
- `internal/events/scanner.go` — V2 Swap 事件增量扫描
- `internal/monitor/wsclient.go` — WebSocket newHeads + 自动重连
- `internal/config/config.go` — JSON 配置加载

你需要新增以下文件：

- `internal/binance/binance.go` + `_test.go`
- `internal/monitor/deviation.go` + `_test.go`
- `internal/monitor/derived.go` + `_test.go`
- `internal/monitor/snapshot.go` + `_test.go`
- `internal/executor/direction.go` + `_test.go`
- `internal/executor/search.go` + `_test.go`
- `internal/executor/limit.go` + `_test.go`
- `internal/executor/submit.go` + `_test.go`
- `internal/keeper/keeper.go` — 主循环整合
- 修改 `cmd/keeper/main.go` — 加入修正循环

## 工作方式：严格 TDD

对每个步骤执行 RED→GREEN 循环：

1. 写一个测试（测试必须描述行为，不测实现细节）
2. 运行测试，确认失败（RED）
3. 写最小实现代码使测试通过（GREEN）
4. 下一步

**不要**先写完所有测试再写实现（水平切片）。每个循环是一个垂直切片。

## 设计决策（已确认）

| 决策 | 选择 |
|---|---|
| argmin 搜索方向 | 固定规则：偏差正负决定 tokenIn（偏高卖基准代币，偏低买基准代币） |
| argmin 搜索上限 | 动态：池子储备的 10%，超过则放弃本轮修正 |
| 派生价格方向 | 运行时检测 token0/token1 排序（根据地址字典序） |
| 派生价格精度 | float64 + 0.01% 容差吸收浮点误差 |
| 价格快照范围 | 5 个池子全写（含 V2 BTC/USDT），不清理 |
| 启动检查分级 | RPC+SQLite+ETH 余额=必须通过（crash）；WS+Binance=警告+重试 |
| ETH 余额不足 | 直接 crash 退出 |
| nonce 管理 | chan 串行发交易（检查并行，发送串行） |
| gas 策略 | 固定 2 Gwei（Sepolia 测试网） |
| M5 集成测试范围 | 只读（GetPoolPrice + QuoteSwap），不花 gas |

## 详细步骤

### 2A.1 — Binance 价格获取

- 文件：`internal/binance/binance.go`
- 接口：`FetchPrice(ctx context.Context, symbol string) (float64, error)`
- Binance REST API：`GET https://api.binance.com/api/v3/ticker/price?symbol=BTCUSDT`
- symbol 映射：BTCUSDT, ETHUSDT
- 测试：mock HTTP server 返回固定价格 → 验证解析正确

### 2A.2 — 偏差计算

- 文件：`internal/monitor/deviation.go`
- 函数：`CalculateDeviation(chainPrice, binancePrice float64) float64`
- 返回值：百分比偏差，如 0.015 = 1.5%
- 公式：(chainPrice - binancePrice) / binancePrice
- 测试：正常偏差、零偏差、极端偏差

### 2A.3 — 阈值判定

- 文件：`internal/monitor/deviation.go`
- 函数：`IsOverThreshold(deviation float64) bool`
- 阈值：±1%，含 0.01% 容差（即 math.Abs(deviation) > 0.0101 时返回 true）
- 测试：恰好 1%（true）、0.99%（false）、1.01%（true）、0%（false）

### 2A.4 — 派生价格

- 文件：`internal/monitor/derived.go`
- 函数：`DerivedPrice(ethUSDT, btcUSDT float64, token0Addr, token1Addr common.Address) (float64, error)`
- 派生价格 = ethUSDT / btcUSDT = ETH/BTC 比价
- 根据 token0/token1 地址字典序决定返回 price0/1 还是 price1/0
- 测试：正常派生、token0 < token1 排序、token0 > token1 排序

### 2A.5 — 价格快照

- 文件：`internal/monitor/snapshot.go`
- 函数：`WriteSnapshots(ctx context.Context, store *db.Store, poolPrices map[string]*chain.PoolPrice, binancePrices map[string]float64, blockNumber uint64) error`
- 5 个池子全写（含 V2 BTC/USDT），不清理
- 复用已有的 `store.InsertPriceSnapshot`
- 测试：mock db.Store，验证 5 行写入

### 2A.6 — 修正方向判定

- 文件：`internal/executor/direction.go`
- 函数：`DetermineDirection(deviation float64, baseToken, quoteToken common.Address) (tokenIn common.Address, isSellBase bool)`
- 规则：链上价格偏高（deviation > 0）→ 卖基准代币（tokenIn = baseToken）；偏低 → 买基准代币（tokenIn = quoteToken）
- 测试：偏高、偏低、零偏差

### 2A.7 — argmin 搜索

- 文件：`internal/executor/search.go`
- 函数：`SearchOptimalAmount(ctx context.Context, quoter chain.PoolQuerier, poolAddr common.Address, tokenIn common.Address, targetPrice float64, reserveLimit *big.Int) (*big.Int, *chain.SwapQuote, error)`
- 倍增搜索：1, 2, 4, 8, 16... 单位（1e18）直到超过 reserveLimit（池子储备 10%）
- 对每个 candidate 调用 quoter.QuoteSwap
- 选择能将价格修到 ±1% 以内且亏损最小的 amount
- V2 使用 x*y=k 公式精确反算（不走 Quoter）
- 测试：mock PoolQuerier 返回固定报价，验证最优量选择

### 2A.8 — 全亏场景

- 在 search.go 的测试中增加：所有 candidate 都亏钱时，选亏损最小且能修到 ±1% 以内的量
- 如果没有任何 amount 能修到 ±1% 以内，返回错误

### 2A.9 — sqrtPriceLimitX96 硬止损

- 文件：`internal/executor/limit.go`
- 函数：`CalculateSqrtPriceLimitX96(targetPrice float64, isSellBase bool) *big.Int`
- 计算目标价格对应的 sqrtPriceX96，作为 V3/V4 swap 的硬止损
- isSellBase=true 时 limit < 当前 sqrtPrice；isSellBase=false 时 limit > 当前
- 测试：验证计算的数学正确性

### 2A.10 — 交易提交

- 文件：`internal/executor/submit.go`
- 结构：`SubmitLoop` struct
- `NewSubmitLoop(privateKey *ecdsa.PrivateKey, chainID *big.Int, rpc *ethclient.Client) *SubmitLoop`
- 方法：`Start(ctx context.Context)`, `Submit(tx *CorrectionTask) error`
- 内部：一个 goroutine 从 chan 消费交易，串行发送
- nonce 管理：每次发交易前 eth_getTransactionCount
- gas：固定 2 Gwei
- 测试：mock ethclient，验证串行发送

### 2A.11 — 修正日志

- 在 submit 成功/失败后调用 `store.InsertCorrectionLog`
- 记录池子、修正前后价格、swap 量、txHash、成功/失败

### 2A.12 — 主循环整合

- 文件：`internal/keeper/keeper.go`
- `Keeper` struct：持有 config, store, chainClients, wsClient, binance, executor, submitLoop
- `Keeper.Run(ctx)` 启动：
  1. 初始化 WS 订阅
  2. 初始化事件扫描器
  3. 初始化 HTTP API（M6 部分）
  4. 主循环：WS blocks channel → 并行检查 5 池子偏差 → 快照写入 → 并行搜索最优量 → 串行提交交易
- 修改 `cmd/keeper/main.go`：创建 Keeper 实例并调用 Run

### 2A.13 — 错误处理

- RPC/Binance 调用：重试 3 次，每次 5s timeout，失败则 skip 本轮
- 连续 10 次失败 → log.Fatal crash 退出
- 启动时：RPC+SQLite+ETH 余额检查 → 失败 crash；WS+Binance → 警告+运行中重试

### 2A.14 — M5 集成测试

- 文件：`internal/chain/integration_test.go`
- 使用真实 Sepolia RPC（从环境变量 SEPOLIA_RPC_URL 读取）
- 测试 GetPoolPrice + QuoteSwap（V2/V3/V4），只读不花 gas
- 用 `//go:build integration` tag，`go test -tags=integration -race ./internal/chain/...`

### 2A.15 — 最终验证

```bash
cd keeper
go test -race ./...
go build ./...
go vet ./...
```

## 已有接口参考

```go
// internal/chain/interface.go
type PoolQuerier interface {
    GetPoolPrice(ctx context.Context, poolAddress common.Address) (*PoolPrice, error)
    QuoteSwap(ctx context.Context, poolAddress common.Address, tokenIn common.Address, amountIn *big.Int) (*SwapQuote, error)
}

type PoolTrader interface {
    ExecuteSwap(ctx context.Context, poolAddress common.Address, tokenIn common.Address, amountIn *big.Int, minAmountOut *big.Int) (*types.Transaction, error)
}

type ChainClient interface {
    PoolQuerier
    PoolTrader
    PoolVersion() PoolVersion
}

type PoolPrice struct {
    PoolAddress common.Address
    Version     PoolVersion
    Token0      common.Address
    Token1      common.Address
    Price0Per1  *big.Float
    Price1Per0  *big.Float
    BlockNumber uint64
}

type SwapQuote struct {
    AmountIn    *big.Int
    AmountOut   *big.Int
    TokenIn     common.Address
    TokenOut    common.Address
    PriceImpact *big.Float
}
```

```go
// internal/db/db.go 已有方法
func (s *Store) InsertSwapEvent(blockNumber uint64, txHash string, logIndex uint, poolAddress string, sender string, amount0In, amount1In, amount0Out, amount1Out string, timestamp time.Time) error
func (s *Store) InsertPriceSnapshot(poolAddress, poolVersion, pair string, chainPrice, binancePrice, deviation float64, blockNumber uint64, timestamp time.Time) error
func (s *Store) InsertCorrectionLog(poolAddress, poolVersion string, detectedPrice, targetPrice, deviation float64, action, amountIn, amountOut, txHash string, success bool, errorMsg string, timestamp time.Time) error
func (s *Store) GetLastScannedBlock() (uint64, error)
```

```go
// internal/config/config.go
type Config struct {
    SepoliaRPCURL  string
    SepoliaWSURL   string
    PrivateKey     string
    KeeperAddress  string
    SQLitePath     string
    APIPort        int
    BinanceAPIURL  string
    Tokens         TokenConfig
    UniswapV2      V2Config
    UniswapV3      V3Config
    UniswapV4      V4Config
}

type TokenConfig struct {
    BTCBeta  string
    ETHBeta  string
    USDTBeta string
}

type V2Config struct {
    Factory string
    Router  string
    Pools   map[string]string
}

type V3Config struct {
    Factory    string
    QuoterV2   string
    SwapRouter string
    Pools      map[string]string
}

type V4Config struct {
    PoolManager string
    Quoter      string
    Pools       map[string]string
}
```

## 风格要求

- 遵循 Go 项目现有风格（见 keeper/ 下已有代码）
- gofmt + goimports 强制
- 错误包装用 `fmt.Errorf("xxx: %w", err)`
- 接口在调用方定义，不在实现方
- 表驱动测试
- 运行 `go test -race ./...` 确保无竞态

## 验收标准

以下全部通过才算完成：

1. `go test -race ./internal/monitor/...` — M3 偏差计算、阈值判定、派生价格测试通过
2. `go test -race ./internal/executor/...` — M4 argmin 算法测试通过（含全亏场景、sqrtPriceLimitX96）
3. `go test -race ./internal/chain/...` — M5 集成测试通过（真实 RPC GetPoolPrice + QuoteSwap）
4. `go build ./...` + `go vet ./...` — 编译+静态分析无错误
5. Keeper 启动后能连上 Sepolia WS、收到 newHeads、打印偏差检查日志
