package ingest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
)

func TestQueue_UrgentFileGoesAheadOfScannedFiles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		queue := NewQueue()
		release := make(chan struct{})
		var order []string
		failure := errors.New("boom")

		go queue.Run(ctx, func(path string) error {
			<-release
			order = append(order, path)
			if path == "urgent" {
				return failure
			}
			return nil
		})
		go func() {
			for _, path := range []string{"scan1", "scan2", "scan3"} {
				queue.Scanned() <- path
			}
		}()
		synctest.Wait() // scan1 is being processed

		result := make(chan error, 1)
		go func() { result <- queue.Ingest(ctx, "urgent") }()
		synctest.Wait()

		close(release)
		if err := <-result; !errors.Is(err, failure) {
			t.Errorf("Ingest error = %v, want the processing error", err)
		}
		synctest.Wait()
		if want := []string{"scan1", "urgent", "scan2", "scan3"}; !slices.Equal(order, want) {
			t.Errorf("order = %v, want %v", order, want)
		}
	})
}

func TestQueue_IngestStopsWaitingWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := NewQueue().Ingest(ctx, "file"); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}
