package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// newLogger writes to <dir>/agent.log (readable by everyone, by design) with simple size-based rotation.
func newLogger(dir string) (func(string, ...any), func()) {
	_ = os.MkdirAll(dir, 0o755)
	path := filepath.Join(dir, "agent.log")
	var mu sync.Mutex
	var f *os.File
	open := func() {
		f, _ = os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	}
	open()
	logf := func(format string, a ...any) {
		mu.Lock()
		defer mu.Unlock()
		line := fmt.Sprintf("%s %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, a...))
		fmt.Fprint(os.Stderr, line)
		if f == nil {
			return
		}
		if st, err := f.Stat(); err == nil && st.Size() > 2<<20 {
			f.Close()
			_ = os.Rename(path, path+".1")
			open()
		}
		if f != nil {
			f.WriteString(line)
		}
	}
	return logf, func() {
		mu.Lock()
		if f != nil {
			f.Close()
		}
		mu.Unlock()
	}
}
