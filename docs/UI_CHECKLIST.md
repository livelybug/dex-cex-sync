# Web UI 模块与功能清单

生成时间：2026-05-12

## 数据流对照

| 数据 | 来源 |
|---|---|
| 价格走势折线图 | ethers.js 直连链上 Swap 事件实时聚合 |
| 用户持仓 / 交易历史 | Keeper HTTP API（SQLite 后端） |
| Keeper 状态（在线、偏差、修正记录） | Keeper HTTP API |
| Swap / 闪电操控交易 | ethers.js 调用链上合约 |

## 功能清单（按 Wave）

### Wave 1 — M7 钱包连接

- [ ] React + ethers.js + MetaMask 项目初始化
- [ ] 连接 Sepolia 网络
- [ ] 获取用户地址与各代币余额（BTC-Beta、USDT-Beta、ETH-Beta）
- [ ] 合约 ABI 与地址配置文件（mock 地址先行）

### Wave 2 — M8 价格展示 + M10 用户数据

**M8 价格走势折线图：**
- [ ] V3 BTC-Beta/USDT-Beta 价格走势
- [ ] V4 BTC-Beta/USDT-Beta 价格走势
- [ ] V4 ETH-Beta/USDT-Beta 价格走势
- [ ] V4 ETH-Beta/BTC-Beta 价格走势
- [ ] V2 BTC-Beta/USDT-Beta 价格走势
- [ ] 价格数据来源：监听链上 Swap 事件实时聚合
- [ ] x 轴时间、y 轴价格的折线图渲染（非蜡烛图）

**M10 用户数据组件：**
- [ ] 持仓状态页面（从 Keeper HTTP API 读取）
- [ ] 交易历史页面（从 Keeper HTTP API 读取）

### Wave 3 — M9 交易操作 + M10 Keeper 状态

**M9 交易操作组件：**
- [ ] V2 正常 swap（BTC-Beta/USDT-Beta）
- [ ] 闪电操控：输入目标价格 → 自动计算所需 swap 数量 → 执行大额交易
- [ ] 最低成本优化：计算最优路径与数量（最小化 slippage + Gas）

**M10 Keeper 状态页面：**
- [ ] 在线 / 离线指示
- [ ] 最近修正记录
- [ ] 当前偏差

### Wave 4 — 部署收尾

- [ ] docker-compose 容器化 Web UI
- [ ] P2 UI 美化（条件性）

## 交付优先级

| 优先级 | 模块 | 预估 |
|---|---|---|
| P0 必须 | M7 钱包连接 | 0.5h |
| P0 必须 | M8 价格折线图 | 1h |
| P0 必须 | M10 持仓 + 交易历史 | 1h |
| P1 重要 | M9 闪电操控 | 1h |
| P1 重要 | M9 成本优化 | 1h |
| P1 重要 | M10 Keeper 状态页 | 0.5h |
| P2 优化 | UI 美化 | 1h |
