# CLAUDE.md

## 项目概述

在 Sepolia 测试网上构建简易 DEX 系统：一键部署 ERC20 代币 + Uniswap V2/V3/V4 池子 + Go 价格同步机器人（Keeper）+ React Web UI。Keeper 监控链上价格与 Binance 参考价格偏差，超 ±1% 自动执行修正 swap。

## 仓库结构

```
dex-cex-sync/
├── contracts/          # Hardhat 部署脚本 + Solidity 合约 + Foundry 单元测试
├── keeper/             # Go 价格同步机器人（go-ethereum + SQLite + HTTP API）
├── ui/                 # React 前端（ethers.js + MetaMask + Recharts）
├── deploy/             # docker-compose.yml + contracts.json（部署输出）
├── scripts/            # 集成测试脚本
└── docs/               # PRD.md, PLAN.md, CONTEXT.md, UI-DESIGN.md
```

## 技术栈

| 组件 | 技术 |
|------|------|
| 合约 | Solidity + Hardhat（部署）+ Foundry（测试） |
| Keeper | Go（go-ethereum, modernc.org/sqlite（纯 Go，免 CGO）, net/http） |
| 前端 | React + ethers.js + MetaMask + Recharts |
| 部署 | docker-compose |

## 开发工作流 — Git Worktree 策略

项目使用 `git worktree` 并行开发。四个功能分支：

| 分支 | 用途 |
|------|------|
| `main` | 项目骨架、最终合并 |
| `contracts/feat/deploy-setup` | M1 代币合约 + M2 池子部署 + 配置输出 |
| `keeper/feat/core` | M3+M4+M5 守护核心 + M6 API + 事件索引 |
| `ui/feat/base` | M7 钱包连接 + M8 价格展示 + M10 用户数据 |
| `ui/feat/swap` | M9 普通 swap 交易 |

创建 worktree 的命令示例：
```bash
git worktree add ../contracts contracts/feat/deploy-setup
git worktree add ../keeper keeper/feat/core
git worktree add ../ui ui/feat/base
```

并行度：Wave 1-2 期间 3 条开发线同时进行，Wave 3 双线并行。

## 开发命令

Install skills in skills-lock.json
```bash
npx skills experimental_install
```

### contracts/
```bash
cd contracts
npx hardhat compile              # 编译合约
npx hardhat run scripts/deploy.ts --network sepolia  # 部署
forge test                       # 运行 Foundry 单元测试
```

### keeper/
```bash
cd keeper
go build ./...                   # 编译
go test ./...                    # 运行测试
go run ./cmd/keeper              # 启动 Keeper
```

### ui/
```bash
cd ui
npm install                      # 安装依赖
npm run dev                      # 开发服务器
npm run build                    # 生产构建
```

### 部署
```bash
docker-compose -f deploy/docker-compose.yml up -d
```

## Keeper 架构

```
WebSocket newHeads → M3 价格监控 → M4 修正执行 → M5 链上交互
                        ↓              ↓
                   price_snapshots  correction_logs
                        ↓
                   M6 HTTP API (:8080) ← 前端调用
                   M6 事件索引 ← V2 Swap 事件 → swap_events
```

关键参数：Binance REST 按需轮询（仅在有池到期检查的区块拉取；间隔为 `deploy/config.json` 的 `check_interval_blocks` 区块数，默认 2，可按池用 `check_interval_overrides` 覆盖，见 #53），重试 3 次/连续 10 次失败 crash，修正搜索为 1e12 wei 起步倍增找偏差符号交叉 + 二分细化（#34），sqrtPriceLimitX96 硬止损；V2 事件补扫（跳过的区块到期时范围补扫，单次上限 500 块）。

## API 端点（M6）

| 端点 | 用途 |
|------|------|
| `GET /api/balances` | 用户持仓（swap_events 地址集 → RPC balanceOf） |
| `GET /api/transactions?address=` | V2 交易历史 |
| `GET /api/keeper-status` | Keeper 运行状态 + 各池子偏差 |
| `GET /api/price-history?pair=&pool=` | 价格快照数据（供折线图） |

## 模块依赖链

```
M1 (代币合约) → M2 (池子部署) → 输出 contracts.json
                                      ↓
                               M5 (链上交互层)
                                ↓          ↓
                         M3 (监控)    M4 (修正)
                                       ↓
                               M6 (API + 事件索引)

M7 (钱包连接) → M8 (价格展示) → 依赖 M6
              → M10 (用户数据) → 依赖 M6
              → M9 (swap) → 依赖合约地址
```

## 交付优先级

| 优先级 | 组件 |
|--------|------|
| P0 | 合约部署脚本、Go Keeper、Web UI 基本功能、价格走势图 |
| P1 | V2 swap 功能、Keeper 状态页面 |
| P2 | UI 美化 |
