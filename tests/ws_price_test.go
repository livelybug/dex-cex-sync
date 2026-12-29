package tests

import (
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// Binance Spot WebSocket Streams base endpoint (combined stream URL adds
// /stream?streams=<lowercaseName1>/<lowercaseName2>).
const streamBaseURL = "wss://stream.binance.com:443"

// miniTicker is the payload of a <symbol>@miniTicker stream event.
// Example:
//
//	{"e":"24hrMiniTicker","E":1672515782136,"s":"BNBBTC","c":"0.0025","o":"0.0010","h":"0.0025","l":"0.0010","v":"10000","q":"18"}
type miniTicker struct {
	EventType string `json:"e"`
	EventTime int64  `json:"E"`
	Symbol    string `json:"s"`
	Close     string `json:"c"`
}

// combinedEvent wraps a stream payload on /stream?streams=... connections.
// Example:
//
//	{"stream":"btcusdt@miniTicker","data":{"e":"24hrMiniTicker","E":1672515782136,"s":"BTCUSDT","c":"92000.00000000"}}
type combinedEvent struct {
	Stream string     `json:"stream"`
	Data   miniTicker `json:"data"`
}

// parseMiniTickerPrice parses the last price ("c") of a miniTicker event.
// Input:  Symbol "BNBBTC", Close "0.0025" -> Output: 0.0025, nil
// Input:  Symbol "BNBBTC", Close "oops"   -> Output: 0, error `parse price "oops" for BNBBTC: ...`
func parseMiniTickerPrice(t miniTicker) (float64, error) {
	price, err := strconv.ParseFloat(t.Close, 64)
	if err != nil {
		return 0, fmt.Errorf("parse price %q for %s: %w", t.Close, t.Symbol, err)
	}
	return price, nil
}

// Success case: the documented miniTicker payload example parses to the expected price.
func TestParseMiniTickerPayload(t *testing.T) {
	raw := `{"stream":"bnbusdt@miniTicker","data":{"e":"24hrMiniTicker","E":1672515782136,"s":"BNBBTC","c":"0.0025","o":"0.0010","h":"0.0025","l":"0.0010","v":"10000","q":"18"}}`

	var ev combinedEvent
	if err := json.Unmarshal([]byte(raw), &ev); err != nil {
		t.Fatalf("unmarshal documented payload example: %v", err)
	}
	price, err := parseMiniTickerPrice(ev.Data)
	if err != nil {
		t.Fatalf("parse price: %v", err)
	}
	if ev.Stream != "bnbusdt@miniTicker" || ev.Data.Symbol != "BNBBTC" || price != 0.0025 {
		t.Fatalf("got stream=%q symbol=%q price=%v, want %q %q 0.0025",
			ev.Stream, ev.Data.Symbol, price, "bnbusdt@miniTicker", "BNBBTC")
	}
	t.Logf("payload example parsed: stream=%s symbol=%s price=%s", ev.Stream, ev.Data.Symbol, ev.Data.Close)
}

// Failure case: subscribing to a bad stream surfaces an error instead of hanging.
func TestBadStreamSurfacesError(t *testing.T) {
	url := streamBaseURL + "/stream?streams=notasymbol@miniTicker"
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	conn, resp, err := dialer.Dial(url, nil)
	if err != nil {
		if resp != nil {
			t.Logf("bad stream rejected during dial: %v (HTTP %s)", err, resp.Status)
		} else {
			t.Logf("bad stream dial failed: %v", err)
		}
		return
	}
	defer conn.Close()

	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, msg, err := conn.ReadMessage()
	if err == nil {
		t.Fatalf("bad stream returned a message instead of an error: %s", msg)
	}
	t.Logf("bad stream surfaced error: %v", err)
}

// Live e2e: subscribe to BTCUSDT and ETHUSDT miniTicker streams and print one price per symbol.
func TestBinanceWebSocketLive(t *testing.T) {
	url := streamBaseURL + "/stream?streams=btcusdt@miniTicker/ethusdt@miniTicker"
	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	conn, resp, err := dialer.Dial(url, nil)
	if err != nil {
		if resp != nil {
			t.Fatalf("dial %s: %v (HTTP %s)", url, err, resp.Status)
		}
		t.Fatalf("dial %s: %v", url, err)
	}
	defer conn.Close()

	// gorilla/websocket replies to server ping frames with a pong copy by default.
	conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	seen := map[string]bool{}
	for len(seen) < 2 {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read stream: %v", err)
		}
		var ev combinedEvent
		if err := json.Unmarshal(msg, &ev); err != nil {
			t.Fatalf("decode event %s: %v", msg, err)
		}
		price, err := parseMiniTickerPrice(ev.Data)
		if err != nil {
			t.Fatalf("parse event: %v", err)
		}
		if !seen[ev.Data.Symbol] {
			seen[ev.Data.Symbol] = true
			t.Logf("live %s price=%s (%v) stream=%s", ev.Data.Symbol, ev.Data.Close, price, ev.Stream)
		}
	}
}
