package binance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// errNoRetry marks a terminal Binance status (418 IP ban, 429 rate limit):
// retrying makes the ban worse, so FetchPrice returns it immediately.
var errNoRetry = errors.New("not retryable")

// priceResponse represents the Binance ticker price API response.
type priceResponse struct {
	Symbol string `json:"symbol"`
	Price  string `json:"price"`
}

// Client fetches prices from the Binance REST API.
type Client struct {
	baseURL    string
	httpClient *http.Client
	maxRetries int
	retryDelay time.Duration
}

// ClientOption configures a Client.
type ClientOption func(*Client)

// WithBaseURL sets the base URL for the Binance API (useful for testing).
func WithBaseURL(url string) ClientOption {
	return func(c *Client) { c.baseURL = url }
}

// WithHTTPTimeout sets the HTTP client timeout.
func WithHTTPTimeout(d time.Duration) ClientOption {
	return func(c *Client) { c.httpClient.Timeout = d }
}

// WithMaxRetries sets the number of retry attempts for transient failures.
func WithMaxRetries(n int) ClientOption {
	return func(c *Client) { c.maxRetries = n }
}

// WithRetryDelay sets the delay between retry attempts.
func WithRetryDelay(d time.Duration) ClientOption {
	return func(c *Client) { c.retryDelay = d }
}

// NewClient creates a new Binance price client with the given options.
func NewClient(opts ...ClientOption) *Client {
	c := &Client{
		baseURL:    "https://api.binance.com",
		httpClient: &http.Client{Timeout: 5 * time.Second},
		maxRetries: 3,
		retryDelay: 1 * time.Second,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// FetchPrice fetches the current price for the given symbol from Binance.
// It retries on transient failures up to maxRetries times.
func (c *Client) FetchPrice(ctx context.Context, symbol string) (float64, error) {
	var lastErr error
	for attempt := 0; attempt < c.maxRetries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return 0, fmt.Errorf("context cancelled during retry: %w", ctx.Err())
			case <-time.After(c.retryDelay):
			}
		}

		price, err := c.doFetch(ctx, symbol)
		if err == nil {
			return price, nil
		}
		lastErr = err
		if errors.Is(err, errNoRetry) {
			return 0, fmt.Errorf("fetch price for %s: %w", symbol, err)
		}
	}
	return 0, fmt.Errorf("fetch price for %s failed after %d retries: %w", symbol, c.maxRetries, lastErr)
}

func (c *Client) doFetch(ctx context.Context, symbol string) (float64, error) {
	url := fmt.Sprintf("%s/api/v3/ticker/price?symbol=%s", c.baseURL, symbol)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, fmt.Errorf("create request: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("http request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode == http.StatusTeapot || resp.StatusCode == http.StatusTooManyRequests {
			return 0, fmt.Errorf("binance API returned status %d: %s: %w", resp.StatusCode, string(body), errNoRetry)
		}
		return 0, fmt.Errorf("binance API returned status %d: %s", resp.StatusCode, string(body))
	}

	var result priceResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return 0, fmt.Errorf("decode response: %w", err)
	}

	var price float64
	if _, err := fmt.Sscanf(result.Price, "%f", &price); err != nil {
		return 0, fmt.Errorf("parse price %q: %w", result.Price, err)
	}

	return price, nil
}