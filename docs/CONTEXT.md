# Simple DEX on Sepolia — 项目上下文

## 项目概述

在 Sepolia 测试网上构建一个简易 DEX 系统，涉及代币发行、多版本 Uniswap 池子创建、价格同步套利机器人、以及 Web UI。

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
| **派生价格** | ETH-Beta/BTC-Beta 的价格 = ETH/USDT ÷ BTC/USDT，不直接锚定，通过间接套利自然维持。 |
| **价格同步机器人（Keeper）** | 链下 Go 程序，每个区块检查价格，当 Uniswap 价格偏离 Binance 超过 ±1% 时执行价格修正 swap。本项目不做套利盈利。 |
| **偏差阈值** | ±1%。价格偏离超过此阈值时 Keeper 才执行修正 swap，否则只检查不行动。 |

### 交易对与池子

| 术语 | 定义 |
|---|---|
| **V2 BTC-Beta/USDT-Beta** | 仅用于用户操控价格（闪电操控），不由价格同步机器人同步。 |
| **V3 BTC-Beta/USDT-Beta** | 价格同步机器人同步 Binance 价格。Fee Tier 0.30%，流动性区间 ±20%。 |
| **V4 BTC-Beta/USDT-Beta** | 价格同步机器人同步 Binance 价格。 |
| **V4 ETH-Beta/USDT-Beta** | 价格同步机器人同步 Binance 价格。 |
| **V4 ETH-Beta/BTC-Beta** | 派生价格，不由价格同步机器人单独处理，流动性可小于 1000万 USDT 等值。 |

### 用户交互

| 术语 | 定义 |
|---|---|
| **闪电操控** | 用户在 UI 上输入目标价格，程序计算所需 swap 数量并执行大额 swap，模拟人为价格干扰。 |
| **最低成本优化** | 前端帮用户计算最优 swap 路径和数量，minimize slippage 和 Gas。 |

### LP 与流动性

| 术语 | 定义 |
|---|---|
| **LP 销毁** | 创建池子后，将 LP 凭证转入 0x000000000000000000000000000000000000dEaD 地址。V2 为 ERC20 transfer，V3/V4 为 ERC721 safeTransferFrom。 |
| **初始流动性** | 每个交易对至少 1000 万 USDT-Beta 等值（ETH-Beta/BTC-Beta 除外，可较少）。 |

## 已决事项

### 技术栈

- 链上合约：Solidity（ERC20 代币 + 池子创建 + LP 销毁）
- 价格同步机器人：Go（内置 HTTP API，SQLite 存储）
- 前端：React + ethers.js + MetaMask
- 部署：docker-compose

- 价格同步策略

- 每个区块检查，偏差超 ±1% 才执行修正 swap
- 仅同步 V3 和 V4，V2 不同步
- ETH-Beta/BTC-Beta 通过间接机制自然维持

### 人为干扰防御

- 需防止单次大额 Swap、持续操控、多池联合操控
- 价格同步机器人逻辑通用，不针对特定攻击模式

### 数据存储

- 仅普通用户需要持仓状态和交易历史
- 套利机器人不需要持仓/交易记录
- 使用 SQLite

- 前端数据获取

- 价格走势：前端通过 ethers.js 直连链上读取 Swap 事件实时聚合
- 用户持仓/交易历史：从价格同步机器人 HTTP API 读取（SQLite）
- 价格同步机器人状态：从价格同步机器人 HTTP API 读取

- Binance 价格数据源

- Binance REST API 轮询（每区块检查时调用）
- 不使用 WebSocket

### V3 配置

- Fee Tier: 0.30% (3000)
- 流动性区间: Binance 当前价格 ±20%
- 区间被挤出时：依赖 V4 兜底，V3 手动重新提供流动性

## 交付优先级

| 优先级 | 组件 | 预估时间 |
|---|---|---|
| P0 必须 | Solidity 部署脚本（代币+池子+LP销毁） | 2-3h |
| P0 必须 | Go 价格同步机器人（价格监控+修正执行+HTTP API） | 3-4h |
| P0 必须 | Web UI 基本功能（连接钱包+查持仓+交易历史） | 2-3h |
| P0 必须 | 价格走势折线图 | 1h |
| P1 重要 | V2 闪电操控功能 | 1h |
| P1 重要 | 最低成本优化计算 | 1h |
| P1 重要 | 同步机器人状态页面 | 0.5h |
| P2 优化 | UI 美化 | 1h |

### 其他已决事项

- 部署脚本：一键完成所有链上操作（代币→池子→流动性→LP销毁）
- 价格同步机器人初始资金：部署时分配代币
- 代币精度：统一 18 位小数
- 交付方式：docker-compose + 部署文档

### V4 配置

- 不使用自定义 Hook
- 流动性范围详见"初始流动性"部分