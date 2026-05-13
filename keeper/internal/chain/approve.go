package chain

import (
	"context"
	"crypto/ecdsa"
	"fmt"
	"log"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
)

const erc20ApproveABI = `[{"constant":false,"inputs":[{"name":"spender","type":"address"},{"name":"amount","type":"uint256"}],"name":"approve","outputs":[{"name":"","type":"bool"}],"payable":false,"stateMutability":"nonpayable","type":"function"}]`

const maxUint256Hex = "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"

func ApproveTokensForV4(ctx context.Context, rpcClient *ethclient.Client, tokenAddresses []common.Address, swapRouter common.Address, privateKey *ecdsa.PrivateKey, chainID *big.Int) error {
	parsedABI, err := abi.JSON(strings.NewReader(erc20ApproveABI))
	if err != nil {
		return fmt.Errorf("failed to parse ERC20 approve ABI: %w", err)
	}

	maxAmount, ok := new(big.Int).SetString(maxUint256Hex, 16)
	if !ok {
		return fmt.Errorf("failed to parse max uint256")
	}

	fromAddr := crypto.PubkeyToAddress(privateKey.PublicKey)

	for _, tokenAddr := range tokenAddresses {
		inputData, err := parsedABI.Pack("approve", swapRouter, maxAmount)
		if err != nil {
			return fmt.Errorf("failed to pack approve for %s: %w", tokenAddr.Hex(), err)
		}

		msg := ethereum.CallMsg{
			From: fromAddr,
			To:   &tokenAddr,
			Data: inputData,
		}

		gasLimit, err := rpcClient.EstimateGas(ctx, msg)
		if err != nil {
			log.Printf("WARN: approve gas estimation failed for %s: %v", tokenAddr.Hex(), err)
			continue
		}

		nonce, err := rpcClient.PendingNonceAt(ctx, fromAddr)
		if err != nil {
			return fmt.Errorf("pending nonce: %w", err)
		}

		gasPrice, err := rpcClient.SuggestGasPrice(ctx)
		if err != nil {
			gasPrice = big.NewInt(1_000_000_000)
		}
		if gasPrice.Cmp(big.NewInt(1_000_000_000)) < 0 {
			gasPrice = big.NewInt(1_000_000_000)
		}
		tx := types.NewTransaction(nonce, tokenAddr, big.NewInt(0), gasLimit, gasPrice, inputData)
		signedTx, err := types.SignTx(tx, types.LatestSignerForChainID(chainID), privateKey)
		if err != nil {
			return fmt.Errorf("sign tx for %s: %w", tokenAddr.Hex(), err)
		}

		if err := rpcClient.SendTransaction(ctx, signedTx); err != nil {
			log.Printf("WARN: approve tx send failed for %s: %v", tokenAddr.Hex(), err)
			continue
		}
		log.Printf("Approved %s for V4SwapRouter: tx=%s", tokenAddr.Hex(), signedTx.Hash().Hex())
	}

	return nil
}