package clipboard

import (
	"sync/atomic"
	"testing"
	"time"
)

// Exercise the real Windows listener thread, WM_TIMER scheduling and worker
// delivery using simulated read failures. No clipboard data or user input is
// changed; real lock mutation would interfere with the running desktop apps.
func TestCaptureNativeTimerRecoversAndStops(t *testing.T) {
	post := user32.NewProc("PostMessageW")
	for _, scenario := range []struct {
		name    string
		recover bool
	}{
		{name: "transient contention recovers", recover: true},
		{name: "persistent contention expires"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			entries := make(chan ClipEntry, 8)
			skips := make(chan SkipReason, 8)
			diagnostics := make(chan CaptureDiagnostic, 8)
			watcher := NewWatcher(func(entry ClipEntry) { entries <- entry })
			watcher.SetSkipCallback(func(reason SkipReason) { skips <- reason })
			watcher.SetDiagnosticCallback(func(d CaptureDiagnostic) { diagnostics <- d })
			var reads atomic.Int32
			watcher.readSnapshot = func(sequence uint32) captureReadResult {
				attempt := reads.Add(1)
				if scenario.recover && attempt >= 4 {
					return captureReadResult{sequence: sequence, entry: &ClipEntry{Type: "text", Content: "recovered"}}
				}
				return busySnapshot(sequence)
			}
			if err := watcher.Start(); err != nil {
				t.Fatal(err)
			}
			defer watcher.Stop()
			if ret, _, err := post.Call(watcher.hwnd.Load(), WM_CLIPBOARDUPDATE, 0, 0); ret == 0 {
				t.Fatal(err)
			}
			if scenario.recover {
				select {
				case entry := <-entries:
					if entry.Content != "recovered" {
						t.Fatalf("unexpected capture: %+v", entry)
					}
				case <-time.After(2 * time.Second):
					t.Fatalf("native timer failed to retry: reads=%d skips=%d diagnostics=%d", reads.Load(), len(skips), len(diagnostics))
				}
			} else {
				select {
				case reason := <-skips:
					if reason != SkipReasonBusyClipboard {
						t.Fatalf("unexpected skip: %s", reason)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("native retry timer did not expire")
				}
			}
			select {
			case d := <-diagnostics:
				if d.Recovered != scenario.recover || d.Attempts < 2 {
					t.Fatalf("unexpected diagnostic: %+v", d)
				}
				t.Logf("recovered=%v attempts=%d elapsed_ms=%d", d.Recovered, d.Attempts, d.ElapsedMS)
			default:
				t.Fatal("worker did not deliver a retry diagnostic")
			}
			watcher.Stop()
			if watcher.hwnd.Load() != 0 || len(entries) != 0 || len(skips) != 0 {
				t.Fatal("listener left pending work or duplicate capture results")
			}
		})
	}
}

func TestCaptureNativeShutdownCancelsPendingRetry(t *testing.T) {
	firstRead := make(chan struct{}, 1)
	var reads atomic.Int32
	watcher := NewWatcher(func(ClipEntry) { t.Error("published after shutdown") })
	watcher.readSnapshot = func(sequence uint32) captureReadResult {
		reads.Add(1)
		select {
		case firstRead <- struct{}{}:
		default:
		}
		return busySnapshot(sequence)
	}
	if err := watcher.Start(); err != nil {
		t.Fatal(err)
	}
	defer watcher.Stop()
	user32.NewProc("PostMessageW").Call(watcher.hwnd.Load(), WM_CLIPBOARDUPDATE, 0, 0)
	select {
	case <-firstRead:
	case <-time.After(time.Second):
		t.Fatal("listener did not receive the update")
	}
	done := make(chan struct{})
	go func() { watcher.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("shutdown waited for the retry timer")
	}
	if reads.Load() != 1 || watcher.hwnd.Load() != 0 {
		t.Fatal("shutdown did not cancel pending work")
	}
}
