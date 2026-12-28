package binance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// streamSymbols are the Binance Spot symbols the keeper tracks. Stream names
// are lowercase (`btcusdt@miniTicker`); payload `s` is uppercase (`BTCUSDT`).
var streamSymbols = []string{"BTCUSDT", "ETHUSDT", "ETHBTC"}

// ErrNoFreshPrice reports that the stream cache is cold (no sample yet) or
// stale (older than maxAge), so the keeper must skip the tick.
var ErrNoFreshPrice = errors.New("no fresh binance stream price")

// maxPriceAge is the freshness bound on a cached price: miniTicker pushes
// every 1000ms, so 5s tolerates 5 missed pushes.
const maxPriceAge = 5 * time.Second

// PriceCache holds the latest stream price for each tracked symbol.
type PriceCache struct {
	mu      sync.RWMutex
	entries map[string]priceSample
	maxAge  time.Duration
}

type priceSample struct {
	price float64
	at    time.Time
}

// NewPriceCache creates an empty price cache with the default freshness bound.
func NewPriceCache() *PriceCache {
	return &PriceCache{entries: make(map[string]priceSample), maxAge: maxPriceAge}
}

// Set stores price as the latest sample for symbol, stamped now.
// Example: Set("BTCUSDT", 0.0025) then Prices() -> BTCUSDT:0.0025, btc_usdt:0.0025.
func (c *PriceCache) Set(symbol string, price float64) {
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[string]priceSample)
	}
	c.entries[symbol] = priceSample{price: price, at: time.Now()}
	c.mu.Unlock()
}

// Prices returns the latest prices when every tracked symbol has a sample no
// older than maxAge, in the map shape the keeper consumes.
//
// Success: Set("BTCUSDT", 0.0025), Set("ETHUSDT", 1533.14), Set("ETHBTC", 0.0295)
// -> map[BTCUSDT:0.0025 ETHUSDT:1533.14 ETHBTC:0.0295 btc_usdt:0.0025 eth_usdt:1533.14].
// Failure: a cache with no ETHBTC -> ErrNoFreshPrice: ETHBTC age=missing (max 5s);
// an aged BTCUSDT sample -> ErrNoFreshPrice: BTCUSDT age=6s (max 5s).
func (c *PriceCache) Prices() (map[string]float64, error) {
	c.mu.RLock()
	samples := make(map[string]priceSample, len(streamSymbols))
	for _, symbol := range streamSymbols {
		if sample, ok := c.entries[symbol]; ok {
			samples[symbol] = sample
		}
	}
	c.mu.RUnlock()

	now := time.Now()
	for _, symbol := range streamSymbols {
		sample, ok := samples[symbol]
		if !ok {
			return nil, fmt.Errorf("%w: %s age=missing (max %s)", ErrNoFreshPrice, symbol, c.maxAge)
		}
		if age := now.Sub(sample.at); age > c.maxAge {
			return nil, fmt.Errorf("%w: %s age=%s (max %s)", ErrNoFreshPrice, symbol, age, c.maxAge)
		}
	}

	prices := make(map[string]float64, len(streamSymbols)+2)
	for _, symbol := range streamSymbols {
		sample := samples[symbol]
		prices[symbol] = sample.price
		log.Printf("binance stream price: %s=%.8f stream=%s source=miniTicker age=%s",
			symbol, sample.price, strings.ToLower(symbol)+"@miniTicker", now.Sub(sample.at))
		if symbol == "BTCUSDT" || symbol == "ETHUSDT" {
			lower := strings.ToLower(symbol)
			prices[lower[:3]+"_"+lower[3:]] = sample.price
		}
	}
	return prices, nil
}

// miniTicker is the data payload of a <symbol>@miniTicker event. Stream names
// are lowercase (strings.ToLower(symbol)+"@miniTicker") while payload `s` is
// uppercase; `c` is the last price as a string.
//
// Example payload (BNBBTC):
//
//	{"e":"24hrMiniTicker","E":1672515782136,"s":"BNBBTC","c":"0.0025","o":"0.0010","h":"0.0025","l":"0.0010","v":"10000","q":"18"}
type miniTicker struct {
	Symbol string `json:"s"`
	Close  string `json:"c"`
}

// combinedEvent is the wrapper Binance sends on /stream?streams=<streams>.
//
// Example:
//
//	{"stream":"btcusdt@miniTicker","data":{"e":"24hrMiniTicker","E":1672515782136,"s":"BTCUSDT","c":"0.0025",...}}
type combinedEvent struct {
	Stream string     `json:"stream"`
	Data   miniTicker `json:"data"`
}

// streamTimings bound the WebSocket lifecycle: 1000ms miniTicker pushes with
// maxPriceAge freshness, a 20s server ping answered inside readTimeout, and a
// 1s doubling backoff capped at maxBackoff on reconnect.
const (
	readTimeout    = 30 * time.Second
	writeTimeout   = 5 * time.Second
	initialBackoff = 1 * time.Second
	maxBackoff     = 60 * time.Second
)

// errServerShutdown marks Binance's planned-close notice: reconnect at once.
var errServerShutdown = errors.New("binance serverShutdown")

// Stream owns one combined WebSocket connection feeding a PriceCache.
type Stream struct {
	url         string
	cache       *PriceCache
	ctx         context.Context
	cancel      context.CancelFunc
	wg          sync.WaitGroup
	backoff     time.Duration
	readTimeout time.Duration
}

// NewStream builds a combined-stream client for the three miniTicker streams.
// wsBaseURL is the Binance WS base endpoint (tests pass a local ws:// URL).
func NewStream(wsBaseURL string, cache *PriceCache) *Stream {
	names := make([]string, 0, len(streamSymbols))
	for _, symbol := range streamSymbols {
		names = append(names, strings.ToLower(symbol)+"@miniTicker")
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Stream{
		url:         wsBaseURL + "/stream?streams=" + strings.Join(names, "/"),
		cache:       cache,
		ctx:         ctx,
		cancel:      cancel,
		backoff:     initialBackoff,
		readTimeout: readTimeout,
	}
}

// Start launches the single goroutine that owns the connection.
func (s *Stream) Start() {
	s.wg.Add(1)
	go s.listen()
}

// Stop cancels the stream and waits for the connection goroutine to exit.
func (s *Stream) Stop() {
	s.cancel()
	s.wg.Wait()
}

func (s *Stream) listen() {
	defer s.wg.Done()
	for {
		select {
		case <-s.ctx.Done():
			return
		default:
		}

		err := s.connect()
		if s.ctx.Err() != nil {
			return
		}
		if errors.Is(err, errServerShutdown) {
			log.Printf("binance stream serverShutdown; reconnecting now")
			s.backoff = initialBackoff
			continue
		}
		log.Printf("binance stream connection ended: %v; reconnecting in %s", err, s.backoff)
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(s.backoff):
		}
		s.backoff = min(s.backoff*2, maxBackoff)
	}
}

// connect dials the combined stream and reads events until the connection
// ends. Only listen calls it, so there is never more than one connection.
func (s *Stream) connect() error {
	dialer := &websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	conn, _, err := dialer.Dial(s.url, nil)
	if err != nil {
		return fmt.Errorf("dial %s: %w", s.url, err)
	}
	defer conn.Close()
	log.Printf("binance stream connected: %s", s.url)

	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-s.ctx.Done():
			conn.Close()
		case <-done:
		}
	}()

	conn.SetPingHandler(func(appData string) error {
		conn.SetReadDeadline(time.Now().Add(s.readTimeout))
		return conn.WriteControl(websocket.PongMessage, []byte(appData), time.Now().Add(writeTimeout))
	})

	for {
		if err := conn.SetReadDeadline(time.Now().Add(s.readTimeout)); err != nil {
			return fmt.Errorf("set read deadline: %w", err)
		}
		_, msg, err := conn.ReadMessage()
		if err != nil {
			if s.ctx.Err() != nil {
				return nil
			}
			var closeErr *websocket.CloseError
			if errors.As(err, &closeErr) {
				log.Printf("binance stream closed: code=%d text=%q", closeErr.Code, closeErr.Text)
			}
			return fmt.Errorf("read message: %w", err)
		}
		if err := s.handleEvent(msg); err != nil {
			if errors.Is(err, errServerShutdown) {
				return err
			}
			log.Printf("WARN: binance stream event: %v", err)
			continue
		}
		// A connection that delivered at least one event is healthy: reset a
		// grown backoff to the initial delay (tests may inject a smaller one).
		if s.backoff > initialBackoff {
			s.backoff = initialBackoff
		}
	}
}

// handleEvent parses one combined-stream message and stores its price.
//
// Success: {"stream":"btcusdt@miniTicker","data":{"s":"BTCUSDT","c":"0.0025",...}}
// -> cache BTCUSDT=0.0025.
// Failure: `"c":"oops"` -> parse error; the serverShutdown notice -> errServerShutdown.
func (s *Stream) handleEvent(msg []byte) error {
	if bytes.Contains(msg, []byte("serverShutdown")) {
		return errServerShutdown
	}
	var ev combinedEvent
	if err := json.Unmarshal(msg, &ev); err != nil {
		return fmt.Errorf("decode combined event: %w", err)
	}
	symbol := ev.Data.Symbol
	if ev.Stream != strings.ToLower(symbol)+"@miniTicker" || !containsSymbol(symbol) {
		return fmt.Errorf("unexpected stream %q for symbol %q", ev.Stream, symbol)
	}
	price, err := strconv.ParseFloat(ev.Data.Close, 64)
	if err != nil {
		return fmt.Errorf("parse price %q for %s: %w", ev.Data.Close, symbol, err)
	}
	s.cache.Set(symbol, price)
	return nil
}

func containsSymbol(symbol string) bool {
	for _, s := range streamSymbols {
		if s == symbol {
			return true
		}
	}
	return false
}
