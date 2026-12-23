package guard

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

// Ingestor polls /api/mt5/account on a 500ms ticker and publishes immutable Snapshots.
type Ingestor struct {
	bridgeURL  string
	httpClient *http.Client
	seq        atomic.Uint64
}

func NewIngestor(bridgeURL string) *Ingestor {
	return &Ingestor{
		bridgeURL:  strings.TrimRight(bridgeURL, "/"),
		httpClient: &http.Client{Timeout: 2 * time.Second},
	}
}

func (in *Ingestor) FetchOnce(ctx context.Context, now time.Time) (Snapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, in.bridgeURL+"/api/mt5/account", nil)
	if err != nil {
		return Snapshot{}, err
	}
	resp, err := in.httpClient.Do(req)
	if err != nil {
		return Snapshot{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Snapshot{}, fmt.Errorf("account status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return Snapshot{}, err
	}
	var acc AccountPayload
	if err := json.Unmarshal(raw, &acc); err != nil {
		return Snapshot{}, err
	}

	ageSec := 999.0
	var lastSync time.Time
	if acc.LastSync != "" {
		if t, err := parseBridgeTime(acc.LastSync); err == nil {
			lastSync = t
			ageSec = now.UTC().Sub(t.UTC()).Seconds()
			if ageSec < 0 {
				ageSec = 0
			}
		}
	}
	if !acc.Connected {
		ageSec = 999.0
	}

	// Copy OpenPositions slice so Snapshot is immutable
	posCopy := make([]Position, len(acc.OpenPositions))
	copy(posCopy, acc.OpenPositions)
	acc.OpenPositions = posCopy
	closedCopy := make([]ClosedOrder, len(acc.ClosedOrders))
	copy(closedCopy, acc.ClosedOrders)
	acc.ClosedOrders = closedCopy
	opsCopy := make([]BalanceOp, len(acc.BalanceOps))
	copy(opsCopy, acc.BalanceOps)
	acc.BalanceOps = opsCopy

	return Snapshot{
		Seq:            in.seq.Add(1),
		FetchedAt:      now.UTC(),
		BridgeLastSync: lastSync,
		DataAgeSec:     ageSec,
		Account:        acc,
	}, nil
}

func parseBridgeTime(raw string) (time.Time, error) {
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.999999",
		"2006-01-02T15:04:05",
	} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unparsed timestamp: %s", raw)
}
