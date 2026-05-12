package monitor

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rpc"
)

// BlockHeader contains the minimum block information emitted on the channel.
type BlockHeader struct {
	Number    uint64
	Hash      string
	Timestamp time.Time
}

// WSClient maintains a WebSocket connection to an Ethereum node and
// emits new block headers on a channel.
type WSClient struct {
	wsURL  string
	blocks chan BlockHeader
	errs   chan error
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// NewWSClient creates a new WebSocket client.
func NewWSClient(wsURL string) *WSClient {
	ctx, cancel := context.WithCancel(context.Background())
	return &WSClient{
		wsURL:  wsURL,
		blocks: make(chan BlockHeader, 64),
		errs:   make(chan error, 8),
		ctx:    ctx,
		cancel: cancel,
	}
}

// Blocks returns the channel that receives new block headers.
func (c *WSClient) Blocks() <-chan BlockHeader {
	return c.blocks
}

// Errors returns the channel that receives non-fatal errors.
func (c *WSClient) Errors() <-chan error {
	return c.errs
}

// Start begins listening for new block headers with automatic reconnection.
func (c *WSClient) Start() {
	c.wg.Add(1)
	go c.listen()
}

// Stop cancels the subscription and closes the client.
func (c *WSClient) Stop() {
	c.cancel()
	c.wg.Wait()
	close(c.blocks)
	close(c.errs)
}

func (c *WSClient) listen() {
	defer c.wg.Done()

	backoff := time.Second
	const maxBackoff = 60 * time.Second

	for {
		select {
		case <-c.ctx.Done():
			return
		default:
		}

		if err := c.connect(); err != nil {
			select {
			case c.errs <- fmt.Errorf("WebSocket connection failed: %w", err):
			default:
			}

			select {
			case <-c.ctx.Done():
				return
			case <-time.After(backoff):
			}

			backoff = time.Duration(math.Min(float64(backoff*2), float64(maxBackoff)))
			continue
		}

		backoff = time.Second
	}
}

func (c *WSClient) connect() error {
	rpcClient, err := rpc.DialContext(c.ctx, c.wsURL)
	if err != nil {
		return fmt.Errorf("failed to dial WebSocket: %w", err)
	}
	defer rpcClient.Close()

	headCh := make(chan *types.Header)
	sub, err := rpcClient.EthSubscribe(c.ctx, headCh, "newHeads")
	if err != nil {
		return fmt.Errorf("failed to subscribe to newHeads: %w", err)
	}
	defer sub.Unsubscribe()

	for {
		select {
		case <-c.ctx.Done():
			return nil
		case err := <-sub.Err():
			return fmt.Errorf("subscription error: %w", err)
		case header := <-headCh:
			bh := BlockHeader{
				Number:    header.Number.Uint64(),
				Hash:      header.Hash().Hex(),
				Timestamp: time.Unix(int64(header.Time), 0),
			}

			select {
			case c.blocks <- bh:
			case <-c.ctx.Done():
				return nil
			default:
				// Channel full, drop this block to avoid blocking the subscription.
			}
		}
	}
}
