// Package transcript reads session titles and PR links from Claude Code
// transcript JSONL files. The format is unofficial, so anything unexpected is
// skipped silently.
package transcript

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"sync"
	"time"
)

// maxLineBytes is the longest line that is parsed; longer lines are skipped.
const maxLineBytes = 16 << 20

// PRRef is a pull request linked to a session.
type PRRef struct {
	Repo   string
	Number int
	URL    string
}

// Info is what bopeep takes from a transcript.
type Info struct {
	CustomTitle string
	AITitle     string
	LastPrompt  string
	PRs         []PRRef
}

type cacheEntry struct {
	modTime time.Time
	size    int64
	info    Info
}

// Reader parses transcripts and caches results by path, reusing them while the
// file's modification time and size are unchanged. It is safe for concurrent use.
type Reader struct {
	mu    sync.Mutex
	cache map[string]cacheEntry
}

// NewReader returns an empty Reader.
func NewReader() *Reader {
	return &Reader{cache: map[string]cacheEntry{}}
}

// Read returns the Info for the transcript at path. A missing file yields an
// empty Info and a nil error.
func (r *Reader) Read(path string) (Info, error) {
	f, err := os.Open(path) //nolint:gosec // path is a transcript path supplied by the caller
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Info{}, nil
		}
		return Info{}, err
	}
	defer func() { _ = f.Close() }()

	st, err := f.Stat()
	if err != nil {
		return Info{}, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if e, ok := r.cache[path]; ok && e.size == st.Size() && e.modTime.Equal(st.ModTime()) {
		return e.info, nil
	}

	info, err := parse(f)
	if err != nil {
		return Info{}, err
	}
	r.cache[path] = cacheEntry{modTime: st.ModTime(), size: st.Size(), info: info}
	return info, nil
}

type typeOnly struct {
	Type string `json:"type"`
}

type record struct {
	CustomTitle  string `json:"customTitle"`
	AITitle      string `json:"aiTitle"`
	LastPrompt   string `json:"lastPrompt"`
	PRNumber     int    `json:"prNumber"`
	PRRepository string `json:"prRepository"`
	PRURL        string `json:"prUrl"`
}

func parse(rd io.Reader) (Info, error) {
	var info Info
	seen := map[string]bool{}
	br := bufio.NewReaderSize(rd, 64*1024)
	for {
		line, err := readLine(br)
		if len(line) > 0 {
			apply(&info, seen, line)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return info, nil
			}
			return Info{}, err
		}
	}
}

// readLine returns the next line without its newline. A line longer than
// maxLineBytes is consumed and returned as nil. At the end of input it returns
// the final partial line together with io.EOF.
func readLine(br *bufio.Reader) ([]byte, error) {
	var buf []byte
	tooLong := false
	for {
		chunk, err := br.ReadSlice('\n')
		if !tooLong {
			if len(buf)+len(chunk) > maxLineBytes {
				tooLong = true
				buf = nil
			} else {
				buf = append(buf, chunk...)
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if tooLong {
			return nil, err
		}
		return bytes.TrimRight(buf, "\r\n"), err
	}
}

func apply(info *Info, seen map[string]bool, line []byte) {
	var head typeOnly
	if json.Unmarshal(line, &head) != nil {
		return
	}
	switch head.Type {
	case "custom-title", "ai-title", "last-prompt", "pr-link":
	default:
		return
	}
	var rec record
	if json.Unmarshal(line, &rec) != nil {
		return
	}
	switch head.Type {
	case "custom-title":
		info.CustomTitle = rec.CustomTitle
	case "ai-title":
		info.AITitle = rec.AITitle
	case "last-prompt":
		info.LastPrompt = rec.LastPrompt
	case "pr-link":
		if rec.PRURL == "" || seen[rec.PRURL] {
			return
		}
		seen[rec.PRURL] = true
		info.PRs = append(info.PRs, PRRef{Repo: rec.PRRepository, Number: rec.PRNumber, URL: rec.PRURL})
	}
}
