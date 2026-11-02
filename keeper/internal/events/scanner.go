package events

import (
	"context"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/ethclient"

	"dex-cex-sync/keeper/internal/db"
)

// Scanner incrementally scans for V2 Swap events on each new block.
type Scanner struct {
	rpc         *ethclient.Client
	store       *db.Store
	pairAddrs   []common.Address
	lastScanned uint64
	eventABI    abi.ABI
}

// NewScanner creates a new event scanner.
func NewScanner(rpc *ethclient.Client, store *db.Store, pairAddresses []string) (*Scanner, error) {
	eventABI, err := abi.JSON(strings.NewReader(v2PairEventABI))
	if err != nil {
		return nil, fmt.Errorf("failed to parse V2 pair event ABI: %w", err)
	}

	addrs := make([]common.Address, 0, len(pairAddresses))
	for _, addrStr := range pairAddresses {
		if !common.IsHexAddress(addrStr) {
			return nil, fmt.Errorf("invalid pool address: %s", addrStr)
		}
		addrs = append(addrs, common.HexToAddress(addrStr))
	}

	lastScanned, err := store.GetLastScannedBlock()
	if err != nil {
		return nil, fmt.Errorf("failed to get last scanned block: %w", err)
	}

	return &Scanner{
		rpc:         rpc,
		store:       store,
		pairAddrs:   addrs,
		lastScanned: lastScanned,
		eventABI:    eventABI,
	}, nil
}

// LastScannedBlock returns the highest block number that has been scanned.
func (s *Scanner) LastScannedBlock() uint64 {
	return s.lastScanned
}

// ScanBlock scans a single block for V2 Swap events from the configured pairs.
func (s *Scanner) ScanBlock(ctx context.Context, blockNumber uint64) error {
	if s.lastScanned >= blockNumber {
		return nil
	}

	var logs []types.Log
	if len(s.pairAddrs) > 0 {
		bn := new(big.Int).SetUint64(blockNumber)
		query := ethereum.FilterQuery{
			FromBlock: bn,
			ToBlock:   bn,
			Addresses: s.pairAddrs,
			Topics: [][]common.Hash{
				{V2SwapEventTopic},
			},
		}

		var err error
		logs, err = s.rpc.FilterLogs(ctx, query)
		if err != nil {
			return fmt.Errorf("failed to filter logs for block %d: %w", blockNumber, err)
		}
	}

	for _, vLog := range logs {
		if err := s.processSwapLog(blockNumber, vLog); err != nil {
			return fmt.Errorf("failed to process swap log: %w", err)
		}
	}

	s.lastScanned = blockNumber
	// Persist the scanner's own position so a restart resumes from
	// lastScanned+1 even when it lags the snapshot high-water mark (issue #53).
	if err := s.store.SetLastScannedBlock(blockNumber); err != nil {
		return fmt.Errorf("failed to persist scan position for block %d: %w", blockNumber, err)
	}
	return nil
}

// ScanRange scans a range of blocks for V2 Swap events.
func (s *Scanner) ScanRange(ctx context.Context, fromBlock, toBlock uint64) error {
	for bn := fromBlock; bn <= toBlock; bn++ {
		if err := s.ScanBlock(ctx, bn); err != nil {
			return fmt.Errorf("failed to scan block %d: %w", bn, err)
		}
	}
	return nil
}

// processSwapLog parses a single Swap event log and stores it.
func (s *Scanner) processSwapLog(blockNumber uint64, vLog types.Log) error {
	var swapEvent struct {
		Sender     common.Address
		Amount0In  *big.Int
		Amount1In  *big.Int
		Amount0Out *big.Int
		Amount1Out *big.Int
		To         common.Address
	}

	err := s.eventABI.UnpackIntoInterface(&swapEvent, "Swap", vLog.Data)
	if err != nil {
		return fmt.Errorf("failed to unpack Swap event: %w", err)
	}

	if len(vLog.Topics) >= 2 {
		swapEvent.Sender = common.BytesToAddress(vLog.Topics[1].Bytes())
	}
	if len(vLog.Topics) >= 3 {
		swapEvent.To = common.BytesToAddress(vLog.Topics[2].Bytes())
	}

	// The "sender" in the V2 Pair Swap event is the Router (msg.sender of pair.swap()).
	// The wallet that receives the swap output is in the "to" parameter (Topics[2]).
	// For the current UI flow, Swap.tsx passes user's wallet as "to", so this
	// correctly attributes the swap to the connected wallet for history/balances.
	// NOTE: "to" is the recipient, not always the swap initiator - if the app
	// ever supports custom recipients or multi-hop swaps, this attribution
	// should be revisited (consider fetching the transaction sender via
	// eth_getTransactionByHash for true initiator attribution).
	return s.store.InsertSwapEvent(
		blockNumber,
		vLog.TxHash.Hex(),
		vLog.Index,
		vLog.Address.Hex(),
		swapEvent.To.Hex(),
		swapEvent.Amount0In.String(),
		swapEvent.Amount1In.String(),
		swapEvent.Amount0Out.String(),
		swapEvent.Amount1Out.String(),
		time.Now().UTC(),
	)
}

// V2SwapEventTopic is the Keccak256 hash of the V2 Swap event signature.
var V2SwapEventTopic = common.HexToHash(
	"d78ad95fa46c994b6551d0da85fc275fe613ce37657fb8d5e3d130840159d822",
)

const v2PairEventABI = `[
	{"anonymous":false,"inputs":[{"indexed":true,"internalType":"address","name":"sender","type":"address"},{"indexed":false,"internalType":"uint256","name":"amount0In","type":"uint256"},{"indexed":false,"internalType":"uint256","name":"amount1In","type":"uint256"},{"indexed":false,"internalType":"uint256","name":"amount0Out","type":"uint256"},{"indexed":false,"internalType":"uint256","name":"amount1Out","type":"uint256"},{"indexed":true,"internalType":"address","name":"to","type":"address"}],"name":"Swap","type":"event"}
]`

