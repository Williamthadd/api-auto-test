package k6out

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"time"
)

// Tail reads complete lines appended to path and passes each to fn until
// done is closed, then drains the rest of the file and returns. The file may
// not exist yet when Tail starts (k6 creates it after start-up).
func Tail(ctx context.Context, path string, done <-chan struct{}, poll time.Duration, fn func([]byte)) error {
	var f *os.File
	defer func() {
		if f != nil {
			_ = f.Close()
		}
	}()
	var partial []byte
	buf := make([]byte, 256<<10)
	finished := false

	for {
		if f == nil {
			var err error
			f, err = os.Open(path) //nolint:gosec // path is inside the worker's run dir
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		if f != nil {
			for {
				n, err := f.Read(buf)
				if n > 0 {
					partial = append(partial, buf[:n]...)
					for {
						i := indexByte(partial, '\n')
						if i < 0 {
							break
						}
						fn(partial[:i])
						partial = partial[i+1:]
					}
					// Keep the buffer from pinning a large backing array.
					partial = append([]byte(nil), partial...)
				}
				if errors.Is(err, io.EOF) || n == 0 {
					break
				}
				if err != nil {
					return err
				}
			}
		}
		if finished {
			if len(partial) > 0 {
				fn(partial)
			}
			return nil
		}
		select {
		case <-done:
			finished = true // one more pass to drain
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
}

func indexByte(b []byte, c byte) int {
	for i, x := range b {
		if x == c {
			return i
		}
	}
	return -1
}

// Lines calls fn for every line in r (used for whole files).
func Lines(r io.Reader, fn func([]byte)) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxLineBytes)
	for sc.Scan() {
		fn(sc.Bytes())
	}
	return sc.Err()
}
