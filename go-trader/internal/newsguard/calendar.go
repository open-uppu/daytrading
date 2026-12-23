package newsguard

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

const maxCalendarBytes = 4 << 20

// Event is one raw ForexFactory / FairEconomy calendar row.
type Event struct {
	Title    string `json:"title"`
	Country  string `json:"country"`
	Impact   string `json:"impact"`
	Date     string `json:"date"`
	Forecast string `json:"forecast,omitempty"`
	Previous string `json:"previous,omitempty"`
	Actual   string `json:"actual,omitempty"`
}

type parsedEvent struct {
	Event
	When time.Time
}

type cacheFile struct {
	FetchedAtUTC string  `json:"fetched_at_utc"`
	Events       []Event `json:"events"`
}

type mergedWindow struct {
	Start  time.Time
	End    time.Time
	Events []parsedEvent
}

func parseCalendarJSON(raw []byte) ([]Event, time.Time, error) {
	raw = trimBOM(raw)
	if len(raw) == 0 {
		return nil, time.Time{}, fmt.Errorf("empty calendar payload")
	}
	switch raw[0] {
	case '[':
		var events []Event
		if err := json.Unmarshal(raw, &events); err != nil {
			return nil, time.Time{}, fmt.Errorf("bare calendar array: %w", err)
		}
		return events, time.Time{}, nil
	case '{':
		var wrapped cacheFile
		if err := json.Unmarshal(raw, &wrapped); err != nil {
			return nil, time.Time{}, fmt.Errorf("calendar object: %w", err)
		}
		if wrapped.Events == nil {
			return nil, time.Time{}, fmt.Errorf("calendar object missing events")
		}
		var fetched time.Time
		if strings.TrimSpace(wrapped.FetchedAtUTC) != "" {
			t, err := parseEventTime(wrapped.FetchedAtUTC)
			if err != nil {
				return nil, time.Time{}, fmt.Errorf("fetched_at_utc: %w", err)
			}
			fetched = t
		}
		return wrapped.Events, fetched, nil
	default:
		return nil, time.Time{}, fmt.Errorf("calendar JSON must be an object or array")
	}
}

func trimBOM(raw []byte) []byte {
	if len(raw) >= 3 && raw[0] == 0xEF && raw[1] == 0xBB && raw[2] == 0xBF {
		return raw[3:]
	}
	return raw
}

func parseEventTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, fmt.Errorf("empty timestamp")
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("not RFC3339: %q", s)
}

func parseEvents(events []Event) []parsedEvent {
	out := make([]parsedEvent, 0, len(events))
	for _, ev := range events {
		when, err := parseEventTime(ev.Date)
		if err != nil {
			continue
		}
		out = append(out, parsedEvent{Event: ev, When: when})
	}
	return out
}

func isRedNews(ev Event) bool {
	if !strings.EqualFold(strings.TrimSpace(ev.Country), "USD") {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(ev.Impact), "High") {
		return false
	}
	title := strings.ToLower(ev.Title)
	for _, kw := range RedNewsKeywords {
		if strings.Contains(title, strings.ToLower(kw)) {
			return true
		}
	}
	return false
}

func filterRedNews(events []parsedEvent) []parsedEvent {
	out := make([]parsedEvent, 0)
	for _, ev := range events {
		if isRedNews(ev.Event) {
			out = append(out, ev)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].When.Equal(out[j].When) {
			return out[i].Title < out[j].Title
		}
		return out[i].When.Before(out[j].When)
	})
	return out
}

func buildMergedWindows(events []parsedEvent, window time.Duration) []mergedWindow {
	if window <= 0 {
		window = time.Duration(DefaultWindowMin) * time.Minute
	}
	if len(events) == 0 {
		return nil
	}
	raw := make([]mergedWindow, 0, len(events))
	for _, ev := range events {
		raw = append(raw, mergedWindow{
			Start:  ev.When.Add(-window),
			End:    ev.When.Add(window),
			Events: []parsedEvent{ev},
		})
	}
	sort.Slice(raw, func(i, j int) bool {
		if raw[i].Start.Equal(raw[j].Start) {
			return raw[i].End.Before(raw[j].End)
		}
		return raw[i].Start.Before(raw[j].Start)
	})
	merged := []mergedWindow{raw[0]}
	for _, next := range raw[1:] {
		cur := &merged[len(merged)-1]
		// Inclusive windows: touching or overlapping ranges merge.
		if !next.Start.After(cur.End) {
			if next.End.After(cur.End) {
				cur.End = next.End
			}
			cur.Events = append(cur.Events, next.Events...)
			continue
		}
		merged = append(merged, next)
	}
	return merged
}

func windowAt(windows []mergedWindow, now time.Time) (mergedWindow, bool) {
	for _, w := range windows {
		if !now.Before(w.Start) && !now.After(w.End) {
			return w, true
		}
	}
	return mergedWindow{}, false
}

func eventLabel(events []parsedEvent) string {
	if len(events) == 0 {
		return ""
	}
	seen := make(map[string]struct{}, len(events))
	titles := make([]string, 0, len(events))
	for _, ev := range events {
		title := strings.TrimSpace(ev.Title)
		if title == "" {
			continue
		}
		if _, ok := seen[title]; ok {
			continue
		}
		seen[title] = struct{}{}
		titles = append(titles, title)
	}
	return strings.Join(titles, " + ")
}

func fetchCalendar(ctx context.Context, client *http.Client, url string) ([]Event, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if client == nil {
		client = &http.Client{Timeout: DefaultHTTPTimeout}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCalendarBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxCalendarBytes {
		return nil, fmt.Errorf("calendar body exceeds %d bytes", maxCalendarBytes)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("calendar HTTP %d", resp.StatusCode)
	}
	events, _, err := parseCalendarJSON(body)
	if err != nil {
		return nil, err
	}
	return events, nil
}

func nextRedNews(events []parsedEvent, now time.Time) (parsedEvent, bool) {
	for _, ev := range events {
		if !ev.When.Before(now) {
			return ev, true
		}
	}
	return parsedEvent{}, false
}
