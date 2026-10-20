// Command repro-v4-liquidity is a forensic probe for the "v4 quotes all
// revert" symptom (issue #16 territory): did the v4 pools EVER have
// liquidity, was it removed, is it out of range, or do the quotes revert for
// another reason?
//
// Per pool it reports:
//   - the Initialize event (creation block, seeded price/tick)
//   - every ModifyLiquidity event (block, sender, tick range, signed delta)
//   - every Swap event (proof any swap ever succeeded)
//   - the current state.liquidity storage word (active-range liquidity)
//   - a 1-unit quote in both directions, with the revert selector decoded
//
// Read-only (eth_getLogs / extsload / eth_call); nothing is signed.
// Run from keeper/: source ../deploy/.env && go run ./debug/repro-v4-liquidity
package main

import (
	"context"
	"flag"
	"fmt"
	"math/big"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"

	"dex-cex-sync/keeper/internal/config"
)

var (
	fromFlag uint64
	toFlag   uint64
	quick    bool
	scanliq  bool
)

// observedInitTopic is the topic0 of the Initialize-like event actually emitted
// by the deployed PoolManager (measured in block 10842723; it has 3 indexed
// params + 5 data words — NOT the current v4-core shape).
var observedInitTopic = common.HexToHash("0xdd466e674ea557f56295e2d0218a125ea4b4f0f6f3307b95f85e6110838d6438")

// dial returns an ethclient with a generous HTTP timeout (default 10s is too
// short for getLogs against the rate-limited shared RPC endpoint).
func dial(url string) (*ethclient.Client, error) {
	rpcClient, err := rpc.DialOptions(context.Background(), url, rpc.WithHTTPClient(&http.Client{Timeout: 45 * time.Second}))
	if err != nil {
		return nil, err
	}
	return ethclient.NewClient(rpcClient), nil
}

const chunkSize = 10_000

// liquidityWordOffset is the word offset of Pool.State.liquidity within a
// pool's storage region: the draft-era layout is
// {slot0, feeGrowth0, feeGrowth1, liquidity} (mirrors internal/chain/v4.go
// V4PoolStateLiquiditySlotOffset; pinned by the contracts anvil-fork E2E
// harness, issue #16).
const liquidityWordOffset = 3

const extsloadABI = `[{"inputs":[{"internalType":"bytes32","name":"slot","type":"bytes32"}],"name":"extsload","outputs":[{"internalType":"bytes32","name":"","type":"bytes32"}],"stateMutability":"view","type":"function"}]`

const quoterABI = `[
  {"inputs":[{"components":[
    {"components":[
      {"internalType":"address","name":"currency0","type":"address"},
      {"internalType":"address","name":"currency1","type":"address"},
      {"internalType":"uint24","name":"fee","type":"uint24"},
      {"internalType":"int24","name":"tickSpacing","type":"int24"},
      {"internalType":"address","name":"hooks","type":"address"}
    ],"internalType":"struct PoolKey","name":"poolKey","type":"tuple"},
    {"internalType":"bool","name":"zeroForOne","type":"bool"},
    {"internalType":"uint128","name":"exactAmount","type":"uint128"},
    {"internalType":"bytes","name":"hookData","type":"bytes"}
  ],"internalType":"struct V4Quoter.QuoteExactSingleParams","name":"params","type":"tuple"}],
  "name":"quoteExactInputSingle","outputs":[{"internalType":"uint256","name":"amountOut","type":"uint256"},{"internalType":"uint256","name":"gasEstimate","type":"uint256"}],"stateMutability":"nonpayable","type":"function"}
]`

type quotePoolKey struct {
	Currency0   common.Address
	Currency1   common.Address
	Fee         *big.Int
	TickSpacing *big.Int
	Hooks       common.Address
}

type quoteParams struct {
	PoolKey     quotePoolKey
	ZeroForOne  bool
	ExactAmount *big.Int
	HookData    []byte
}

type modLiq struct {
	block  uint64
	sender common.Address
	lower  int64
	upper  int64
	delta  *big.Int // signed
}

func main() {
	flag.Uint64Var(&fromFlag, "from", 0, "scan start block (0 = PoolManager deployment block)")
	flag.Uint64Var(&toFlag, "to", 0, "scan end block (0 = latest)")
	flag.BoolVar(&quick, "quick", false, "surgical mode: raw log dump near deployment + state reads only")
	flag.BoolVar(&scanliq, "scanliq", false, "with -quick: also scan the pools' whole lifetime for our pools' events (tight topic filter)")
	flag.Parse()

	if os.Getenv("PRIVATE_KEY") == "" {
		os.Setenv("PRIVATE_KEY", "0000000000000000000000000000000000000000000000000000000000000001")
	}
	cfg, err := config.Load("")
	must(err, "load config")

	rpc, err := dial(cfg.SepoliaRPCURL)
	must(err, "dial rpc")

	ctx, cancel := context.WithTimeout(context.Background(), 9*time.Minute)
	defer cancel()

	pm := common.HexToAddress(cfg.UniswapV4.PoolManager)
	quoter := common.HexToAddress(cfg.UniswapV4.Quoter)

	poolIDs := make(map[common.Hash]string) // full 32-byte poolId → pair name
	for pair, pc := range cfg.UniswapV4.Pools {
		poolIDs[computePoolID(pc)] = pair
	}

	head, err := rpc.BlockNumber(ctx)
	must(err, "block number")

	// The pools cannot be older than the PoolManager; binary-search its
	// deployment block and scan the manager's full lifetime by default.
	deployBlock := binarySearchDeployBlock(ctx, rpc, pm, head)
	fmt.Fprintf(os.Stderr, "pool manager deployed at block %d\n", deployBlock)

	from, to := fromFlag, toFlag
	if from == 0 {
		from = deployBlock
	}
	if to == 0 {
		to = head
	}
	fmt.Printf("scanning PoolManager %s logs, blocks %d..%d (%d chunks)\n\n",
		pm.Hex(), from, to, (to-from+chunkSize-1)/chunkSize)

	topicInit := crypto.Keccak256Hash([]byte("Initialize(bytes32,uint160,int24)"))
	topicModLiq := crypto.Keccak256Hash([]byte("ModifyLiquidity(bytes32,address,int24,int24,int256,bytes32)"))
	topicSwap := crypto.Keccak256Hash([]byte("Swap(bytes32,address,int128,int128,uint160,uint128,int24,uint24)"))

	type initEv struct {
		block uint64
		sqrt  *big.Int
		tick  int64
	}
	inits := make(map[common.Hash]*initEv)
	mods := make(map[common.Hash][]modLiq)
	swaps := make(map[common.Hash]uint)

	// fetchRange gets logs for a block range, retrying to ride out provider
	// throttling (the shared Infura endpoint rate-limits bursts of getLogs).
	fetchRange := func(fromBlk, toBlk uint64, topics [][]common.Hash) ([]types.Log, error) {
		q := ethereum.FilterQuery{
			FromBlock: new(big.Int).SetUint64(fromBlk),
			ToBlock:   new(big.Int).SetUint64(toBlk),
			Addresses: []common.Address{pm},
			Topics:    topics,
		}
		var lastErr error
		for attempt := 0; attempt < 3; attempt++ {
			logs, err := rpc.FilterLogs(ctx, q)
			if err == nil {
				return logs, nil
			}
			lastErr = err
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt+1) * 2 * time.Second):
			}
		}
		return nil, lastErr
	}

	// Block ranges whose logs could not be fetched even in 1k chunks. Any
	// "not found" verdict below is unproven while this is non-empty.
	var skipped []string

	if !quick {
		for start := from; start <= to; start += chunkSize {
			end := start + chunkSize - 1
			if end > to {
				end = to
			}
			if (start-from)%(chunkSize*50) == 0 {
				fmt.Fprintf(os.Stderr, "  …scanned up to %d\n", start)
			}
			logs, err := fetchRange(start, end, [][]common.Hash{{topicInit, topicModLiq, topicSwap}})
			if err != nil {
				// Retry the same window in smaller chunks.
				for s2 := start; s2 <= end; s2 += 1000 {
					e2 := s2 + 999
					if e2 > end {
						e2 = end
					}
					logs2, err2 := fetchRange(s2, e2, [][]common.Hash{{topicInit, topicModLiq, topicSwap}})
					if err2 != nil {
						fmt.Fprintf(os.Stderr, "getLogs %d..%d failed even at 1k chunks: %v (continuing)\n", s2, e2, err2)
						skipped = append(skipped, fmt.Sprintf("%d..%d", s2, e2))
						continue
					}
					logs = append(logs, logs2...)
				}
			}
			time.Sleep(150 * time.Millisecond)
			for _, lg := range logs {
				pid := lg.Topics[1]
				if _, tracked := poolIDs[pid]; !tracked {
					continue
				}
				switch lg.Topics[0] {
				case topicInit:
					inits[pid] = &initEv{block: lg.BlockNumber, sqrt: new(big.Int).SetBytes(lg.Data[:32]), tick: signExtend24(lg.Data[32:64])}
				case topicModLiq:
					mods[pid] = append(mods[pid], modLiq{
						block:  lg.BlockNumber,
						sender: common.BytesToAddress(lg.Topics[2].Bytes()),
						lower:  signExtend24(lg.Data[:32]),
						upper:  signExtend24(lg.Data[32:64]),
						delta:  toSigned256(lg.Data[64:96]),
					})
				case topicSwap:
					swaps[pid]++
				}
			}
		}
	} // !quick

	extsloadParsed, err := abi.JSON(strings.NewReader(extsloadABI))
	must(err, "extsload abi")
	quoterParsed, err := abi.JSON(strings.NewReader(quoterABI))
	must(err, "quoter abi")

	knownSelectors := map[string]string{}
	for _, sig := range []string{
		"NotEnoughLiquidity(bytes32)",
		"UnexpectedRevertBytes(bytes)",
		"UnexpectedRevertBytes32(bytes32)",
		"PoolNotInitialized(bytes32)",
		"PriceLimitOutOfBounds(uint160)",
		"PriceLimitAlreadyExceeded(uint160,uint160)",
	} {
		knownSelectors["0x"+common.Bytes2Hex(crypto.Keccak256([]byte(sig))[:4])] = sig
	}

	if quick {
		// The manager predates the repo's pools by ~21 months, so find when a
		// pool actually came into existence: binary-search the block at which
		// its slot0 storage word turns nonzero (archive state reads).
		var samplePid common.Hash
		for pid := range poolIDs {
			samplePid = pid
			break
		}
		poolsSlot := common.BytesToHash(common.LeftPadBytes(big.NewInt(6).Bytes(), 32))
		stateSlot := crypto.Keccak256Hash(append(samplePid.Bytes(), poolsSlot.Bytes()...))
		extData, err := extsloadParsed.Pack("extsload", stateSlot)
		must(err, "pack extsload")
		nonzeroAt := func(bn uint64) bool {
			raw, err := rpc.CallContract(ctx, ethereum.CallMsg{To: &pm, Data: extData}, new(big.Int).SetUint64(bn))
			must(err, fmt.Sprintf("extsload@%d", bn))
			return len(raw) >= 32 && !allZero(raw[:32])
		}
		lo, hi := deployBlock, head
		for lo < hi {
			mid := lo + (hi-lo)/2
			if nonzeroAt(mid) {
				hi = mid
			} else {
				lo = mid + 1
			}
		}
		initBlock := lo
		fmt.Printf("quick: sample pool %s slot0 nonzero from block %d\n", poolIDs[samplePid], initBlock)

		// 1. Ground truth: raw logs around initialization — the actual topic0
		// signatures the deployed bytecode emits (verifies our guesses).
		rawDump, err := fetchRange(initBlock, initBlock, nil)
		must(err, "raw dump")
		fmt.Printf("quick: %d raw logs in block %d:\n", len(rawDump), initBlock)
		for _, lg := range rawDump {
			marker := ""
			switch lg.Topics[0] {
			case topicInit:
				marker = "  ← our Initialize"
			case topicModLiq:
				marker = "  ← our ModifyLiquidity"
			case topicSwap:
				marker = "  ← our Swap"
			}
			fmt.Printf("  log(addr=%s topic0=%s topics=%d dataBytes=%d)%s\n",
				lg.Address.Hex(), lg.Topics[0].Hex(), len(lg.Topics), len(lg.Data), marker)
		}

		// 2. Targeted scan after initialization for the three events
		// (Infura caps getLogs ranges at 10k blocks).
		hiQ := initBlock + 9_999
		if hiQ > head {
			hiQ = head
		}
		tlog, err := fetchRange(initBlock, hiQ, [][]common.Hash{{topicInit, topicModLiq, topicSwap}})
		must(err, "init-era scan")
		fmt.Printf("quick: init-era [%d,%d] matched %d events\n", initBlock, hiQ, len(tlog))
		for _, lg := range tlog {
			fmt.Printf("  block %d topic0=%s poolId=%s\n", lg.BlockNumber, lg.Topics[0].Hex(), lg.Topics[1].Hex())
		}

		if scanliq {
			pids := make([]common.Hash, 0, len(poolIDs))
			for pid := range poolIDs {
				pids = append(pids, pid)
			}
			// Signature-agnostic: wildcard topic0, filter topic1 on OUR poolIds.
			// The deployed manager is draft-era v4 bytecode whose
			// ModifyLiquidity topic differs from the current v4-core signature,
			// so filtering by guessed event names would miss events.
			topics := [][]common.Hash{nil, pids}
			fmt.Printf("scanliq: scanning pool lifetime [%d,%d] for ANY event on OUR pools (server-side filtered)\n", initBlock, head)
			hits := 0
			for s := initBlock; s <= head; s += 10_000 {
				e := s + 9_999
				if e > head {
					e = head
				}
				logs, err := fetchRange(s, e, topics)
				if err != nil {
					fmt.Fprintf(os.Stderr, "scanliq chunk %d..%d failed: %v (continuing)\n", s, e, err)
					continue
				}
				for _, lg := range logs {
					hits++
					fmt.Printf("  HIT block %d topic0=%s poolId=%s\n", lg.BlockNumber, lg.Topics[0].Hex(), lg.Topics[1].Hex())
				}
				time.Sleep(150 * time.Millisecond)
			}
			fmt.Printf("scanliq: %d events total for our pools across their lifetime\n", hits)
		}
	}

	absenceNote := ternary(len(skipped) > 0, " (scan incomplete)", "")
	for pid, pair := range poolIDs {
		fmt.Printf("=== %s (poolId %s) ===\n", pair, pid.Hex())

		if ev := inits[pid]; ev != nil {
			q96 := new(big.Float).SetInt(new(big.Int).Lsh(big.NewInt(1), 96))
			ratio := new(big.Float).Quo(new(big.Float).SetInt(ev.sqrt), q96)
			price, _ := new(big.Float).Mul(ratio, ratio).Float64()
			fmt.Printf("  initialized: block %d, sqrtPriceX96=%s (price1Per0≈%.10f), tick=%d\n",
				ev.block, ev.sqrt.String(), price, ev.tick)
		} else {
			fmt.Printf("  initialized: NOT FOUND in scan window%s\n", absenceNote)
		}

		if ms := mods[pid]; len(ms) > 0 {
			net := new(big.Int)
			for _, m := range ms {
				fmt.Printf("  modifyLiquidity: block %d sender %s ticks [%d,%d] delta %s\n",
					m.block, m.sender.Hex(), m.lower, m.upper, m.delta.String())
				net.Add(net, m.delta)
			}
			fmt.Printf("  → %d events, net lifetime delta %s\n", len(ms), net.String())
		} else {
			fmt.Printf("  modifyLiquidity: NONE — liquidity was never added%s\n", absenceNote)
		}

		fmt.Printf("  swaps ever: %d\n", swaps[pid])

		// Current slot0 + liquidity word via extsload.
		poolsSlot := common.BytesToHash(common.LeftPadBytes(big.NewInt(6).Bytes(), 32))
		stateSlot := crypto.Keccak256Hash(append(pid.Bytes(), poolsSlot.Bytes()...))
		slot0 := extsloadWord(ctx, rpc, extsloadParsed, pm, stateSlot)
		// Liquidity lives at stateSlot + 3: the draft-era Pool.State layout is
		// {slot0, feeGrowth0, feeGrowth1, liquidity}. (The old +1 read here
		// reported feeGrowth, not liquidity.) Mirrors
		// internal/chain/v4.go V4PoolStateLiquiditySlotOffset, pinned by the
		// contracts anvil-fork E2E harness (issue #16).
		liquidity := extsloadWord(ctx, rpc, extsloadParsed, pm, common.Hash(new(big.Int).Add(new(big.Int).SetBytes(stateSlot.Bytes()), big.NewInt(liquidityWordOffset)).Bytes()))
		curTick := int64(0)
		if len(slot0) >= 32 {
			// slot0 is ONE 32-byte word: sqrtPriceX96 in bits [0:160], tick in
			// [160:184] — extract via shifts, mirroring internal/chain/v4.go.
			word := new(big.Int).SetBytes(slot0)
			tickU := new(big.Int).And(
				new(big.Int).Rsh(word, 160),
				new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 24), big.NewInt(1)),
			)
			curTick = signExtend24(common.LeftPadBytes(tickU.Bytes(), 32))
		}
		fmt.Printf("  current: tick=%d state.liquidity=%s\n", curTick, new(big.Int).SetBytes(liquidity).String())

		// 1-unit quote both directions; show revert selector.
		pc := cfg.UniswapV4.Pools[pair]
		key := quotePoolKey{
			Currency0:   common.HexToAddress(pc.Currency0),
			Currency1:   common.HexToAddress(pc.Currency1),
			Fee:         big.NewInt(int64(pc.Fee)),
			TickSpacing: big.NewInt(int64(pc.TickSpacing)),
			Hooks:       common.HexToAddress(pc.Hooks),
		}
		for _, dir := range []bool{true, false} {
			calldata, err := quoterParsed.Pack("quoteExactInputSingle", quoteParams{
				PoolKey: key, ZeroForOne: dir, ExactAmount: big.NewInt(1e18), HookData: []byte{},
			})
			must(err, "pack quote")
			var raw []byte
			for attempt := 0; ; attempt++ {
				raw, err = rpc.CallContract(ctx, ethereum.CallMsg{To: &quoter, Data: calldata}, nil)
				if err == nil || attempt >= 3 || !isTransient(err) {
					break
				}
				time.Sleep(3 * time.Second)
			}
			if err != nil {
				data := ""
				if de, ok := err.(interface{ ErrorData() interface{} }); ok {
					if hx, ok := de.ErrorData().(string); ok && len(hx) >= 10 {
						data = hx
						if name, known := knownSelectors[hx[:10]]; known {
							data += fmt.Sprintf(" → %s", name)
						}
					} else if hb, ok := de.ErrorData().([]byte); ok && len(hb) >= 4 {
						data = "0x" + common.Bytes2Hex(hb)
						if name, known := knownSelectors[data[:10]]; known {
							data += fmt.Sprintf(" → %s", name)
						}
					}
				}
				fmt.Printf("  quote zeroForOne=%-5v FAILED: %v%s\n", dir, err, ternary(data != "", "  data="+data, ""))
				continue
			}
			if len(raw) < 32 {
				fmt.Printf("  quote zeroForOne=%-5v OK but short return (%d bytes): 0x%s\n", dir, len(raw), common.Bytes2Hex(raw))
				continue
			}
			fmt.Printf("  quote zeroForOne=%-5v OK: amountOut=%s\n", dir, new(big.Int).SetBytes(raw[:32]).String())
		}
		fmt.Println()
	}

	if len(skipped) > 0 {
		fmt.Printf("\nCOVERAGE INCOMPLETE: %d ranges skipped (%s)\n", len(skipped), strings.Join(skipped, ", "))
		fmt.Println("verdicts above are unverified for those ranges — this is incomplete coverage, not proven absence")
		os.Exit(2) // same code as must()
	}
}

// binarySearchDeployBlock finds the first block at which the PoolManager has code.
func binarySearchDeployBlock(ctx context.Context, cl *ethclient.Client, pm common.Address, head uint64) uint64 {
	code, err := cl.CodeAt(ctx, pm, nil)
	must(err, "getCode latest")
	if len(code) == 0 {
		must(fmt.Errorf("%s has no code at head", pm.Hex()), "pool manager")
	}
	lo, hi := uint64(0), head
	for lo < hi {
		mid := lo + (hi-lo)/2
		code, err := cl.CodeAt(ctx, pm, new(big.Int).SetUint64(mid))
		must(err, fmt.Sprintf("getCode@%d", mid))
		if len(code) > 0 {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	return lo
}

// isTransient reports whether an error is worth retrying (throttle/timeout);
// reverts carry data and are definitive, not transient.
func isTransient(err error) bool {
	if err == nil {
		return false
	}
	if de, ok := err.(interface{ ErrorData() interface{} }); ok && de.ErrorData() != nil {
		return false
	}
	return true
}

func extsloadWord(ctx context.Context, rpc *ethclient.Client, parsed abi.ABI, pm common.Address, slot common.Hash) []byte {
	data, err := parsed.Pack("extsload", slot)
	must(err, "pack extsload")
	var raw []byte
	for attempt := 0; ; attempt++ {
		raw, err = rpc.CallContract(ctx, ethereum.CallMsg{To: &pm, Data: data}, nil)
		if err == nil || attempt >= 3 || !isTransient(err) {
			break
		}
		time.Sleep(3 * time.Second)
	}
	must(err, fmt.Sprintf("extsload %s", slot.Hex()))
	return raw
}

// computePoolID mirrors internal/chain/v4.go computePoolID (full 32-byte form).
func computePoolID(pc config.V4PoolConfig) common.Hash {
	uint24ABI, _ := abi.NewType("uint24", "", nil)
	int24ABI, _ := abi.NewType("int24", "", nil)
	addressABI, _ := abi.NewType("address", "", nil)
	args := abi.Arguments{
		{Type: addressABI}, {Type: addressABI}, {Type: uint24ABI}, {Type: int24ABI}, {Type: addressABI},
	}
	encoded, err := args.Pack(
		common.HexToAddress(pc.Currency0),
		common.HexToAddress(pc.Currency1),
		big.NewInt(int64(pc.Fee)),
		big.NewInt(int64(pc.TickSpacing)),
		common.HexToAddress(pc.Hooks),
	)
	must(err, "encode pool key")
	return crypto.Keccak256Hash(encoded)
}

func allZero(b []byte) bool {
	for _, x := range b {
		if x != 0 {
			return false
		}
	}
	return true
}

func signExtend24(word []byte) int64 {
	v := new(big.Int).SetBytes(word)
	if v.Cmp(new(big.Int).Lsh(big.NewInt(1), 23)) >= 0 {
		v.Sub(v, new(big.Int).Lsh(big.NewInt(1), 24))
	}
	return v.Int64()
}

func toSigned256(word []byte) *big.Int {
	v := new(big.Int).SetBytes(word)
	if v.Cmp(new(big.Int).Rsh(new(big.Int).Lsh(big.NewInt(1), 255), 0)) > 0 {
		v.Sub(v, new(big.Int).Lsh(big.NewInt(1), 256))
	}
	return v
}

func ternary(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}

func must(err error, what string) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", what, err)
		os.Exit(2)
	}
}
