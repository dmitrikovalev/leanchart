package feed

import (
	"bufio"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// Recorder appends every raw feed message, with its receive time, to one
// JSON-lines file per UTC day in Dir (/opt/charts/replay in production, plan
// D5). Each line is {"r":<receive ms>,"m":<the message as received>}. The
// recordings feed REPLAY:* symbols and the demo fallback.
type Recorder struct {
	Dir    string
	Prefix string // file name prefix, e.g. "twelvedata"

	mu   sync.Mutex
	day  string
	f    *os.File
	w    *bufio.Writer
	stop chan struct{}
	done chan struct{}
}

// Start opens the recorder and flushes it every second until Close.
func (r *Recorder) Start() error {
	if err := os.MkdirAll(r.Dir, 0o755); err != nil {
		return err
	}
	r.stop = make(chan struct{})
	r.done = make(chan struct{})
	go func() {
		defer close(r.done)
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-r.stop:
				return
			case <-t.C:
				r.mu.Lock()
				if r.w != nil {
					r.w.Flush()
				}
				r.mu.Unlock()
			}
		}
	}()
	return nil
}

// Write appends one message. Invalid JSON is stored as a JSON string so the
// file stays one valid object per line.
func (r *Recorder) Write(recvMs int64, msg []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	day := time.UnixMilli(recvMs).UTC().Format("2006-01-02")
	if day != r.day || r.w == nil {
		if err := r.rotate(day); err != nil {
			slog.Error("recorder: open", "err", err)
			return
		}
	}
	line := make([]byte, 0, len(msg)+32)
	line = append(line, `{"r":`...)
	line = strconv.AppendInt(line, recvMs, 10)
	line = append(line, `,"m":`...)
	if json.Valid(msg) {
		line = append(line, msg...)
	} else {
		line = strconv.AppendQuote(line, string(msg))
	}
	line = append(line, "}\n"...)
	r.w.Write(line)
}

func (r *Recorder) rotate(day string) error {
	if r.w != nil {
		r.w.Flush()
		r.f.Close()
	}
	name := filepath.Join(r.Dir, r.Prefix+"-"+day+".jsonl")
	f, err := os.OpenFile(name, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		r.w, r.f = nil, nil
		return err
	}
	r.f, r.w, r.day = f, bufio.NewWriterSize(f, 64<<10), day
	return nil
}

// Close flushes and closes the file.
func (r *Recorder) Close() {
	if r.stop != nil {
		close(r.stop)
		<-r.done
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.w != nil {
		r.w.Flush()
		r.f.Close()
		r.w, r.f = nil, nil
	}
}
