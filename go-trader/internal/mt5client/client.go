// Package mt5client is a read-only HTTP GET client for the MT5 bridge.
package mt5client

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const defaultTimeout = 3 * time.Second

// Bar is one bridge candle. Timestamp may arrive as a JSON number.
type Bar struct {
	Timestamp any     `json:"timestamp"`
	Open      float64 `json:"open"`
	High      float64 `json:"high"`
	Low       float64 `json:"low"`
	Close     float64 `json:"close"`
	Volume    float64 `json:"volume"`
}

// Quote is the /api/mt5/quotes payload.
type Quote struct {
	Symbol string   `json:"symbol"`
	Bid    *float64 `json:"bid"`
	Ask    *float64 `json:"ask"`
	Spread *float64 `json:"spread"`
	AgeSec *float64 `json:"age_sec"`
}

// Client talks to the MT5 bridge with GET only.
type Client struct {
	BaseURL    string
	HTTPClient *http.Client
}

// New returns a client with a 3s timeout.
func New(baseURL string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		HTTPClient: &http.Client{
			Timeout: defaultTimeout,
		},
	}
}

func (c *Client) get(path string, query url.Values) ([]byte, error) {
	u := c.BaseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	client := c.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("mt5 GET %s: status %d", path, resp.StatusCode)
	}
	return raw, nil
}

// Bars fetches /api/mt5/bars?symbol=&timeframe=.
func (c *Client) Bars(symbol, timeframe string) ([]Bar, map[string]any, error) {
	q := url.Values{}
	q.Set("symbol", symbol)
	q.Set("timeframe", timeframe)
	raw, err := c.get("/api/mt5/bars", q)
	if err != nil {
		return nil, nil, err
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, nil, err
	}
	var bars []Bar
	if list, ok := payload["bars"].([]any); ok {
		encoded, _ := json.Marshal(list)
		if err := json.Unmarshal(encoded, &bars); err != nil {
			return nil, payload, err
		}
	}
	return bars, payload, nil
}

// Quote fetches /api/mt5/quotes?symbol=.
func (c *Client) Quote(symbol string) (*Quote, error) {
	q := url.Values{}
	q.Set("symbol", symbol)
	raw, err := c.get("/api/mt5/quotes", q)
	if err != nil {
		return nil, err
	}
	var quote Quote
	if err := json.Unmarshal(raw, &quote); err != nil {
		return nil, err
	}
	return &quote, nil
}

// Status fetches /api/mt5/status.
func (c *Client) Status() (map[string]any, error) {
	raw, err := c.get("/api/mt5/status", nil)
	if err != nil {
		return nil, err
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	return payload, nil
}
