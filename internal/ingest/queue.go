package ingest

import "context"

type urgentFile struct {
	path string
	done chan error
}

// Queue feeds the single ingest worker. Files are processed one at a time, so
// a file somebody is waiting for goes ahead of whatever a scan has found and
// waits for one file at most.
type Queue struct {
	scanned chan string
	urgent  chan urgentFile
}

func NewQueue() *Queue {
	return &Queue{
		scanned: make(chan string),
		urgent:  make(chan urgentFile),
	}
}

// Scanned is the channel the library watcher sends its files to.
func (q *Queue) Scanned() chan<- string {
	return q.scanned
}

// Ingest processes path ahead of scanned files and returns its result.
func (q *Queue) Ingest(ctx context.Context, path string) error {
	// Buffered so the worker never blocks on a caller that gave up.
	file := urgentFile{path: path, done: make(chan error, 1)}
	select {
	case q.urgent <- file:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-file.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Run processes files until ctx is cancelled. process must report the errors
// of scanned files itself; only urgent files have a caller to return them to.
func (q *Queue) Run(ctx context.Context, process func(path string) error) {
	for {
		// select picks at random among ready channels, so urgent files need
		// a look of their own first.
		select {
		case file := <-q.urgent:
			file.done <- process(file.path)
			continue
		default:
		}

		select {
		case <-ctx.Done():
			return
		case file := <-q.urgent:
			file.done <- process(file.path)
		case path := <-q.scanned:
			_ = process(path)
		}
	}
}
