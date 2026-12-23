package newsguard

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func writeCacheAtomic(path string, fetchedAt time.Time, events []Event) error {
	if path == "" {
		return fmt.Errorf("empty cache path")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	payload := cacheFile{
		FetchedAtUTC: fetchedAt.UTC().Format(time.RFC3339),
		Events:       events,
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(path)
		if err2 := os.Rename(tmp, path); err2 != nil {
			_ = os.Remove(tmp)
			return err2
		}
	}
	return nil
}

func readCacheFile(path string) (fetchedAt time.Time, events []Event, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return time.Time{}, nil, err
	}
	events, fetchedAt, err = parseCalendarJSON(data)
	if err != nil {
		return time.Time{}, nil, err
	}
	if fetchedAt.IsZero() {
		info, statErr := os.Stat(path)
		if statErr != nil {
			return time.Time{}, nil, statErr
		}
		fetchedAt = info.ModTime().UTC()
	}
	return fetchedAt, events, nil
}
