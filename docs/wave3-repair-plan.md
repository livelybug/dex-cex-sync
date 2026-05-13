# Wave 3 修复计划 — main 分支并行实施

> 生成时间：2026-05-13 | 基于 `docs/wave3-acceptance-checklist.md` 差距分析

## 当前状态

Wave 3 约 15% 完成。commit `78f8a9d`（直接推 main）添加了 transactor.go、集成测试框架和验收 checklist，但关键缺口仍在：

| 缺口 | 严重度 | 说明 |
|------|--------|------|
| V4 链客户端全部 stub | 阻塞 | GetPoolPrice/QuoteSwap/ExecuteSwap 均返回 "not yet implemented" |
| Swap UI 完全缺失 | 阻塞 | 无 Swap 组件，Header 中 `/swap` 链接 404 |
| Keeper 状态页缺失 | 阻塞 | 前端无 KeeperStatus 页面 |
| E2E fork 脚本缺失 | 阻塞 | 无可重复执行的本地 fork 验证流程 |
| API 自动化验证缺失 | 高 | 无 curl 自动化验证脚本 |

## 并行策略

```
Phase 1 (并行):   流A: V4 实现(Go)    │  流B: Swap UI(React)
                        │                      │
Phase 2 (并行):   流D: E2E 脚本       │  流C: Keeper 状态页  │  流E: API 验证脚本
                        │                      │                    │
Phase 3:            集成验证，修复问题
```

---

## Phase 1 — 并行实施（无相互依赖）

### 流A：V4 链客户端实现（Go）

| 步骤 | 文件 | 内容 |
|------|------|------|
| A.1 | `keeper/internal/config/config.go` | 新增 `V4PoolConfig` struct（pool_id/fee/tick_spacing/hooks），更新 `V4Config.Pools` 类型 |
| A.2 | `keeper/config/config.json` | V4 pools 增加 fee/tick_spacing/hooks 字段 |
| A.3 | `keeper/internal/chain/v4.go` | 新增 `tx transactorConfig` 字段 + `ConfigureTransactor` 方法 |
| A.4 | `keeper/internal/chain/v4.go` | 实现 `GetPoolPrice`：调用 PoolManager.getSlot0(poolKey) → sqrtPriceX96 → 计算价格 |
| A.5 | `keeper/internal/chain/v4.go` | 实现 `QuoteSwap`：调用 Quoter.quoteExactInputSingle(poolKey, amountIn, zeroForOne) |
| A.6 | `keeper/internal/chain/v4.go` | 实现 `ExecuteSwap`：调用 PoolManager.swap(poolKey, swapParams, hookData) |
| A.7 | `keeper/cmd/keeper/main.go` | 构建 V4 poolKey 映射，传入 NewV4Client |
| A.8 | `keeper/internal/keeper/keeper.go` | buildPoolEntries V4 case 适配新 V4PoolConfig struct |
| A.9 | `keeper/internal/chain/execute_test.go` | 新增 TestV4ExecuteSwap（参照 V2/V3 测试模式） |

### 流B：Swap UI（React/TypeScript）

| 步骤 | 文件 | 内容 |
|------|------|------|
| B.1 | `ui/src/config/contracts.ts` | 新增 `V2_ROUTER_ADDRESS` + ERC20_ABI 补充 `allowance` 函数 |
| B.2 | `ui/src/components/Swap.tsx`（新） | Swap 组件：token 选择 + 金额输入 + getAmountsOut quote + approve 流程 + swapExactTokensForTokens 执行 |
| B.3 | `ui/src/App.tsx` | hash 路由（#dashboard / #swap / #keeper）条件渲染 |
| B.4 | `ui/src/components/layout/Header.tsx` | nav 链接改为 hash 模式，添加 active 状态 |
| B.5 | `ui/src/App.css` | swap 表单样式 |

---

## Phase 2 — 并行实施

### 流C：Keeper 状态页 UI（依赖流B 的路由模式）

| 步骤 | 文件 | 内容 |
|------|------|------|
| C.1 | `ui/src/components/KeeperStatus.tsx`（新） | 调用 `/api/keeper-status`，展示状态/区块/池子偏差/最后修正时间 |
| C.2 | `ui/src/App.tsx` | keeper 页面路由 case 渲染 KeeperStatus |

### 流D：E2E 集成脚本（依赖流A V4 实现）

| 步骤 | 文件 | 内容 |
|------|------|------|
| D.1 | `contracts/hardhat.config.ts` | 添加 `hardhat` 网络 forking 配置 |
| D.2 | `contracts/scripts/fork-disturb.ts`（新） | 在 V3/V4 池上执行 swap 制造价格偏差 |
| D.3 | `contracts/scripts/fork-verify.ts`（新） | 验证 Keeper 修正后价格回归 ±1% 阈值内 |

### 流E：API 验证脚本（独立）

| 步骤 | 文件 | 内容 |
|------|------|------|
| E.1 | `scripts/verify-wave3-api.sh`（新） | curl 4 端点 + JSON 结构校验 + SQLite 三表一致性检查 |

---

## Phase 3 — 集成验证

1. 启动 Hardhat fork → 部署合约 → 启动 Keeper → 执行扰动 → 等待修正 → 验证结果
2. 修复 E2E 中发现的问题
3. 最终验证：
   ```bash
   grep "not yet implemented" keeper/internal/chain/v4.go  # 必须为空
   cd keeper && go test -race ./...                          # 全绿
   cd ui && npx tsc --noEmit && npm run build                # 通过
   ```

---

## 文件变更汇总

### 新文件（5）
| 文件 | 流 | 用途 |
|------|-----|------|
| `ui/src/components/Swap.tsx` | B | Swap UI 组件 |
| `ui/src/components/KeeperStatus.tsx` | C | Keeper 状态页 |
| `contracts/scripts/fork-disturb.ts` | D | Fork 扰动脚本 |
| `contracts/scripts/fork-verify.ts` | D | Fork 验证脚本 |
| `scripts/verify-wave3-api.sh` | E | API curl 验证 |

### 修改文件（10）
| 文件 | 流 | 变更 |
|------|-----|------|
| `keeper/internal/chain/v4.go` | A | 实现全部 3 个方法 + ConfigureTransactor |
| `keeper/internal/config/config.go` | A | 新增 V4PoolConfig struct |
| `keeper/config/config.json` | A | V4 pool 字段扩展 |
| `keeper/cmd/keeper/main.go` | A | V4 poolKey 构建 |
| `keeper/internal/keeper/keeper.go` | A | V4 case 适配 |
| `keeper/internal/chain/execute_test.go` | A | TestV4ExecuteSwap |
| `ui/src/config/contracts.ts` | B | V2_ROUTER_ADDRESS + allowance ABI |
| `ui/src/App.tsx` | B+C | hash 路由切换页面 |
| `ui/src/components/layout/Header.tsx` | B+C | nav 改为 hash 链接 |
| `ui/src/App.css` | B | swap 表单样式 |
| `contracts/hardhat.config.ts` | D | fork 网络配置 |

---

## 验收矩阵

| 验收标准 | 验证方式 | 对应流 |
|----------|---------|--------|
| V2 swap 可用（连接/选择/quote/approve/执行/反馈） | `npm run build` + 浏览器测试 | B |
| Keeper 状态页展示 API 数据 + 错误处理 | `npm run build` + 浏览器测试 | C |
| V4 全部实现，零占位符 | `grep "not yet implemented" v4.go` | A |
| 扰动→检测→V3/V4 修正→±1% 闭环 | fork-disturb + fork-verify | D |
| 4 端点 200 + JSON 正确 | verify-wave3-api.sh | E |
| 三表数据一致性 | verify-wave3-api.sh SQLite spot check | E |
| Go tests 全绿 | `go test -race ./...` | A |
| UI 类型/构建通过 | `npx tsc --noEmit` + `npm run build` | B+C |
