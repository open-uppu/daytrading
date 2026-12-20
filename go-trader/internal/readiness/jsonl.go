package readiness

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

var specialistSubdirs = map[string]struct{}{
	"xauusd": {}, "btcusd": {}, "ethusd": {}, "xagusd": {}, "gbpusd": {},
	"eurusd": {}, "xptusd": {}, "ukoil": {}, "xngusd": {},
}

// ResolveLogPath matches Python resolve_readiness_log_path.
func ResolveLogPath(journalDir string) string {
	base := filepath.Base(journalDir)
	if _, ok := specialistSubdirs[strings.ToLower(base)]; ok {
		return filepath.Join(filepath.Dir(journalDir), "entry_readiness.jsonl")
	}
	return filepath.Join(journalDir, "entry_readiness.jsonl")
}

// ResolveRadarSignalPath is the sibling x_radar_signal.json of the JSONL log.
func ResolveRadarSignalPath(journalDir string) string {
	return filepath.Join(filepath.Dir(ResolveLogPath(journalDir)), "x_radar_signal.json")
}

func jsonSafe(value any) any {
	switch v := value.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil
		}
		return v
	case float32:
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil
		}
		return f
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			out[k] = jsonSafe(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = jsonSafe(item)
		}
		return out
	case []string:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = item
		}
		return out
	default:
		return value
	}
}

func escapeASCII(raw []byte) []byte {
	var buf bytes.Buffer
	for i := 0; i < len(raw); {
		r, size := utf8.DecodeRune(raw[i:])
		if r == utf8.RuneError && size == 1 {
			buf.WriteByte(raw[i])
			i++
			continue
		}
		if r < 128 {
			buf.WriteByte(byte(r))
		} else if r <= 0xFFFF {
			buf.WriteString(`\u`)
			hex := strconv.FormatUint(uint64(r), 16)
			for len(hex) < 4 {
				hex = "0" + hex
			}
			buf.WriteString(hex)
		} else {
			r1, r2 := utf16.EncodeRune(r)
			buf.WriteString(`\u`)
			h1 := strconv.FormatUint(uint64(r1), 16)
			for len(h1) < 4 {
				h1 = "0" + h1
			}
			buf.WriteString(h1)
			buf.WriteString(`\u`)
			h2 := strconv.FormatUint(uint64(r2), 16)
			for len(h2) < 4 {
				h2 = "0" + h2
			}
			buf.WriteString(h2)
		}
		i += size
	}
	return buf.Bytes()
}

// MarshalJSONL encodes a record with ensure_ascii=True and non-finite -> null.
func MarshalJSONL(record map[string]any) ([]byte, error) {
	safe := jsonSafe(record)
	raw, err := json.Marshal(safe)
	if err != nil {
		return nil, err
	}
	return escapeASCII(raw), nil
}

// AppendJSONL appends one ASCII-escaped JSON object plus newline.
func AppendJSONL(path string, record map[string]any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	line, err := MarshalJSONL(record)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	return err
}
