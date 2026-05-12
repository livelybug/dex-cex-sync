# 实施计划：Simple Price Keeper on Sepolia

生成时间：2025-05-12

## 需求复述

构建三组件系统：
1. **Solidity 部署脚本**（M1+M2）— 一键部署代币+池子+LP销毁
2. **Go 价格同步机器人 Keeper**（M3+M4+M5+M6）— 监控偏差+修正执行+链上交互+HTTP API
3. **React Web UI**（M7+M8+M9+M10）— 钱包连接+价格展示+交易操作+用户数据

通过 docker-compose 一键部署所有服务。

## 依赖关系分析

```
M1 (代币合约) ──→ M2 (池子部署) ──→ 所有链上操作
                                      │
M5 (链上交互层) ←── M2 导出的合约地址
    │
    ├── M3 (价格监控引擎)
    ├── M4 (价格修正执行引擎)
    └── M6 (HTTP API)
    
M7 (钱包连接) ←── 可独立开发（mock 合约地址）
    │
    ├── M8 (价格展示) ←── 需合约地址
    ├── M9 (交易操作) ←── 需合约地址 + M5 Go 接口模式参考
    └── M10 (用户数据) ←── 依赖 M6 API
```

关键依赖链：M1 → M2 → M5 → M3 + M4。前端依赖链上合约地址，但可以用 mock 并行开发。

## Wave 详细规划

### Wave 0：项目初始化（~0.5h）

| 步骤 | 内容 | 模块 | 分支 |
|---|---|---|---|
| 0.1 | 初始化 git 仓库，添加 .gitignore | — | main |
| 0.2 | 创建 monorepo 目录结构 | — | main |
| 0.3 | 初始化 Hardhat + Foundry 项目（contracts/） | M1 | main |
| 0.4 | 初始化 Go module（keeper/） | M5 | main |
| 0.5 | 初始化 React 项目（ui/） | M7 | main |
| 0.6 | 创建 docker-compose.yml 骨架 | 部署 | main |
| 0.7 | 提交项目骨架到 main | — | main |

### Wave 1：链上基础设施（~2.5h）— 三线并行

**线程A：合约与部署**（分支 `contracts/feat/deploy-setup`）

| 步骤 | 内容 | 模块 | 预估 |
|---|---|---|---|
| 1A.1 | 编写 ERC20 代币合约（BTC-Beta, USDT-Beta, ETH-Beta），18位小数，含 mint/ownable | M1 | 0.5h |
| 1A.1b | 编写 Foundry 单元测试（代币 mint/transfer/approve/burn） | M1 | 0.3h |
| 1A.2 | 编写 Hardhat 部署脚本：部署三个代币 | M2 | 0.3h |
| 1A.3 | 编写 V2 池子创建+添加流动性脚本 | M2 | 0.3h |
| 1A.4 | 编写 V3 池子创建+添加流动性脚本（Fee Tier 3000, ±20% tick range） | M2 | 0.4h |
| 1A.5 | 编写 V4 池子创建+添加流动性脚本 | M2 | 0.5h |
| 1A.6 | 编写 LP 销毁脚本（V2 transfer, V3/V4 safeTransferFrom 到 dead 地址） | M2 | 0.2h |
| 1A.7 | 编写代币分配脚本（给 Keeper 初始本金 + 给测试方分配代币） | M2 | 0.1h |
| 1A.8 | Sepolia 上测试部署完整流程 | 测试 | 0.2h |

**线程B：Keeper 骨架**（分支 `keeper/feat/core`）

| 步骤 | 内容 | 模块 | 预估 |
|---|---|---|---|
| 1B.1 | Go 项目骨架：cmd/keeper/main.go 入口 | 架构 | 0.2h |
| 1B.2 | M5 链上交互层：定义接口（GetPoolPrice, ExecuteSwap） | M5 | 0.3h |
| 1B.3 | M5 链上交互层：V2 实现（getReserves + swap） | M5 | 0.5h |
| 1B.4 | M5 链上交互层：V3 实现（slot0 + exactInputSingle） | M5 | 0.5h |

**线程C：前端骨架**（分支 `ui/feat/base`）

| 步骤 | 内容 | 模块 | 预估 |
|---|---|---|---|
| 1C.1 | React 项目初始化 + ethers.js + MetaMask 配置 | M7 | 0.3h |
| 1C.2 | M7 钱包连接组件：连接 Sepolia 网络 | M7 | 0.4h |
| 1C.3 | 合约 ABI 和地址配置文件（mock 地址） | 基础 | 0.2h |

**Wave 1 里程碑**：代币部署成功 + 池子创建成功 + LP 销毁成功 + Keeper 骨架运行 + 前端可连接 MetaMask

### Wave 2：核心逻辑（~4h）— 三线并行

**线程A：Keeper 核心引擎**（分支 `keeper/feat/core`）

| 步骤 | 内容 | 模块 | 预估 |
|---|---|---|---|
| 2A.1 | M5 V4 实现（getState + swap） | M5 | 0.5h |
| 2A.2 | M3 Binance REST API 价格获取模块 | M3 | 0.3h |
| 2A.3 | M3 偏差计算 + 阈值判定（±1%） | M3 | 0.3h |
| 2A.4 | M4 价格修正执行引擎：swap 方向+数量计算 | M4 | 0.5h |
| 2A.5 | M4 交易构建+发送：nonce 管理 + Gas 估计 | M4 | 0.4h |
| 2A.6 | 主循环整合：区块监听 → M3 检查 → M4 执行 | M3+M4+M5 | 0.4h |
| 2A.7 | M3 单元测试（偏差计算、阈值判定、边界） | 测试 | 0.3h |
| 2A.8 | M4 单元测试（swap 方向、数量计算、精度） | 测试 | 0.3h |
| 2A.9 | M5 单元测试（mock V2/V3/V4 价格读取） | 测试 | 0.3h |

**线程B：前端核心页面**（分支 `ui/feat/base`）

| 步骤 | 内容 | 模块 | 预估 |
|---|---|---|---|
| 2B.1 | M8 价格走势折线图（从链上 Swap 事件聚合） | M8 | 1h |
| 2B.2 | M8 V2 价格走势图 | M8 | 0.5h |
| 2B.3 | M10 持仓状态页面（从 Keeper API 读取） | M10 | 0.5h |
| 2B.4 | M10 交易历史页面 | M10 | 0.5h |

**线程C：Keeper HTTP API**（分支 `keeper/feat/core`，与线程A同分支）

| 步骤 | 内容 | 模块 | 预估 |
|---|---|---|---|
| 2C.1 | M6 SQLite 数据库 schema + 初始化 | M6 | 0.3h |
| 2C.2 | M6 REST API：GET /api/balances（持仓状态） | M6 | 0.3h |
| 2C.3 | M6 REST API：GET /api/transactions（交易历史） | M6 | 0.3h |
| 2C.4 | M6 REST API：GET /api/keeper-status（Keeper 状态） | M6 | 0.3h |
| 2C.5 | M6 API 集成测试（curl 验证） | 测试 | 0.3h |

**Wave 2 里程碑**：Keeper 完整运行（监控+修正+API）+ 前端展示价格走势和用户数据

### Wave 3：P1 功能（~2h）— 三线并行

**线程A：前端交易功能**（分支 `ui/feat/swap-ops`）

| 步骤 | 内容 | 模块 | 预估 |
|---|---|---|---|
| 3A.1 | M9 V2 正常 swap 交易组件 | M9 | 0.5h |
| 3A.2 | M9 闪电操控：输入目标价格 → 计算 swap 数量 → 执行 | M9 | 0.5h |
| 3A.3 | M9 最低成本优化：计算最优路径和数量 | M9 | 0.5h |

**线程B：Keeper 状态页面**（分支 `ui/feat/keeper-status`）

| 步骤 | 内容 | 模块 | 预估 |
|---|---|---|---|
| 3B.1 | M10 Keeper 状态页面（在线/离线、最近修正、当前偏差） | M10 | 0.5h |

**线程C：Keeper 集成测试**（分支 `keeper/feat/core`）

| 步骤 | 内容 | 模块 | 预估 |
|---|---|---|---|
| 3C.1 | M3+M4+M5 集成测试：启动 Keeper，手动干扰价格，验证自动修正 | 测试 | 0.5h |
| 3C.2 | M6 集成测试：启动 Keeper 后 curl 验证 API | 测试 | 0.3h |
| 3C.3 | 修复集成测试中发现的问题 | 修复 | 0.5h |

**Wave 3 里程碑**：前端闪电操控可用 + Keeper 状态页面可用 + 端到端集成测试通过

### Wave 4：部署与收尾（~1h）

| 步骤 | 内容 | 分支 |
|---|---|---|
| 4.1 | 合并所有分支到 main | main |
| 4.2 | docker-compose 完善：Keeper 容器 + UI 容器 + 配置 | main |
| 4.3 | M2 集成测试：Sepolia 完整部署流程验证 | main |
| 4.4 | 部署文档（README.md：环境要求、一键部署、配置说明） | main |
| 4.5 | P2 UI 美化（如时间允许） | main |

**Wave 4 里程碑**：docker-compose 一键启动 + 完整部署文档 + 代码交付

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
│   │   ├── monitor/    # M3 价格监控引擎
│   │   ├── executor/   # M4 价格修正执行引擎
│   │   ├── chain/      # M5 链上交互层
│   │   ├── api/        # M6 HTTP API
│   │   ├── binance/    # Binance 价格获取
│   │   └── db/         # SQLite 存储
│   └── go.mod
├── ui/                 # React 前端
│   ├── src/
│   │   ├── components/ # React 组件
│   │   ├── hooks/      # 自定义 hooks
│   │   ├── api/        # API 调用
│   │   └── App.tsx
│   └── package.json
├── deploy/             # 部署配置
│   └── docker-compose.yml
├── scripts/            # 集成测试脚本
├── PRD.md
├── CONTEXT.md
├── PLAN.md
└── README.md
```

### Git Worktree 分支

| 分支 | 用途 | Wave |
|---|---|---|
| `main` | 项目骨架、最终合并 | Wave 0, 4 |
| `contracts/feat/deploy-setup` | M1 代币合约 + M2 池子部署 | Wave 1 |
| `keeper/feat/core` | M3+M4+M5 守护进程核心 + M6 API | Wave 1-3 |
| `ui/feat/base` | M7 钱包连接 + M8 价格展示 + M10 用户数据 | Wave 1-3 |
| `ui/feat/swap-ops` | M9 交易操作（闪电操控+成本优化） | Wave 3 |
| `ui/feat/keeper-status` | M10 Keeper 状态页面 | Wave 3 |

### 分支合并策略

- 每个 Wave 完成后，对应分支合并回 main
- Wave 1 完成后：`contracts/feat/deploy-setup` → main
- Wave 2 完成后：`keeper/feat/core` + `ui/feat/base` → main
- Wave 3 完成后：`ui/feat/swap-ops` + `ui/feat/keeper-status` + keeper 集成测试 → main
- Wave 4：在 main 分支上完成

## 技术栈

| 组件 | 技术栈 |
|---|---|
| 链上合约 | Solidity + Hardhat（部署脚本）+ Foundry（单元测试） |
| 价格同步机器人 | Go（go-ethereum + SQLite + HTTP API） |
| 前端 | React + ethers.js + MetaMask |
| 部署 | docker-compose |

## 风险评估

| 风险 | 等级 | 缓解措施 |
|---|---|---|
| Uniswap V4 Sepolia 合约地址不稳定 | 高 | Wave 1 先验证 V4 合约可用性；备选：仅在 V3+V2 上交付 |
| V3 流动性区间被挤出 | 中 | 依赖 V4 兜底；手动重提供脚本作为备选 |
| 1天时间限制 | 高 | Wave 1-2 为 P0 必须，Wave 3 为 P1，Wave 4 为 P2 |
| Sepolia 测试 ETH 不足 | 中 | 提前准备多个 faucet |
| Go-ethereum 与 V4 合约交互复杂度 | 中 | M5 接口先定义，V4 实现渐进式开发 |

## 时间估算总结

| Wave | 内容 | 预估时间 | 优先级 |
|---|---|---|---|
| Wave 0 | 项目初始化 | 0.5h | P0 |
| Wave 1 | 链上基础设施（三线并行） | 2.5h | P0 |
| Wave 2 | 核心逻辑（三线并行） | 4h | P0 |
| Wave 3 | P1 功能（三线并行） | 2h | P1 |
| Wave 4 | 部署收尾 | 1h | P2 |
| **总计** | | **~10.3h** | |

## 并行度可视化

```
时间 ──→

Wave 0 (0.5h): main 分支项目骨架
     │
Wave 1 (2.5h): ┌─ contracts/feat/deploy-setup (M1+M2: 代币+池子+LP销毁)
               ├─ keeper/feat/core 线程B (M5: 链上交互V2/V3)
               └─ ui/feat/base 线程C (M7: MetaMask连接)
     │
Wave 2 (4h):   ┌─ keeper/feat/core 线程A (M3+M4+M5+M6: 监控+执行+V4+API)
               ├─ ui/feat/base 线程B (M8+M10: 价格图+用户数据)
               └─ keeper/feat/core 线程C (M6: API端点)
     │
Wave 3 (2h):   ┌─ ui/feat/swap-ops (M9: 闪电操控+成本优化)
               ├─ ui/feat/keeper-status (M10: 状态页面)
               └─ keeper 集成测试 (M3+M4+M5+M6)
     │
Wave 4 (1h):   main 分支合并 + docker-compose + 文档
```

最大并行度：Wave 1 和 Wave 2 期间 3 条开发线同时进行。