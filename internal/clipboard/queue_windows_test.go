package clipboard

import (
	"strings"
	"testing"
)

func TestCaptureQueueLimitsBytesAndKeepsNewest(t *testing.T) {
	w := &Watcher{jobs: make(chan clipboardJob, 16)}
	// Shared backing data avoids allocating hundreds of MiB in this test;
	// accounting must still include every queued payload.
	payload := strings.Repeat("x", 24*1024*1024)
	for i := 0; i < 10; i++ {
		w.enqueueJob(clipboardJob{entry: &ClipEntry{ID: int64(i), Content: payload}})
	}
	if len(w.jobs) != 2 || w.queuedBytes.Load() != 48*1024*1024 {
		t.Fatalf("queue %d jobs, %d bytes", len(w.jobs), w.queuedBytes.Load())
	}
	for _, want := range []int64{8, 9} {
		job := <-w.jobs
		if job.entry.ID != want {
			t.Fatalf("retained %d, want %d", job.entry.ID, want)
		}
	}
}
