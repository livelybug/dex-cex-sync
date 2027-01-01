# PRD: Simple DEX on Sepolia

## Problem Statement

用户需要在 Sepolia 测试网上构建一个简易 DEX 系统，包括：发行测试代币、在 Uniswap V2/V3/V4 上创建交易对、实现锚定 Binance 实时价格的价格同步机器人（Keeper）、以及提供 Web UI 供用户查看价格走势和操作交易。核心需求是验证价格同步机器人能在人为干扰下将 Uniswap 价格修正到 Binance 价格。

## Solution

构建三组件系统：
1. **Solidity 部署脚本** — 一键发行代币、创建池子、添加流动性、销毁 LP
2. **Go 价格同步机器人（Keeper）** — 监控 Binance 价格与链上价格偏差，超过±1%时自动执行价格修正 swap；内置 HTTP API + SQLite 提供数据服务
3. **React Web UI** — MetaMask 连接、价格走势折线图、V2 闪电操控、用户持仓/交易历史

通过 docker-compose 一键部署所有服务。

## User Stories

### 代币与池子

1. 作为部署者，我想要一键部署三个 ERC20 代币（BTC-Beta、USDT-Beta、ETH-Beta），这样我可以快速启动整个系统
2. 作为部署者，我想要在 Uniswap V2 上创建 BTC-Beta/USDT-Beta 交易对，这样用户可以在上面操作
3. 作为部署者，我想要在 Uniswap V3 上创建 BTC-Beta/USDT-Beta 交易对（Fee Tier 0.30%，流动性区间±20%），这样价格同步机器人可以同步 Binance 价格
4. 作为部署者，我想要在 Uniswap V4 上创建 BTC-Beta/USDT-Beta、ETH-Beta/USDT-Beta、ETH-Beta/BTC-Beta 三个交易对，这样价格同步机器人可以同步价格
5. 作为部署者，我想要每个池子创建后自动销毁 LP 凭证（转入 0x...dEaD 地址），这样流动性不可撤回
6. 作为部署者，我想要每个交易对至少有 1000 万 USDT-Beta 等值的初始流动性（ETH-Beta/BTC-Beta 可较少），这样池子有足够深度

### 价格同步（同步机器人 / Keeper）

7. 作为系统运维者，我想要价格同步机器人每 N 个 Sepolia 区块（约12秒/区块，N 可配置，默认 2）检查一次 V3 BTC-Beta/USDT-Beta 池子价格与 Binance BTC/USDT 价格的偏差
8. 作为系统运维者，我想要价格同步机器人每 N 区块（可配置，默认 2）检查一次 V4 BTC-Beta/USDT-Beta 池子价格与 Binance BTC/USDT 价格的偏差
9. 作为系统运维者，我想要价格同步机器人每 N 区块（可配置，默认 2）检查一次 V4 ETH-Beta/USDT-Beta 池子价格与 Binance ETH/USDT 价格的偏差
10. 作为系统运维者，我想要当偏差超过±1%时价格同步机器人自动执行价格修正 swap，否则只检查不行动
11. 作为系统运维者，我想要 ETH-Beta/BTC-Beta 的价格通过间接机制自然维持（ETH/USDT ÷ BTC/USDT），不需要单独的策略
12. 作为系统运维者，我想要价格同步机器人通过 Binance WebSocket Streams（miniTicker 实时流）获取价格，避免 REST 限流/封禁
13. 作为系统运维者，我想要价格同步机器人在部署时获得初始代币作为修正操作的本金

### 人为干扰防御

14. 作为测试者，我想要系统能防御单次大额 swap 干扰，价格偏离后同步机器人在1-2个区块内修正
15. 作为测试者，我想要系统能防御持续操控，同步机器人持续将价格拉回 Binance 价格
16. 作为测试者，我想要系统能防御多池联合操控（同时在 V2/V3/V4 上操作），V3 和 V4 的修正仍然有效

### Web UI

17. 作为用户，我想要通过 MetaMask 连接 Sepolia 网络，这样我可以与 DApp 交互
18. 作为用户，我想要看到 V3 和 V4 上 BTC-Beta/USDT-Beta、ETH-Beta/USDT-Beta、ETH-Beta/BTC-Beta 交易对的价格走势折线图
19. 作为用户，我想要在 V2 上对 BTC-Beta/USDT-Beta 执行正常 swap 交易
20. 作为用户，我想要在 V2 上执行"闪电操控"——输入目标价格，程序自动计算所需 swap 数量并执行大额 swap
21. 作为用户，我想要在执行闪电操控时获得最低成本优化建议（最优路径和数量，minimize slippage 和 Gas）
22. 作为用户，我想要查看我的持仓状态（各代币余额）
23. 作为用户，我想要查看我的交易历史
24. 作为系统运维者，我想要在 Web UI 上查看价格同步机器人的运行状态（在线/离线、最近修正记录、当前偏差）
25. 作为用户，我想要看到 V2 上 BTC-Beta/USDT-Beta 交易对的价格走势

### 部署与交付

26. 作为部署者，我想要通过 docker-compose 一键启动所有服务（价格同步机器人、Web UI）
27. 作为部署者，我想要 Solidity 部署脚本按顺序完成所有链上操作（代币→池子→流动性→LP销毁），不需要手动干预
28. 作为部署者，我想要给测试方地址发送指定数量的代币（BTC-Beta 1000万，ETH-Beta 5亿，USDT-Beta 5亿），这样测试方可以干扰价格

## Implementation Decisions

### 架构决策

- **V4 不使用自定义 Hook**：V4 池子使用默认行为，价格同步完全由链下 Keeper 处理，不需要链上 Hook
- **V2 不同步 Binance 价格**：V2 的 BTC-Beta/USDT-Beta 池子仅作为用户操控价格的测试界面，Keeper 只管 V3 和 V4
- **V3 流动性区间被挤出时**：依赖 V4 兜底，V3 需要手动重新提供流动性
- **ETH-Beta/BTC-Beta 不单独同步**：通过间接机制自然维持，价格 = ETH/USDT ÷ BTC/USDT
- **V3 Fee Tier = 0.30%（3000）**：标准费率，适合 BTC/USDT 等中等波动对
- **术语更正**：本项目不做套利。价格同步机器人（Keeper）的目的是将链上价格修正到 Binance 参考价格，不是为了跨交易所套利盈利

### 模块划分

**M1. 代币合约模块**
- 三个 ERC20 代币：BTC-Beta（2100万）、USDT-Beta（10亿）、ETH-Beta（10亿）
- 统一 18 位小数
- 含 mint 功能供部署后分配

**M2. 池子部署模块**
- 一键脚本，按顺序：
  1. 部署三个 ERC20 代币
  2. V2: createPair → addLiquidity → transfer LP to 0x...dEaD
  3. V3: createAndInitializePoolIfNecessary → mint(±20% tick range) → safeTransferFrom LP to 0x...dEaD
  4. V4: initialize pool → modifyLiquidity → safeTransferFrom Position NFT to 0x...dEaD
  5. 分配代币给 Keeper 和测试方

**M3. 价格监控引擎**（深模块）
- 输入：Binance WebSocket miniTicker 实时价格（内存缓存） + Uniswap 链上价格
- 输出：偏差判定（是否超±1%阈值）
- 每 N 区块检查一次（可配置，默认 2）
- 职责：仅判断是否需要行动，不执行交易

**M4. 价格修正执行引擎**（深模块）
- 输入：价格监控引擎的偏差信号
- 输出：执行价格修正 swap 交易
- 计算最优 swap 方向和数量
- 处理 nonce 管理、Gas 估计、交易提交

**M5. 链上交互层**（深模块）
- 统一抽象 V2/V3/V4 三套合约交互
- 接口：GetPoolPrice(version, pool)、ExecuteSwap(version, pool, params)
- V2: getReserves → swap
- V3: slot0 → exactInputSingle
- V4: getState → swap

**M6. HTTP API 服务**
- REST API 供前端调用
- 端点：持仓状态、交易历史、Keeper 状态
- 数据存储：SQLite
- 嵌入在 Keeper 进程中

**M7. 前端钱包连接**
- React + ethers.js + MetaMask
- 连接 Sepolia 网络
- 获取用户地址和余额

**M8. 价格展示组件**
- 从链上 Swap 事件实时聚合价格数据
- 渲染折线图（非蜡烛图）
- 覆盖 V2/V3/V4 所有交易对

**M9. 交易操作组件**
- 正常 swap 交易
- 闪电操控：输入目标价格 → 计算所需 swap 数量 → 执行
- 最低成本优化：计算最优路径和数量

**M10. 用户数据组件**
- 持仓状态（从 API 读取）
- 交易历史（从 API 读取）
- 价格同步机器人状态页面

### 数据流决策

- **价格走势**：前端通过 ethers.js 直连链上读取 Swap 事件实时聚合
- **用户持仓/交易历史**：从 Keeper HTTP API 读取（SQLite 后端）
- **Keeper 状态**：从 Keeper HTTP API 读取
- **Binance 价格**：Keeper 通过单条 Binance WebSocket miniTicker 流实时推送并缓存于内存（无稳定态 REST 价格调用）

### LP 销毁决策

- 所有版本的 LP 凭证均转入 `0x000000000000000000000000000000000000dEaD`
- V2: ERC20 `transfer`
- V3: ERC721 `safeTransferFrom`
- V4: ERC721 `safeTransferFrom`
- 提供每笔销毁交易的 Txid 作为交付物

### 代币分配决策

- 部署者自行分配代币数量，确保每个池子至少 1000 万 USDT-Beta 等值
- ETH-Beta/BTC-Beta 池子可少于 1000 万等值
- Keeper 在部署时获得初始本金

## Testing Decisions

### 测试策略

- **好测试的标准**：只测试外部行为（输入→输出），不测试内部实现细节
- **优先测试核心逻辑模块**：M3（价格监控引擎）、M4（价格修正执行引擎）、M5（链上交互层）
- **集成测试**：M3、M4、M5、M6 需要简单脚本进行端到端集成测试

### 具体测试计划

**M3 价格监控引擎**：
- 测试偏差计算：给定 Binance 价格和链上价格，验证偏差百分比是否正确
- 测试阈值判定：偏差在±1%内不触发、偏差超出阈值触发
- 测试边界：恰好±1%的情况

**M4 价格修正执行引擎**：
- 测试 swap 方向计算：价格偏高时卖出 token0，价格偏低时卖出 token1
- 测试 swap 数量计算：验证大额偏差和小额偏差的不同处理
- 测试 round 影响和精度问题

**M5 链上交互层**：
- 测试价格读取：mock 合约调用，验证 V2/V3/V4 价格解析
- 测试 swap 执行：mock 交易构建，验证参数正确性

**M6 HTTP API 服务**：
- 测试各端点返回正确数据格式
- 测试持仓状态查询、交易历史查询、Keeper 状态查询

**集成测试（简单脚本）**：
- M3 集成：启动 Keeper，手动干扰 V3 池子价格，验证监控引擎正确检测偏差并触发修正
- M4 集成：验证修正 swap 在 Sepolia 上成功执行并修正价格到±1%以内
- M5 集成：验证 V2/V3/V4 价格读取和 swap 执行端到端正确
- M6 集成：启动 Keeper 后，通过 curl 验证 API 端点返回预期数据

**M2 池子部署模块**：
- 在 Sepolia 上执行集成测试，验证完整部署流程
- 验证 LP 转入死地址成功

**前端组件**：
- 使用 mock 数据验证组件渲染
- 使用 Hardhat/Anvil 本地网络集成测试 MetaMask 交互

## Out of Scope

- 自定义 V4 Hook
- V2 池子的价格同步
- 完整蜡烛图（K线）
- V3 区间被挤出时的自动重新提供流动性（手动处理）
- 闪电贷（Flash Loan）价格修正
- 跨交易所套利盈利（本项目仅做价格同步，不做套利）
- 交易对 ETH 直接参与（仅用测试代币）
- 主网部署（仅 Sepolia）
- 真实资金（仅测试代币）
- 交付后的持续更新

## Further Notes

### 技术栈

- 链上合约：Solidity + Hardhat
- 价格同步机器人：Go（go-ethereum + SQLite + HTTP API）
- 前端：React + ethers.js + MetaMask
- 部署：docker-compose

### 术语对照

| 旧术语 | 新术语 | 说明 |
|---|---|---|
| 套利机器人 | 价格同步机器人（Keeper） | 本项目不做跨交易所套利，而是将链上价格修正到参考价格 |
| 套利执行 | 价格修正执行 | 修正链上价格偏离，非套利盈利 |
| 套利本金 | 修正操作本金 | Keeper 用于执行价格修正 swap 的代币储备 |

### 交付优先级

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

### 风险点

1. **Uniswap V4 Sepolia 部署稳定性**：V4 是新版本，Sepolia 上可能存在合约地址变动或不稳定
2. **V3 流动性区间被挤出**：大额干扰可能把价格推出±20%区间，需要手动重新提供流动性
3. **1天时间限制**：核心功能优先交付，P2 优化视剩余时间决定

### 自写 V4 路由

V4 PoolManager 用 unlock 回调模式：调用方先调 `unlock(data)`，PoolManager 再回调 `unlockCallback(data)`，回调里执行 swap 或加流动性，然后 `settle` / `take` 结算。回调只发给发起调用的合约，EOA 收不到回调，所以 Keeper 不能直接调用 PoolManager。

Sepolia 上部署的 PoolManager（`0xE03A1074c86CFeDd5C142C4F04F1a1536e203543`）是草稿版，语义和正式 V4 不同，官方 Universal Router / PositionManager 不兼容：

| 差异 | 现象 | 自写路由的处理 |
|---|---|---|
| `amountSpecified` 符号相反 | 负数表示 exact-input | 按草稿版传参 |
| `settle()` 测量 PoolManager 自身从上次 `sync()` 起的余额 | 先 `approve` 给 router 再转账不可见，revert `CurrencyNotSettled` | `sync(currency)` → `transferFrom(owner, poolManager)` → `settle()` |
| `BalanceDelta` 打包成一个 `int256` | 高 128 位是 amount0，低 128 位是 amount1 | 按 128 位拆包 |

因此写了两个最小路由，只做 Keeper 需要的动作：

- `V4SwapRouter.executeSwap`：Keeper 修正偏差时调用；回调里 swap，检查最小输出，结算欠款、取回收入
- `V4LiquidityRouter.addLiquidity`：播种流动性时调用；回调里加流动性，检查两边花费上限，结算

安全边界：`owner` = 部署者 = Keeper EOA，入口有 `only owner`；只暴露这两个函数，没有通用路径、任意回调或外部 router / Permit2 依赖；`recoverTokens` 供 owner 找回误转的代币。部署脚本由 Keeper 私钥执行，owner 天然是 Keeper，不需要 `transferOwnership`。`deploy-v4-liquidity-router.ts` 幂等：读 `deploy/contracts.json` 的 `v4LiquidityRouter`，链上有 bytecode 就跳过；`deploy-v4-swap-router.ts` 目前没有幂等检查。