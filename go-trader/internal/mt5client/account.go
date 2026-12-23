package mt5client

import "encoding/json"

// Account is the GET /api/mt5/account payload.
type Account struct {
	AccountNumber int64            `json:"account_number"`
	Server        string           `json:"server"`
	Balance       float64          `json:"balance"`
	Equity        float64          `json:"equity"`
	Bid           float64          `json:"bid"`
	Ask           float64          `json:"ask"`
	Symbol        string           `json:"symbol"`
	Connected     bool             `json:"connected"`
	LastSync      string           `json:"last_sync"`
	OpenPositions []map[string]any `json:"open_positions"`
	FreeMargin    *float64         `json:"free_margin,omitempty"`
	MarginFree    *float64         `json:"margin_free,omitempty"`
}

// Account fetches /api/mt5/account with GET only.
func (c *Client) Account() (*Account, error) {
	raw, err := c.get("/api/mt5/account", nil)
	if err != nil {
		return nil, err
	}
	var acc Account
	if err := json.Unmarshal(raw, &acc); err != nil {
		return nil, err
	}
	if acc.OpenPositions == nil {
		acc.OpenPositions = []map[string]any{}
	}
	return &acc, nil
}

// FreeMarginValue returns free_margin or margin_free when the bridge supplies it.
func (a *Account) FreeMarginValue() *float64 {
	if a == nil {
		return nil
	}
	if a.FreeMargin != nil {
		return a.FreeMargin
	}
	return a.MarginFree
}
