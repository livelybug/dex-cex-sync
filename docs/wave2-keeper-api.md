# Wave 2 实施提示词：keeper-api

分支：`wave2/keeper-api`
模块：M6 HTTP API

---

## 项目背景

在 Sepolia 测试网上构建简易 DEX 系统。Wave 0 和 Wave 1 已完成。你的任务是给 Keeper 添加 HTTP API 端点。

## 你的分支

```bash
git checkout wave2/keeper-api
```

## 当前代码状态

keeper/ 目录已有：

- `internal/db/db.go` — SQLite 3 表 + 写入方法（InsertSwapEvent/InsertPriceSnapshot/InsertCorrectionLog/GetLastScannedBlock）
- `internal/config/config.go` — 配置（APIPort: 8080）
- `internal/chain/interface.go` — PoolQuerier 接口
- `cmd/keeper/main.go` — 入口

你需要新增/修改：

- `internal/db/queries.go` + `_test.go` — db 查询方法
- `internal/api/api.go` + `_test.go` — HTTP API handler
- 修改 `cmd/keeper/main.go` — 启动 HTTP server

## 工作方式：TDD（db 查询）+ 验证（API 端点）

db 查询方法用 TDD（写测试→实现→通过）。API handler 用 httptest 测试。

## 设计决策（已确认）

| 决策 | 选择 |
|---|---|
| balances 地址来源 | 仅 swap_events 中的地址 |
| balanceOf 调用 | errgroup 并行，10 并发 |
| 前端数据更新 | 每 15s 轮询增量，默认 1 小时，`?hours=N` 扩展 |
| 价格快照 | 不清理，SQLite 处理百万行无压力 |

## 详细步骤

### 2C.1 — db 查询：price-history

- 文件：`internal/db/queries.go`
- 函数：`QueryPriceHistory(poolAddress, pair string, hours int) ([]PriceSnapshotRow, error)`
- 返回结构体：

```go
type PriceSnapshotRow struct {
    ID           int64
    PoolAddress  string
    PoolVersion  string
    Pair         string
    ChainPrice   float64
    BinancePrice float64
    Deviation    float64
    BlockNumber  uint64
    Timestamp    time.Time
}
```

- hours=0 时默认 1 小时；SQL: `WHERE timestamp >= datetime('now', ?||' hours') ORDER BY timestamp ASC`
- 过滤：poolAddress 非空时加 `AND pool_address = ?`；pair 非空时加 `AND pair = ?`
- 测试：用内存 SQLite（`:memory:`），插入测试数据 → 查询验证

### 2C.2 — db 查询：swap-events

- 文件：`internal/db/queries.go`
- 函数：`QuerySwapEvents(address string) ([]SwapEventRow, error)`
- 返回结构体：

```go
type SwapEventRow struct {
    ID          int64
    BlockNumber uint64
    TxHash      string
    LogIndex    uint
    PoolAddress string
    Sender      string
    Amount0In   string
    Amount1In   string
    Amount0Out  string
    Amount1Out  string
    Timestamp   time.Time
}
```

- address 为空时返回全部；非空时 `WHERE sender = ?`
- 排序：`ORDER BY block_number DESC, log_index DESC`
- 测试：插入测试数据 → 按 address 过滤验证

### 2C.3 — API: GET /api/price-history

- 文件：`internal/api/api.go`
- 路由：`GET /api/price-history?pair=BTC-USDT&pool=v3&hours=1`
- 参数：pair（必需）、pool（可选）、hours（默认 1）
- 返回：

```json
[
  {
    "pool_address": "0x...",
    "pool_version": "v3",
    "pair": "BTC-USDT",
    "chain_price": 61000.5,
    "binance_price": 61250.0,
    "deviation": -0.00408,
    "block_number": 12345,
    "timestamp": "2025-05-12T10:00:00Z"
  }
]
```

- 测试：httptest.NewRecorder + 请求验证

### 2C.4 — API: GET /api/transactions

- 路由：`GET /api/transactions?address=0x...`
- 参数：address（可选，过滤特定地址）
- 返回：

```json
[
  {
    "block_number": 12345,
    "tx_hash": "0x...",
    "log_index": 0,
    "pool_address": "0x...",
    "sender": "0x...",
    "amount0_in": "1000000000000000000",
    "amount1_in": "0",
    "amount0_out": "0",
    "amount1_out": "61000000000000000000000",
    "timestamp": "2025-05-12T10:00:00Z"
  }
]
```

### 2C.5 — API: GET /api/balances

- 路由：`GET /api/balances`
- 逻辑：
  1. 从 swap_events 查询所有不重复的 sender 地址
  2. 对每个地址 × 每个代币（BTC-Beta/ETH-Beta/USDT-Beta），调用 RPC `balanceOf`
  3. 并发控制：errgroup 设 10 并发
  4. 返回：

```json
[
  {
    "address": "0x...",
    "balances": {
      "btc_beta": "1500000000000000000",
      "eth_beta": "0",
      "usdt_beta": "5000000000000000000"
    }
  }
]
```

- 需要 ethclient.Client 和代币合约地址（从 config 读取）
- balanceOf 调用：ERC20 `balanceOf(address)` ABI 编码，eth_call 读取

### 2C.6 — API: GET /api/keeper-status

- 路由：`GET /api/keeper-status`
- 返回：

```json
{
  "status": "online",
  "last_checked_block": 12345,
  "pools": [
    {
      "pair": "BTC-USDT",
      "pool_version": "v3",
      "deviation": -0.0041,
      "last_correction": "2025-05-12T10:00:00Z"
    }
  ]
}
```

- 偏差数据从 price_snapshots 最新一行读取
- last_correction 从 correction_logs 最新成功记录读取

### 2C.7 — 验证

- 修改 main.go：启动 HTTP server（`http.ListenAndServe`）
- curl 测试所有端点返回 200 + 正确 JSON

## 已有接口参考

```go
// internal/db/db.go
type Store struct { db *sql.DB }
func NewStore(path string) (*Store, error)
func (s *Store) Close() error
func (s *Store) DB() *sql.DB  // 暴露底层 *sql.DB 供查询使用
func (s *Store) InsertPriceSnapshot(poolAddress, poolVersion, pair string, chainPrice, binancePrice, deviation float64, blockNumber uint64, timestamp time.Time) error
func (s *Store) InsertSwapEvent(blockNumber uint64, txHash string, logIndex uint, poolAddress string, sender string, amount0In, amount1In, amount0Out, amount1Out string, timestamp time.Time) error
func (s *Store) GetLastScannedBlock() (uint64, error)

// internal/config/config.go
type Config struct {
    APIPort       int    // 8080
    Tokens        TokenConfig
    UniswapV2     V2Config
    UniswapV3     V3Config
    UniswapV4     V4Config
    // ...
}

type TokenConfig struct {
    BTCBeta  string
    ETHBeta  string
    USDTBeta string
}
```

## 风格要求

- 遵循 Go 项目现有风格
- 使用标准库 `net/http`，不引入第三方路由库
- 错误包装用 `fmt.Errorf("xxx: %w", err)`
- 测试用内存 SQLite（`:memory:`）
- API handler 测试用 `httptest.NewRecorder` 或 `httptest.NewServer`
- JSON 响应设置 `Content-Type: application/json`

## 验收标准

以下全部通过才算完成：

1. 4 个端点各返回正确 JSON 格式：`/api/balances`、`/api/transactions`、`/api/keeper-status`、`/api/price-history`
2. `/api/price-history?pair=BTC-USDT&pool=v3` 返回按时间排序的数据点
3. `/api/keeper-status` 返回各池子当前偏差
4. Keeper 运行中 curl 各端点均返回 200
