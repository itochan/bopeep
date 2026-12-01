// Package closed records sessions the user closed from the board in a JSONL file.
package closed

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"time"
)

// Record is one closed session.
type Record struct {
	TS        time.Time `json:"ts"`
	SessionID string    `json:"session_id"`
	CWD       string    `json:"cwd,omitempty"`
	Title     string    `json:"title,omitempty"`
	PRURL     string    `json:"pr_url,omitempty"`
}

func file(stateDir string) string { return filepath.Join(stateDir, "closed.jsonl") }

// Append writes r to closed.jsonl under stateDir, creating the directory if
// needed. The file lock is held only for the write.
func Append(stateDir string, r Record) error {
	line, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("marshal closed record: %w", err)
	}
	line = append(line, '\n')

	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return fmt.Errorf("create state dir: %w", err)
	}
	f, err := os.OpenFile(file(stateDir), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open closed file: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return fmt.Errorf("lock closed file: %w", err)
	}
	_, werr := f.Write(line)
	// Closing the file releases the flock.
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return fmt.Errorf("write closed record: %w", werr)
	}
	return nil
}

// LoadAll reads every record sorted by TS ascending. Malformed lines are
// skipped. A missing file yields no records.
func LoadAll(stateDir string) ([]Record, error) {
	data, err := os.ReadFile(file(stateDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read closed file: %w", err)
	}
	var out []Record
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(nil, len(data)+1)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var r Record
		if json.Unmarshal(line, &r) != nil {
			continue
		}
		out = append(out, r)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("scan closed file: %w", err)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].TS.Before(out[j].TS) })
	return out, nil
}
