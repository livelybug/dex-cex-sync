# Wave 3 驗收 Checklist + 執行命令清單

> 來源：`docs/PLAN.md` Wave 3（`3A.1`、`3B.1`、`3B.2`、`3B.3`）
>
> Wave 3 里程碑：**V2 swap 可用 + Keeper 狀態頁面可用 + 端到端集成測試通過**

## 1. 驗收結論規則

只有下面 3 類全部通過，Wave 3 才能簽收：

- [ ] A. V2 swap UI 可用
- [ ] B. Keeper 狀態頁可用
- [ ] C. `3B.1 / 3B.2 / 3B.3` 集成驗證通過

---

## 2. 驗收前準備

- [ ] UI 分支 / worktree：`wave3/ui-swap`
- [ ] Keeper 分支 / worktree：`wave3/keeper-integration`
- [ ] 已準備 RPC / WS / 私鑰 / SQLite 等環境變量
- [ ] 已知 UI 運行目錄：`ui/`
- [ ] 已知 Keeper 運行目錄：`keeper/`
- [ ] Keeper API 可訪問（默認 `http://localhost:8080`）
- [ ] UI 可訪問（默認 `http://localhost:3000`）

建議至少準備這些環境變量：

```bash
export SEPOLIA_RPC_URL=...
export SEPOLIA_WS_URL=...
export PRIVATE_KEY=...
export SQLITE_PATH=...

export SEPOLIA_V2_POOL=...
export SEPOLIA_V3_POOL=...
export SEPOLIA_V3_TOKEN_IN=...
```

---

## 3. 驗收 Checklist

### A. UI / V2 swap（對應 `3A.1`）

- [ ] 可以連接錢包
- [ ] `Swap` 頁面 / 組件可見
- [ ] token 選擇可用
- [ ] 數量輸入後可以得到 quote / price impact 預估
- [ ] allowance 不足時先走 approve
- [ ] approve 成功後可執行 swap
- [ ] swap 成功後有明確反饋（成功狀態、交易 hash、或資料刷新）
- [ ] 使用共享 wallet context，不重複創建 wallet listener
- [ ] `npx tsc --noEmit` 通過
- [ ] `npm run build` 通過

**手動驗收步驟**

1. 打開 UI。
2. 連接 MetaMask。
3. 進入 `Swap`。
4. 選擇 V2 交易對並輸入小額數量。
5. 確認 quote / price impact 出現。
6. 若首次交易需要 approve，先完成 approve。
7. 執行 swap。
8. 刷新 balances / history，確認數據變化。

### B. Keeper 狀態頁（Wave 3 里程碑要求）

- [ ] UI 中存在 Keeper 狀態頁 / 狀態面板入口
- [ ] 頁面能成功請求 `/api/keeper-status`
- [ ] 能展示非空狀態字段：`status`、`last_checked_block`、`pools`
- [ ] `pools` 中至少能看到 `pair` / `pool_version` / `deviation` / `last_correction`
- [ ] API 不可用時有明確錯誤提示，不是靜默空白

### C. Keeper 端到端集成（對應 `3B.1`）

- [ ] 有可重複執行的本地 fork / integration 驗證流程
- [ ] 在 V2 做一次人為擾動 swap 後，Keeper 能在後續區塊檢測到偏差
- [ ] Keeper 會對 V3 進行修正
- [ ] Keeper 會對 V4 進行修正
- [ ] 修正後價格回到 ±1% 閾值內
- [ ] `correction_logs` 有對應修正記錄
- [ ] `price_snapshots` 能看到「擾動前 → 擾動後 → 修正後」軌跡
- [ ] `ETHBTC` 派生價遵循 `ETHUSDT / BTCUSDT`

### D. API / 索引集成（對應 `3B.2`）

- [ ] `GET /api/keeper-status` 返回 200 且 JSON 正確
- [ ] `GET /api/price-history` 返回 200 且能查到快照
- [ ] `GET /api/transactions` 返回 200 且排序 / 過濾正確
- [ ] `GET /api/balances` 返回 200 且余額字段完整
- [ ] `swap_events` 記錄的是 V2 用戶事件，不只是 Keeper 自己的交易
- [ ] `swap_events` / `price_snapshots` / `correction_logs` 三張表數據相互一致

### E. 修復收尾（對應 `3B.3`）

- [ ] 集成測試暴露的問題已修完
- [ ] targeted Go tests 全綠
- [ ] 不存在 Wave 3 關鍵路徑的 `not yet implemented`
- [ ] 驗收記錄已保存（命令輸出、curl 輸出、必要截圖或日志）

---

## 4. 執行命令清單

### 4.1 UI 靜態驗證

```bash
cd ui
npm install
npx tsc --noEmit
npm run build
npm run lint
```

> 如果 UI 在單獨 worktree，請在 `wave3/ui-swap` 對應 worktree 的 `ui/` 目錄執行。

### 4.2 Keeper targeted tests

```bash
cd keeper
go test ./internal/api
go test ./internal/db
go test ./internal/executor
go test ./internal/keeper
go test ./internal/chain
```

高置信度穩定性補充檢查：

```bash
cd keeper
go test ./internal/keeper -run 'TestRunReturnsSubmitLoopAsyncError' -count=50
```

### 4.3 現有 integration-tagged 測試

```bash
cd keeper
export SEPOLIA_RPC_URL=...
export SEPOLIA_V2_POOL=...
export SEPOLIA_V3_POOL=...
export SEPOLIA_V3_TOKEN_IN=...

go test -tags=integration ./internal/chain ./internal/monitor -v
```

> 注意：現有這些 integration test 更偏向 smoke / integration 片段；**它們本身不能單獨證明** `3B.1` 已完成。`3B.1` 需要完整證明「V2 擾動 → Keeper 在 V3/V4 修正 → 價格回到閾值內」。

### 4.4 啟動 Keeper 並驗證 API

使用 docker compose：

```bash
cd deploy
docker compose up --build keeper
```

另一個終端執行：

```bash
curl -s http://localhost:8080/api/keeper-status | jq .
curl -s "http://localhost:8080/api/price-history?pair=BTCUSDT&hours=1" | jq .
curl -s http://localhost:8080/api/transactions | jq .
curl -s http://localhost:8080/api/balances | jq .
```

### 4.5 SQLite spot check

```bash
sqlite3 "$SQLITE_PATH" "select count(*) from swap_events;"
sqlite3 "$SQLITE_PATH" "select count(*) from price_snapshots;"
sqlite3 "$SQLITE_PATH" "select count(*) from correction_logs;"
sqlite3 "$SQLITE_PATH" "select pool_address, pool_version, tx_hash, success, timestamp from correction_logs order by id desc limit 10;"
sqlite3 "$SQLITE_PATH" "select pool_address, pair, block_number, deviation, timestamp from price_snapshots order by id desc limit 10;"
```

### 4.6 Wave 3 blocker quick check

如果下面命令還能搜到關鍵未實現占位，**不要簽收 Wave 3**：

```bash
grep -n "not yet implemented" keeper/internal/chain/v4.go
```

如果要快速確認 API 路由是否都在：

```bash
grep -n "/api/keeper-status\|/api/price-history\|/api/transactions\|/api/balances" keeper/internal/api/api.go
```

---

## 5. 最終驗收報告模板

```markdown
Wave 3 驗收結果

- UI / V2 swap：PASS / FAIL
- Keeper 狀態頁：PASS / FAIL
- 3B.1 擾動→修正 E2E：PASS / FAIL
- 3B.2 API / 索引：PASS / FAIL
- 3B.3 修復收尾：PASS / FAIL

Overall: READY / NOT READY

證據：
- UI build / tsc 命令輸出
- Go test 命令輸出
- curl 輸出
- correction_logs / price_snapshots / swap_events 抽樣
```

---

## 6. 嚴格簽收標準

以下任一條未滿足，都不應簽收 Wave 3：

- 缺少完整 `3B.1` 證據（尤其是 **V4 修正**）
- 只有 targeted tests 綠，但沒有擾動→修正的端到端證據
- Keeper 狀態頁雖能打開，但沒有真實 API 數據支撐
- V2 swap 只能展示 UI，不能完成實際 approve + swap 流程
