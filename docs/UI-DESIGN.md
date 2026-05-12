# Web UI 设计文档

生成时间：2026-05-12

本文档合并了 UI_CHECKLIST.md（功能清单 + 交付优先级）和 UI-Design-list.md（设计决策 + 页面规格），是 Web UI 的单一知识源。

---

## 1. 页面与路由

| 页面 | 路由 | 承载模块 | 说明 |
|---|---|---|---|
| Dashboard（仪表盘） | `/` | M8 价格走势 + Keeper 状态摘要 | 首页，一眼看完所有池子和价格 |
| Swap（交易） | `/swap` | M9 正常 swap + 闪电操控 | 独立页面，完整交互区域 |
| Portfolio（资产） | `/portfolio` | M10 持仓状态 + 交易历史 | 当前连接钱包的数据 |
| Keeper（状态） | `/keeper` | M10 Keeper 运行详情 | 运维视角 |

导航模型：顶部导航栏（Dashboard / Swap / Portfolio / Keeper）+ 右侧钱包连接按钮。

---

## 2. 数据流

| 数据 | 来源 | 获取方式 |
|---|---|---|
| 价格走势折线图 | 链上 Swap 事件 | 先查历史事件初始化 → 再订阅新事件实时追加 |
| 用户持仓 / 交易历史 | Keeper HTTP API（SQLite） | fetch API |
| Keeper 状态（在线、偏差、修正记录） | Keeper HTTP API | fetch API |
| Swap / 闪电操控交易 | 链上合约 | ethers.js 调用 |

---

## 3. 各页面设计规格

### 3.1 Dashboard `/`

**价格走势折线图区域（3×2 网格 + 1 Keeper 摘要卡）：**

| # | 交易对 | 版本 | 备注 |
|---|---|---|---|
| 1 | BTC-Beta/USDT-Beta | V2 | 仅展示，无同步 |
| 2 | BTC-Beta/USDT-Beta | V3 | Fee 0.30%, Range ±20% |
| 3 | BTC-Beta/USDT-Beta | V4 | 无 Hook |
| 4 | ETH-Beta/USDT-Beta | V4 | — |
| 5 | ETH-Beta/BTC-Beta | V4 | 派生价格 |

折线图参数：
- 默认时间窗口：最近 5 分钟
- 数据粒度：每 Swap 事件一个数据点
- Keeper 修正交易用不同颜色标记（区分自然交易）
- 点击迷你图进入全屏大图
- 空状态：「等待首次交易...」
- 加载状态：骨架屏

**Keeper 状态摘要卡（Dashboard 右下角）：**
- 运行状态指示灯（绿 ONLINE / 红 OFFLINE）
- Binance BTC/USDT 和 ETH/USDT 参考价格
- 最大偏差百分比
- 今日修正次数
- Gas 累计消耗

### 3.2 Swap `/swap`

单一面板，模式切换。固定交易对：BTC-Beta/USDT-Beta（V2），无 token 选择器。

**正常模式（默认）：**

```
┌──────────────────────────┐
│  [卖出 BTC-Beta] [卖出 USDT-Beta]  ← 方向 tab
│                          │
│  数量: [______]          │
│           ↓↑ 翻转        │
│  获得: ~XXX token        │
│                          │
│  池子价格: 1 BTC = X USDT│
│  滑点容忍: 0.5%          │
│                          │
│  [执行 Swap]             │
└──────────────────────────┘
```

**闪电操控模式（toggle 切换）：**

```
┌─────────────────────────────┐
│  闪电操控                    │
│  目标价格: [______] USDT     │
│  当前价格: 102,350.00        │
│                             │
│  ── 计算结果 ──              │
│  方向: Buy BTC (push down)  │
│  需交易: 12.45 BTC-Beta     │
│  可获得: ~1,182,500 USDT    │
│  ─────────────────────      │
│  预期滑点: 7.18%             │
│  预估 Gas: 0.0038 ETH       │
│  总成本: ~$6,820 等值        │
│                             │
│  [⚡ 执行操控]               │
└─────────────────────────────┘
```

「最低成本优化」融入闪电操控面板的计算结果区，不作为独立组件。

**Swap 页侧栏信息卡：**
- Pool Info：Reserve 数量、LP 销毁地址、24h Volume/Trades
- Recent Swaps：最近 5 条交易（时间 / 方向 / 金额）

### 3.3 Portfolio `/portfolio`

**上半部分 — 持仓卡片（3 张并排）：**

| 卡片 | 内容 |
|---|---|
| BTC-Beta | 余额（大数字）、当前价格、USDT 等值估值 |
| USDT-Beta | 余额（大数字）、当前价格、Peg 偏差 |
| ETH-Beta | 余额（大数字）、当前价格、USDT 等值估值 |

- 空状态：「Connect wallet to view your portfolio」

**下半部分 — 交易历史表格：**

| 列 | 说明 |
|---|---|
| Time | 时间戳 |
| Pair | V2/V3/V4 + 交易对 |
| Dir | Buy（绿）/ Sell（红） |
| Amount | 数量 |
| Price | 成交价 |
| TxHash | 缩略 + Etherscan 链接 |

- 默认时间倒序，最近 20 条
- 空状态：「No transactions yet」

### 3.4 Keeper `/keeper`

**顶部 — 状态横幅：**
- 脉冲绿点 +「Keeper Online — Running」
- 最后心跳时间、Uptime、今日修正次数
- 监管交易对标签列表（V3 BTC/USDT、V4 BTC/USDT、V4 ETH/USDT、V4 ETH/BTC）

**中部 — 当前偏差卡片（3 张并排）：**

| 卡片 | 内容 |
|---|---|
| BTC-Beta/USDT-Beta | Binance Ref + V3 Pool 价 + V3 偏差 + V4 Pool 价 + V4 偏差 + 阈值状态 |
| ETH-Beta/USDT-Beta | Binance Ref + V4 Pool 价 + 偏差 + 阈值状态 |
| ETH-Beta/BTC-Beta | Derived Ref + V4 Pool 价 + 偏差 + 策略标注「ETH/USDT ÷ BTC/USDT」 |

每张卡片显示：Binance 参考价 / 链上价 / 偏差 % / 是否超阈值（IN RANGE / WARNING）。偏差值着色：ok（绿）、warn（橙）、crit（红）。

**下部 — 修正记录表格：**

| 列 | 说明 |
|---|---|
| Time | 时间戳 |
| Pool | V3/V4 + 交易对 |
| Dir | Buy/Sell 方向 |
| Amount | 数量 |
| Before | 修正前偏差（红） |
| After | 修正后偏差（绿） |
| TxHash | 缩略 + Etherscan 链接 |

- 最近 50 条，分页

---

## 4. 钱包连接行为

| 状态 | 展示 |
|---|---|
| 未连接 |「Connect Wallet」按钮 |
| 正在连接 | 按钮 loading |
| 已连接 | 地址缩写 + 余额下拉面板（BTC-Beta / USDT-Beta / ETH-Beta） |
| 错误网络 | 自动调 `wallet_switchEthereumChain` + 警告提示 |

---

## 5. 错误与空状态

| 场景 | 位置 | 处理 |
|---|---|---|
| MetaMask 未安装 | 全局 | 提示安装 MetaMask，提供链接 |
| 钱包未连接 | Dashboard / Portfolio | 占位引导文字 |
| 正在加载价格数据 | Dashboard 折线图 | 骨架屏 |
| 暂无 Swap 事件（新池子） | Dashboard 折线图 | 「等待首次交易...」 |
| API 不可达（Keeper 离线） | Portfolio / Keeper | 错误 banner + 重试按钮 |
| Swap 交易失败 | Swap 页 | 错误提示（reverted / insufficient funds 等） |
| 网络错误（RPC 不可用） | 全局 | 顶部错误 banner |

---

## 6. 视觉方向

**Dark Terminal 专业仪表盘：**
- 深色背景 + 高对比数据
- 绿色/红色编码涨跌
- 低饱和蓝灰调辅助
- 类似 Bloomberg Terminal / TradingView 的专业感
- 无 UI 组件库，从零编写所有组件
- Design tokens: `oklch` 色彩空间，`JetBrains Mono` / system-ui 字体栈

---

## 7. 技术栈

| 类别 | 选型 |
|---|---|
| 构建工具 | Vite |
| 框架 | React + TypeScript |
| 链上交互 | ethers.js v6 |
| 图表库 | Recharts |
| CSS | Tailwind CSS |
| 路由 | React Router v6 |
| UI 组件库 | 不使用（shadcn / MUI / Ant Design 等） |

---

## 8. 响应式

仅支持 Desktop（≥1024px）。低于此宽度显示「请在桌面端打开」提示。

---

## 9. 数据模型

### PricePoint（价格数据点）

```ts
type PricePoint = {
  timestamp: number      // 区块时间戳 (ms)
  price: number          // 成交价格 (token1/token0)
  amount0: string        // swap 数量
  isKeeperTrade: boolean // 是否来自 Keeper 地址（着色区分）
}
```

---

## 10. 功能实现清单（按 Wave）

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
- [ ] 最低成本优化（融入闪电操控面板，不作为独立组件）

**M10 Keeper 状态页面：**
- [ ] 在线 / 离线指示
- [ ] 最近修正记录
- [ ] 当前偏差

### Wave 4 — 部署收尾

- [ ] docker-compose 容器化 Web UI
- [ ] P2 UI 美化（条件性）

---

## 11. 交付优先级

| 优先级 | 模块 | 预估 |
|---|---|---|
| P0 必须 | M7 钱包连接 | 0.5h |
| P0 必须 | M8 价格折线图 | 1h |
| P0 必须 | M10 持仓 + 交易历史 | 1h |
| P1 重要 | M9 闪电操控 | 1h |
| P1 重要 | M9 成本优化（融入闪电操控） | 1h |
| P1 重要 | M10 Keeper 状态页 | 0.5h |
| P2 优化 | UI 美化 | 1h |
