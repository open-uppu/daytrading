package strategies

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReadNewsSpikeFailOpen(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)
	active, cooldown := ReadNewsSpike(dir, "XAUUSDc", now)
	if active || cooldown != 0 {
		t.Fatalf("missing file should fail open, active=%v cooldown=%d", active, cooldown)
	}
	if err := os.WriteFile(filepath.Join(dir, "x_radar_signal.json"), []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	active, cooldown = ReadNewsSpike(dir, "XAUUSDc", now)
	if active || cooldown != 0 {
		t.Fatal("bad json should fail open")
	}
}

func TestReadNewsSpikePauseAndExpiry(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)
	write := func(expires string, status, severity string) {
		raw := `{
  "expires_at": "` + expires + `",
  "pairs": {
    "XAUUSDc": {"status": "` + status + `", "severity": "` + severity + `", "headline": "rate hike"}
  }
}`
		if err := os.WriteFile(filepath.Join(dir, "x_radar_signal.json"), []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(now.Add(10*time.Minute).Format(time.RFC3339), "pause", "high")
	active, _ := ReadNewsSpike(dir, "XAUUSDc", now)
	if !active {
		t.Fatal("pause/high should be a news spike")
	}
	write(now.Add(-time.Minute).Format(time.RFC3339), "pause", "high")
	active, cooldown := ReadNewsSpike(dir, "XAUUSDc", now)
	if active {
		t.Fatal("expired spike must fail open / inactive")
	}
	if cooldown <= 0 {
		t.Fatal("recently expired spike should report cooldown bars")
	}
	write(now.Add(10*time.Minute).Format(time.RFC3339), "caution", "medium")
	active, _ = ReadNewsSpike(dir, "XAUUSDc", now)
	if active {
		t.Fatal("caution/medium is not a hard news spike")
	}
}
