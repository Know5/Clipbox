package clipboard

import (
	"testing"
	"time"
)

type captureHarness struct {
	session captureSession
	clock   time.Time
	due     time.Time
	jobs    []clipboardJob
	reads   int
	read    func(uint32) captureReadResult
}

func newCaptureHarness(read func(uint32) captureReadResult) *captureHarness {
	h := &captureHarness{clock: time.Unix(100, 0), read: read}
	h.session = captureSession{
		read: func(sequence uint32) captureReadResult { h.reads++; return h.read(sequence) },
		now:  func() time.Time { return h.clock },
		schedule: func(delay time.Duration) bool {
			h.due = h.clock.Add(delay)
			return true
		},
		cancel: func() { h.due = time.Time{} },
		submit: func(job clipboardJob) { h.jobs = append(h.jobs, job) },
	}
	return h
}

func (h *captureHarness) tick(t *testing.T) {
	t.Helper()
	if h.due.IsZero() {
		t.Fatal("no retry scheduled")
	}
	h.clock = h.due
	h.session.retry()
}

func busySnapshot(sequence uint32) captureReadResult {
	return captureReadResult{
		sequence: sequence, reason: SkipReasonBusyClipboard, retryable: true,
		diagnostic: CaptureDiagnostic{Stage: "open", ErrorCode: 5, HolderPID: 1234},
	}
}

func TestCaptureRetriesBusyAndDelayedTextWithoutLosingOrigin(t *testing.T) {
	var calls int
	h := newCaptureHarness(func(sequence uint32) captureReadResult {
		calls++
		switch calls {
		case 1:
			return busySnapshot(sequence)
		case 2:
			return captureReadResult{sequence: sequence, reason: SkipReasonReadFailed, retryable: true,
				diagnostic: CaptureDiagnostic{Stage: "text empty"}}
		default:
			return captureReadResult{sequence: sequence, entry: &ClipEntry{Type: "text", Content: "ready"}}
		}
	})
	started := h.clock
	h.session.changed(40, 1001)
	if h.reads != 1 || len(h.jobs) != 0 {
		t.Fatal("first busy attempt blocked or published a premature failure")
	}
	h.tick(t)
	h.tick(t)
	if len(h.jobs) != 1 || h.jobs[0].reason != "" || h.session.active || !h.due.IsZero() {
		t.Fatalf("unexpected final state: jobs=%+v active=%v due=%v", h.jobs, h.session.active, h.due)
	}
	job := h.jobs[0]
	if job.entry.Content != "ready" || job.entry.CaptureWindow != 1001 || job.entry.Timestamp != started.UnixMilli() {
		t.Fatalf("lost original copy context: %+v", job.entry)
	}
	if job.diagnostic == nil || !job.diagnostic.Recovered || job.diagnostic.Attempts != 3 || job.diagnostic.ElapsedMS != 45 {
		t.Fatalf("missing recovery diagnostic: %+v", job.diagnostic)
	}
}

func TestCaptureContinuousContentionHasBoundedWaitAndOneFailure(t *testing.T) {
	h := newCaptureHarness(busySnapshot)
	started := h.clock
	h.session.changed(50, 1001)
	for h.session.active {
		h.tick(t)
		if h.reads > 10 {
			t.Fatal("unbounded retry loop")
		}
	}
	if h.clock.Sub(started) != clipboardRetryBudget || len(h.jobs) != 1 || h.jobs[0].reason != SkipReasonBusyClipboard {
		t.Fatalf("unexpected retry limit: elapsed=%v jobs=%+v", h.clock.Sub(started), h.jobs)
	}
	d := h.jobs[0].diagnostic
	if d == nil || d.Recovered || d.HolderPID != 1234 || d.ErrorCode != 5 || d.ElapsedMS != 250 {
		t.Fatalf("missing failure metadata: %+v", d)
	}
	h.session.retry()
	if len(h.jobs) != 1 || !h.due.IsZero() {
		t.Fatal("idle retry continued after exhaustion")
	}
}

func TestCaptureNewCopySupersedesPendingRead(t *testing.T) {
	h := newCaptureHarness(func(sequence uint32) captureReadResult {
		if sequence == 60 {
			return busySnapshot(sequence)
		}
		return captureReadResult{sequence: sequence, entry: &ClipEntry{Type: "text", Content: "new copy"}}
	})
	h.session.changed(60, 1001)
	h.clock = h.clock.Add(time.Millisecond)
	h.session.changed(61, 2002)
	h.session.retry() // A timer message queued before KillTimer may still arrive.
	if len(h.jobs) != 1 || h.jobs[0].entry.Content != "new copy" || h.jobs[0].entry.CaptureWindow != 2002 {
		t.Fatalf("stale capture leaked into the new copy: %+v", h.jobs)
	}
	if h.jobs[0].diagnostic != nil || !h.due.IsZero() {
		t.Fatal("new copy inherited an old retry or diagnostic")
	}
}

func TestCaptureDuplicateNotificationsKeepOriginalDeadlineAndSource(t *testing.T) {
	h := newCaptureHarness(busySnapshot)
	h.session.changed(70, 1001)
	started, due := h.session.started, h.due
	h.clock = h.clock.Add(10 * time.Millisecond)
	h.session.changed(70, 2002)
	if h.reads != 1 || h.session.origin != 1001 || h.session.started != started || h.due != due {
		t.Fatal("duplicate notification reset the retry budget or source")
	}
	h.read = func(sequence uint32) captureReadResult {
		return captureReadResult{sequence: sequence + 1, entry: &ClipEntry{Type: "text", Content: "rendered"}}
	}
	h.tick(t)
	h.session.changed(71, 3003) // Delayed rendering emitted another update.
	if h.reads != 2 || len(h.jobs) != 1 {
		t.Fatal("delayed rendering duplicated a completed snapshot")
	}
}

func TestCaptureChangedSequenceDiscardsOldRequestWithoutPublishing(t *testing.T) {
	h := newCaptureHarness(busySnapshot)
	h.session.changed(80, 1001)
	h.read = func(uint32) captureReadResult { return captureReadResult{superseded: true} }
	h.tick(t)
	if h.session.active || len(h.jobs) != 0 || !h.due.IsZero() {
		t.Fatal("superseded clipboard content was captured with its old origin")
	}
}

func TestCapturePrivateOversizedAndUnsupportedContentAreNotRetried(t *testing.T) {
	for _, reason := range []SkipReason{SkipReasonPrivateContent, SkipReasonOversizedText, SkipReasonOversizedImage, SkipReasonUnsupportedType} {
		t.Run(string(reason), func(t *testing.T) {
			h := newCaptureHarness(func(sequence uint32) captureReadResult {
				return captureReadResult{sequence: sequence, reason: reason}
			})
			h.session.changed(90, 1001)
			if h.session.active || !h.due.IsZero() || h.reads != 1 || len(h.jobs) != 1 || h.jobs[0].reason != reason {
				t.Fatalf("terminal result was retried: %+v", h.jobs)
			}
		})
	}
}

func TestCapturePauseAndSelfWriteCancelPendingRetries(t *testing.T) {
	t.Run("pause", func(t *testing.T) {
		h := newCaptureHarness(busySnapshot)
		h.session.changed(100, 1001)
		h.read = func(sequence uint32) captureReadResult { return captureReadResult{sequence: sequence} }
		h.tick(t)
		if h.session.active || len(h.jobs) != 0 || !h.due.IsZero() {
			t.Fatal("paused capture continued reading or published a failure")
		}
	})
	t.Run("self write", func(t *testing.T) {
		h := newCaptureHarness(busySnapshot)
		h.session.changed(100, 1001)
		h.session.ignore(101)
		h.session.retry()
		h.session.changed(101, 2002)
		if h.reads != 1 || h.session.active || len(h.jobs) != 0 || !h.due.IsZero() {
			t.Fatal("captured own write or kept an older retry alive")
		}
	})
}

func TestCaptureShutdownAndTimerFailureCannotLeavePendingWork(t *testing.T) {
	t.Run("shutdown", func(t *testing.T) {
		h := newCaptureHarness(busySnapshot)
		h.session.changed(110, 1001)
		h.session.stop()
		h.session.retry()
		if h.reads != 1 || len(h.jobs) != 0 || !h.due.IsZero() {
			t.Fatal("shutdown left a pending timer")
		}
	})
	t.Run("timer unavailable", func(t *testing.T) {
		h := newCaptureHarness(busySnapshot)
		h.session.schedule = func(time.Duration) bool { return false }
		h.session.changed(110, 1001)
		if h.session.active || len(h.jobs) != 1 || h.jobs[0].reason != SkipReasonBusyClipboard {
			t.Fatal("failed timer silently lost the capture result")
		}
	})
}

func TestCaptureLongSchedulerPauseDoesNotExtendRetryBudget(t *testing.T) {
	h := newCaptureHarness(busySnapshot)
	h.session.changed(120, 1001)
	h.clock = h.clock.Add(2 * time.Second)
	h.session.retry()
	if h.reads != 1 || h.session.active || len(h.jobs) != 1 {
		t.Fatal("late timer started more reads after the retry budget expired")
	}
}
