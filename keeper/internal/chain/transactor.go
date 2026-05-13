package chain

import (
	"context"
	"crypto/ecdsa"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
)

var defaultGasPrice = big.NewInt(2_000_000_000)

type transactorConfig struct {
	privateKey *ecdsa.PrivateKey
	chainID    *big.Int
	fromAddr   common.Address
	gasPrice   *big.Int
}

func (c *transactorConfig) configure(privateKey *ecdsa.PrivateKey, chainID *big.Int) {
	c.privateKey = privateKey
	if chainID != nil {
		c.chainID = new(big.Int).Set(chainID)
	} else {
		c.chainID = nil
	}
	c.fromAddr = crypto.PubkeyToAddress(privateKey.PublicKey)
	c.gasPrice = new(big.Int).Set(defaultGasPrice)
}

func (c *transactorConfig) sendTransaction(ctx context.Context, rpc *ethclient.Client, to common.Address, data []byte, gasLimit uint64) (*types.Transaction, error) {
	if c.privateKey == nil || c.chainID == nil {
		return nil, fmt.Errorf("ExecuteSwap requires signer configuration")
	}
	if rpc == nil {
		return nil, fmt.Errorf("ExecuteSwap requires rpc client")
	}

	nonce, err := rpc.PendingNonceAt(ctx, c.fromAddr)
	if err != nil {
		return nil, fmt.Errorf("pending nonce: %w", err)
	}

	gasPrice := c.gasPrice
	if gasPrice == nil {
		gasPrice = defaultGasPrice
	}

	tx := types.NewTransaction(nonce, to, big.NewInt(0), gasLimit, gasPrice, data)
	signedTx, err := types.SignTx(tx, types.LatestSignerForChainID(c.chainID), c.privateKey)
	if err != nil {
		return nil, fmt.Errorf("sign tx: %w", err)
	}

	if err := rpc.SendTransaction(ctx, signedTx); err != nil {
		return nil, fmt.Errorf("send tx: %w", err)
	}

	return signedTx, nil
}
