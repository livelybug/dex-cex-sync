# Simple DEX on Sepolia — 项目上下文

## 项目概述

在 Sepolia 测试网上构建一个简易 DEX 系统，涉及代币发行、多版本 Uniswap 池子创建、价格同步机器人（Keeper）、以及 Web UI。

## 术语表

### 代币（Token）

| 术语 | 定义 |
|---|---|
| **BTC-Beta** | Sepolia 上的测试代币，1 BTC-Beta = 1 BTC 等值。发行量 2100万，18 位小数。 |
| **USDT-Beta** | Sepolia 上的测试代币，1 USDT-Beta = 1 USDT 等值。发行量 10亿，18 位小数。 |
| **ETH-Beta** | Sepolia 上的测试代币，1 ETH-Beta = 1 ETH 等值。发行量 10亿，18 位小数。 |

### 价格与同步

| 术语 | 定义 |
|---|---|
| **锚定价格** | Uniswap 池子价格锚定 Binance 实时价格的机制。BTC-Beta/USDT-Beta 锚定 Binance BTC/USDT，ETH-Beta/USDT-Beta 锚定 Binance ETH/USDT。 |
| **派生价格** | ETH-Beta/BTC-Beta 的价格 = ETH/USDT ÷ BTC/USDT。由 Keeper 每区块计算并同步到链上。 |
| **价格同步机器人（Keeper）** | 链下 Go 程序，通过 WebSocket 监听新区块，检查链上价格，当偏离 Binance 超过 ±1% 时执行价格修正 swap。本项目不做套利盈利。 |
| **偏差阈值** | ±1%。价格偏离超过此阈值时 Keeper 才执行修正 swap，否则只检查不行动。 |
| **价格快照** | Keeper 每区块检查时，将 V3/V4 各池子的当前价格写入 `price_snapshots` 表（约每 12s 一个数据点），供前端折线图使用。 |

### 交易对与池子

| 术语 | 定义 |
|---|---|
| **V2 BTC-Beta/USDT-Beta** | 用户手动 swap 的池子。不由 Keeper 同步价格。 |
| **V3 BTC-Beta/USDT-Beta** | Keeper 同步 Binance 价格。Fee Tier 0.30%，流动性区间 ±20%。 |
| **V4 BTC-Beta/USDT-Beta** | Keeper 同步 Binance 价格。 |
| **V4 ETH-Beta/USDT-Beta** | Keeper 同步 Binance 价格。 |
| **V4 ETH-Beta/BTC-Beta** | Keeper 通过派生价格同步（ETH/USDT ÷ BTC/USDT）。流动性可小于 1000万 USDT 等值。 |

### 用户交互

| 术语 | 定义 |
|---|---|
| **普通 Swap** | 用户在 UI 上选择交易对、输入数量，执行 swap。大额 swap 可推动价格（替代原"闪电操控"概念）。 |

### LP 与流动性

| 术语 | 定义 |
|---|---|
| **LP 销毁** | 创建池子后，将 LP 凭证转入 0x000000000000000000000000000000000000dEaD 地址。V2 为 ERC20 transfer，V3/V4 为 ERC721 safeTransferFrom。 |
| **初始流动性** | 每个交易对至少 1000 万 USDT-Beta 等值（ETH-Beta/BTC-Beta 除外，可较少）。 |

### 数据与索引

| 术语 | 定义 |
|---|---|
| **事件索引** | Keeper 每区块扫描 V2 BTC-Beta/USDT-Beta 池子的 Swap 事件，写入 `swap_events` 表。用于 API 返回所有用户的交易历史。从 Keeper 启动时的当前区块开始，不做历史回溯。 |
| **全局交易数据** | API 返回 V2 池子上所有地址的交易历史和当前持仓（通过 RPC `balanceOf` 计算），非仅 Keeper 自身的交易。 |

## 已决事项

### 技术栈

- 链上合约：Solidity（ERC20 代币 + 池子创建 + LP 销毁）
- 部署脚本：Hardhat（部署脚本）+ Foundry（单元测试）
- 价格同步机器人：Go（go-ethereum + SQLite + HTTP API）
- 前端：React + ethers.js + MetaMask + Recharts（折线图）
- 部署：docker-compose

### 价格同步策略

- 每个区块检查，偏差超 ±1% 才执行修正 swap
- 同步范围：V3 BTC-Beta/USDT-Beta、V4 BTC-Beta/USDT-Beta、V4 ETH-Beta/USDT-Beta、V4 ETH-Beta/BTC-Beta
- ETH-Beta/BTC-Beta 通过派生价格（Binance ETH/USDT ÷ BTC/USDT）同步
- V2 不同步
- 允许跨区块执行（滞后 1-2 个区块可接受）
- RPC 调用 goroutine 并行化以减少延迟

### Keeper 修正算法（M4）

- 目标：选择能将价格修到 ±1% 以内且尽量贴近目标价的 swap 量（#34 起不再按亏损最小 argmin）
- 无候选落进 ±1% 时放弃本轮并报错，报错区分 quotes 全部失败与落在窗口外（#34）
- 使用 Uniswap Quoter 合约 `eth_call` 模拟不同 swap size 的预期结果
- candidate amounts 从 1e12 wei 起步 ×2 倍增，偏差符号翻转后在两档间二分细化（#34）
- `sqrtPriceLimitX96` 作为硬止损，防止 overshoot
- V2 使用 x*y=k 恒定乘积公式精确反算
- Binance REST API 轮询（每区块），不使用 WebSocket
- 修正操作必须修到 ±1% 以内

### Keeper 初始本金

- 部署时分配：800万 BTC-Beta + 4亿 ETH-Beta + 4亿 USDT-Beta
- Keeper 地址需额外 Sepolia ETH 做 Gas（手动从 faucet 获取，至少 1 ETH）
- Keeper 启动时检查 ETH 余额，不足时报错退出

### 人为干扰防御

- "防御" = Keeper 正常修正的自然结果，无需特殊攻击检测逻辑
- 单次大额干扰：1-2 个区块内修正
- 持续操控：持续拉回 Binance 价格
- 多池联合操控：各池独立修正，通过并行修正 + sqrtPriceLimitX96 保护

### 数据存储

- 仅普通用户需要持仓状态和交易历史
- Keeper 不需要自己的持仓/交易记录
- SQLite 三张表：
  - `swap_events`：V2 Swap 事件索引（sender, amounts, timestamp, txHash）
  - `correction_logs`：Keeper 修正操作记录（池子、修正前后价格、swap 量、txHash）
  - `price_snapshots`：每区块价格快照（pool, price, block, timestamp）
- API `/api/balances`：从 `swap_events` 取地址集，RPC `balanceOf` 算持仓
- SQLite 路径通过环境变量 `SQLITE_PATH` 配置，建议 docker volume 挂载持久化

### 前端数据获取

- 价格走势：从 Keeper API `/api/price-history?pair=...&pool=...` 读取（来自 `price_snapshots` 表）
- 用户持仓/交易历史：从 Keeper HTTP API 读取（SQLite `swap_events` + RPC `balanceOf`）
- Keeper 状态：从 Keeper HTTP API `/api/keeper-status` 读取
- 普通 swap 交易通过 ethers.js + MetaMask 直接链上执行

### 合约地址传递

- 部署脚本完成后自动输出 JSON 配置文件供 Keeper 和 UI 使用
- Keeper 通过 `config.json` 读取合约地址和环境参数
- UI 通过环境变量 `REACT_APP_KEEPER_API_URL` 访问 Keeper API

### V3 配置

- Fee Tier: 0.30% (3000)
- 流动性区间: 部署时实时读取 Binance 价格，计算 ±20% tick range
- 区间被挤出时：依赖 V4 兜底，V3 手动重新提供流动性

### V4 配置

- 不使用自定义 Hook
- 流动性范围详见"初始流动性"部分
- 默认可用，不做预先探测

### 容错与恢复

- RPC / Binance API 临时故障：重试 3 次（每次 5s timeout），失败则跳过本次检查，等下一区块
- 连续 10 次（~2 分钟）失败 → Keeper crash 退出
- Docker `restart: always` 自动重启
- Keeper 启动后不回溯历史区块，从当前区块开始增量扫描
- 不做区块链重组处理（Sepolia PoS 重组风险极低）

### Keeper 运行时

- WebSocket 订阅 `newHeads` 监听新区块（替代轮询）
- WebSocket 断线自动重连 + 重新订阅
- 修正并行执行（多个池子同时偏离时各自独立处理）
- 每个候选 swap amount 通过 `eth_call` 模拟（不消耗 Gas）

## 交付优先级

| 优先级 | 组件 | 预估时间 |
|---|---|---|
| P0 必须 | Solidity 部署脚本（代币+池子+LP销毁） | 2-3h |
| P0 必须 | Go 价格同步机器人（价格监控+修正执行+HTTP API+事件索引） | 5-6h |
| P0 必须 | Web UI 基本功能（连接钱包+查持仓+交易历史） | 2-3h |
| P0 必须 | 价格走势折线图（全部交易对） | 1h |
| P1 重要 | V2 普通 swap 交易功能 | 0.7h |
| P1 重要 | 同步机器人状态页面 | 0.5h |
| P2 优化 | UI 美化 | 1h |

### 其他已决事项

- 部署脚本：一键完成所有链上操作（代币→池子→流动性→LP销毁→配置输出）
- 代币精度：统一 18 位小数
- 代币合约 owner 权限保留（部署后不 renounce，测试网无所谓）
- 交付方式：docker-compose + 部署文档
- docker-compose：Keeper 容器 + UI 容器，Keeper API 端口 8080 暴露给宿主机
