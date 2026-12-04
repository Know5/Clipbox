package clipboard

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCaptureWorkerFinalizesPendingImageBeforePublishing(t *testing.T) {
	file := filepath.Join(t.TempDir(), "pending.dib")
	dib := make([]byte, 44)
	binary.LittleEndian.PutUint32(dib, 40)
	binary.LittleEndian.PutUint32(dib[4:], 1)
	binary.LittleEndian.PutUint32(dib[8:], 1)
	binary.LittleEndian.PutUint16(dib[12:], 1)
	binary.LittleEndian.PutUint16(dib[14:], 24)
	if err := os.WriteFile(file, dib, 0600); err != nil {
		t.Fatal(err)
	}
	var delivered *ClipEntry
	w := NewWatcher(func(entry ClipEntry) { copy := entry; delivered = &copy })
	w.processJob(clipboardJob{entry: &ClipEntry{Type: "image", Content: file, pendingImage: true}})
	if delivered == nil || delivered.pendingImage || delivered.ContentHash == "" || delivered.Thumbnail == "" {
		t.Fatalf("published unfinished image: %+v", delivered)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("worker removed the image before storage could commit")
	}
}

func TestWatcherStartsAndStopsWithoutClipboardMutation(t *testing.T) {
	w := NewWatcher(func(ClipEntry) { t.Error("paused watcher captured data") })
	w.SetCaptureFilter(func(string) bool { return false })
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	if w.hwnd.Load() == 0 {
		t.Fatal("listener window absent")
	}
	done := make(chan struct{})
	go func() { w.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("watcher did not join worker and event thread")
	}
	if w.hwnd.Load() != 0 {
		t.Fatal("listener window not destroyed")
	}
}

func TestCaptureWorkerReportsFailedSpoolWithoutPublishing(t *testing.T) {
	called := false
	w := NewWatcher(func(ClipEntry) { called = true })
	var skipped SkipReason
	w.SetSkipCallback(func(reason SkipReason) { skipped = reason })
	w.processJob(clipboardJob{entry: &ClipEntry{Type: "image", Content: filepath.Join(t.TempDir(), "missing.dib"), pendingImage: true}})
	if called || skipped != SkipReasonReadFailed {
		t.Fatalf("called=%v skipped=%q", called, skipped)
	}
}

func TestCaptureWorkerShutdownReclaimsPendingFiles(t *testing.T) {
	dir := t.TempDir()
	w := NewWatcher(func(ClipEntry) { t.Error("callback after shutdown") })
	w.jobs = make(chan clipboardJob, 3)
	w.workerDone = make(chan struct{})
	var paths []string
	for _, name := range []string{"a.dib", "b.dib", "c.dib"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("pending"), 0600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
		w.enqueueJob(clipboardJob{entry: &ClipEntry{Content: path, pendingImage: true}})
	}
	close(w.stopCh)
	close(w.jobs)
	w.runJobs()
	for _, path := range paths {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("shutdown retained uncommitted image: %s", path)
		}
	}
}
