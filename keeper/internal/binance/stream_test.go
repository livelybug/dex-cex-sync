package binance

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// TestStreamColdOrStaleCache pins the cold-start/stale-cache failure of
// PriceCache.Prices: an empty cache and an aged cache both report
// ErrNoFreshPrice so processBlock skips the tick instead of quoting on old
// prices.
func TestStreamColdOrStaleCache(t *testing.T) {
	cold := NewPriceCache()
	if _, err := cold.Prices(); !errors.Is(err, ErrNoFreshPrice) {
		t.Errorf("empty cache Prices() error = %v, want ErrNoFreshPrice", err)
	}

	stale := NewPriceCache()
	stale.maxAge = 10 * time.Millisecond
	for _, s := range streamSymbols {
		stale.Set(s, 100.5)
	}
	time.Sleep(20 * time.Millisecond)
	if _, err := stale.Prices(); !errors.Is(err, ErrNoFreshPrice) {
		t.Errorf("aged cache Prices() error = %v, want ErrNoFreshPrice", err)
	}
}

// miniTickerPayload wraps a documented 24hrMiniTicker payload in a combined
// stream event, the shape Binance sends on /stream?streams=.
func miniTickerPayload(stream, symbol, closePrice string) string {
	return fmt.Sprintf(`{"stream":%q,"data":{"e":"24hrMiniTicker","E":1672515782136,"s":%q,"c":%q,"o":"0.0010","h":"0.0025","l":"0.0010","v":"10000","q":"18"}}`,
		stream, symbol, closePrice)
}

// TestStreamCachesDocumentedMiniTicker is the success case: one combined
// WebSocket connection to the three miniTicker streams; the documented
// payload example parsed into the cache under uppercase and pair keys.
func TestStreamCachesDocumentedMiniTicker(t *testing.T) {
	type requestInfo struct{ path, streams string }
	reqCh := make(chan requestInfo, 1)
	done := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqCh <- requestInfo{path: r.URL.Path, streams: r.URL.Query().Get("streams")}
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for _, msg := range []string{
			miniTickerPayload("btcusdt@miniTicker", "BTCUSDT", "0.0025"),
			miniTickerPayload("ethusdt@miniTicker", "ETHUSDT", "1533.14"),
			miniTickerPayload("ethbtc@miniTicker", "ETHBTC", "0.0295"),
		} {
			if err := conn.WriteMessage(websocket.TextMessage, []byte(msg)); err != nil {
				return
			}
		}
		select {
		case <-done:
		case <-r.Context().Done():
		}
	}))
	defer func() {
		close(done)
		ts.CloseClientConnections()
		ts.Close()
	}()

	cache := NewPriceCache()
	stream := NewStream("ws://"+ts.Listener.Addr().String(), cache)
	stream.Start()
	defer stream.Stop()

	want := map[string]float64{
		"BTCUSDT": 0.0025, "ETHUSDT": 1533.14, "ETHBTC": 0.0295,
		"btc_usdt": 0.0025, "eth_usdt": 1533.14,
	}
	var prices map[string]float64
	var lastErr error
	deadline := time.Now().Add(3 * time.Second)
	for {
		prices, lastErr = cache.Prices()
		if lastErr == nil && len(prices) == len(want) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("cache never held all three documented miniTicker prices: last=%v err=%v", prices, lastErr)
		}
		time.Sleep(10 * time.Millisecond)
	}
	for key, wantPrice := range want {
		if prices[key] != wantPrice {
			t.Errorf("prices[%q] = %v, want %v", key, prices[key], wantPrice)
		}
	}

	req := <-reqCh
	if req.path != "/stream" {
		t.Errorf("path = %q, want /stream", req.path)
	}
	if req.streams != "btcusdt@miniTicker/ethusdt@miniTicker/ethbtc@miniTicker" {
		t.Errorf("streams = %q, want btcusdt@miniTicker/ethusdt@miniTicker/ethbtc@miniTicker", req.streams)
	}
}

// TestStreamReconnectsAfterConnectionDrop is the failure case: the first
// connection delivers one ticker and drops; the stream must dial again
// without ever holding two concurrent connections, and the second
// connection's price must land in the cache.
func TestStreamReconnectsAfterConnectionDrop(t *testing.T) {
	var connections, active, maxActive atomic.Int64

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		n := connections.Add(1)
		cur := active.Add(1)
		for {
			prev := maxActive.Load()
			if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer active.Add(-1)

		price := "100.5"
		if n >= 2 {
			price = "200.5"
		}
		for _, msg := range []string{
			miniTickerPayload("btcusdt@miniTicker", "BTCUSDT", price),
			miniTickerPayload("ethusdt@miniTicker", "ETHUSDT", price),
			miniTickerPayload("ethbtc@miniTicker", "ETHBTC", price),
		} {
			if err := conn.WriteMessage(websocket.TextMessage, []byte(msg)); err != nil {
				return
			}
		}
		if n == 1 {
			conn.WriteControl(websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseNormalClosure, "drop"),
				time.Now().Add(time.Second))
			return
		}
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))

	cache := NewPriceCache()
	stream := NewStream("ws://"+ts.Listener.Addr().String(), cache)
	stream.backoff = 20 * time.Millisecond
	stream.Start()
	defer func() {
		stream.Stop()
		ts.CloseClientConnections()
		ts.Close()
	}()

	deadline := time.Now().Add(3 * time.Second)
	for {
		prices, err := cache.Prices()
		if err == nil && prices["BTCUSDT"] == 200.5 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("second connection's price never reached the cache: connections=%d prices=%v err=%v",
				connections.Load(), prices, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := connections.Load(); got != 2 {
		t.Errorf("connections = %d, want 2 (initial + one reconnect)", got)
	}
	if got := maxActive.Load(); got != 1 {
		t.Errorf("max concurrent connections = %d, want 1", got)
	}
}

// TestStreamPongsServerPing pins the keepalive contract: the ping payload
// must come back unchanged in a pong, or Binance disconnects within 1 minute.
func TestStreamPongsServerPing(t *testing.T) {
	pongCh := make(chan string, 1)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		conn.SetPongHandler(func(appData string) error {
			pongCh <- appData
			return nil
		})
		if err := conn.WriteControl(websocket.PingMessage, []byte("keepalive"), time.Now().Add(time.Second)); err != nil {
			return
		}
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer func() {
		ts.CloseClientConnections()
		ts.Close()
	}()

	cache := NewPriceCache()
	stream := NewStream("ws://"+ts.Listener.Addr().String(), cache)
	stream.Start()
	defer stream.Stop()

	select {
	case payload := <-pongCh:
		if payload != "keepalive" {
			t.Errorf("pong payload = %q, want keepalive", payload)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no pong received within 3s")
	}
}
