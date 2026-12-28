package binance

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestFetchPrice(t *testing.T) {
	tests := []struct {
		name       string
		symbol     string
	 responseBody string
	 statusCode  int
		wantPrice  float64
		wantErr    bool
	}{
		{
			name:       "BTCUSDT success",
			symbol:     "BTCUSDT",
			responseBody: `{"symbol":"BTCUSDT","price":"65000.12000000"}`,
			statusCode:  http.StatusOK,
			wantPrice:   65000.12,
			wantErr:     false,
		},
		{
			name:       "ETHUSDT success",
			symbol:     "ETHUSDT",
			responseBody: `{"symbol":"ETHUSDT","price":"3500.56000000"}`,
			statusCode:  http.StatusOK,
			wantPrice:   3500.56,
			wantErr:     false,
		},
		{
			name:       "server error",
			symbol:     "BTCUSDT",
			responseBody: `{"code":-1121,"msg":"Invalid symbol."}`,
			statusCode:  http.StatusBadRequest,
			wantErr:     true,
		},
		{
			name:       "invalid JSON",
			symbol:     "BTCUSDT",
			responseBody: `not json`,
			statusCode:  http.StatusOK,
			wantErr:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				symbol := r.URL.Query().Get("symbol")
				if symbol != tt.symbol {
					t.Errorf("expected symbol=%s, got symbol=%s", tt.symbol, symbol)
				}
				w.WriteHeader(tt.statusCode)
				w.Write([]byte(tt.responseBody))
			}))
			defer server.Close()

			client := NewClient(WithBaseURL(server.URL))
			price, err := client.FetchPrice(context.Background(), tt.symbol)
			if (err != nil) != tt.wantErr {
				t.Errorf("FetchPrice() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr && price != tt.wantPrice {
				t.Errorf("FetchPrice() = %v, want %v", price, tt.wantPrice)
			}
		})
	}
}

func TestFetchPriceTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(10 * time.Second)
	}))
	defer server.Close()

	client := NewClient(WithBaseURL(server.URL), WithHTTPTimeout(1*time.Second))
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	_, err := client.FetchPrice(ctx, "BTCUSDT")
	if err == nil {
		t.Error("expected timeout error, got nil")
	}
}

func TestFetchPriceRetry(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls < 3 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"symbol":"BTCUSDT","price":"42000.00"}`))
	}))
	defer server.Close()

	client := NewClient(WithBaseURL(server.URL), WithMaxRetries(3), WithRetryDelay(10*time.Millisecond))
	price, err := client.FetchPrice(context.Background(), "BTCUSDT")
	if err != nil {
		t.Fatalf("FetchPrice() error = %v", err)
	}
	if price != 42000.00 {
		t.Errorf("FetchPrice() = %v, want 42000", price)
	}
	if calls != 3 {
		t.Errorf("expected 3 calls, got %d", calls)
	}
}
// TestFetchPriceNoRetryOn418And429 pins the ban guard: 418 (IP ban) and 429
// (rate limit) are terminal, one request each — retrying them only extends
// the ban. Transient failures (5xx) keep their 3-attempt retry.
func TestFetchPriceNoRetryOn418And429(t *testing.T) {
	for _, status := range []int{http.StatusTeapot, http.StatusTooManyRequests} {
		t.Run(fmt.Sprintf("status %d", status), func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.WriteHeader(status)
				fmt.Fprintf(w, `{"code":-1003,"msg":"Way too much request weight used"}`)
			}))
			defer server.Close()

			client := NewClient(WithBaseURL(server.URL), WithMaxRetries(3), WithRetryDelay(10*time.Millisecond))
			_, err := client.FetchPrice(context.Background(), "BTCUSDT")
			if err == nil {
				t.Fatal("FetchPrice() error = nil, want status error")
			}
			if !strings.Contains(err.Error(), strconv.Itoa(status)) {
				t.Errorf("FetchPrice() error = %v, want it to name status %d", err, status)
			}
			if calls != 1 {
				t.Errorf("calls = %d, want 1 (418/429 must not retry)", calls)
			}
		})
	}
}
