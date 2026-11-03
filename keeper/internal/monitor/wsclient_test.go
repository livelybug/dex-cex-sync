package monitor

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// silentNewHeadsServer accepts WebSocket connections, answers the
// eth_subscribe handshake with a subscription id, and then never sends a
// single notification — the shape of a wedged/half-open subscription.
type silentNewHeadsServer struct {
	connections atomic.Int64
}

func (s *silentNewHeadsServer) handler(w http.ResponseWriter, r *http.Request) {
	conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	s.connections.Add(1)

	type rpcMessage struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	for {
		var msg rpcMessage
		if err := conn.ReadJSON(&msg); err != nil {
			return
		}
		if msg.Method != "eth_subscribe" {
			continue
		}
		reply := map[string]any{
			"jsonrpc": "2.0",
			"id":      msg.ID,
			"result":  "0xwedged",
		}
		if err := conn.WriteJSON(reply); err != nil {
			return
		}
		// Handshake done: go silent, never notify.
	}
}

// TestWSClientReconnectsOnSilentSubscription pins the head watchdog: a
// subscription that completes its handshake but never delivers a head must
// produce an error within the watchdog bound and the client must dial again
// (connection count grows) instead of waiting on the dead socket forever.
func TestWSClientReconnectsOnSilentSubscription(t *testing.T) {
	server := &silentNewHeadsServer{}
	ts := httptest.NewServer(http.HandlerFunc(server.handler))
	defer ts.Close()

	c := NewWSClient("ws://" + ts.Listener.Addr().String())
	c.headWatchdog = 150 * time.Millisecond
	c.Start()
	defer c.Stop()

	deadline := time.Now().Add(4 * time.Second)
	sawWatchdog := false
	for !sawWatchdog && time.Now().Before(deadline) {
		select {
		case err := <-c.Errors():
			if err == nil || !strings.Contains(err.Error(), "wedged subscription") {
				t.Fatalf("unexpected WS error: %v", err)
			}
			sawWatchdog = true
		case <-time.After(100 * time.Millisecond):
		}
	}
	if !sawWatchdog {
		t.Fatal("no watchdog error within 4s — silent subscription not detected")
	}

	// After the watchdog fires the listen loop must dial again (1s backoff).
	for server.connections.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if server.connections.Load() < 2 {
		t.Fatalf("client never reconnected: connections=%d", server.connections.Load())
	}

	// Drop the still-open hijacked WebSocket before ts.Close(), which waits
	// for handlers to return (they block in ReadJSON otherwise).
	ts.CloseClientConnections()
}
