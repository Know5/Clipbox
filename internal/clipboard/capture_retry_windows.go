package clipboard

import (
	"errors"
	"syscall"
	"time"
	"unsafe"
)

const (
	clipboardRetryTimerID = 0x4342
	clipboardRetryBudget  = 250 * time.Millisecond
	clipboardRetryDelay   = 15 * time.Millisecond
)

// CaptureDiagnostic contains metadata only, never clipboard bodies or titles.
type CaptureDiagnostic struct {
	Reason    SkipReason
	Stage     string
	Sequence  uint32
	OwnerPID  uint32
	HolderPID uint32
	ErrorCode uint32
	Attempts  int
	ElapsedMS int64
	Recovered bool
}

type captureReadResult struct {
	entry      *ClipEntry
	reason     SkipReason
	sequence   uint32
	retryable  bool
	superseded bool
	diagnostic CaptureDiagnostic
}

// captureSession is confined to the listener thread. Only failed reads arm a
// one-shot timer; the listener can keep processing newer copies while waiting.
type captureSession struct {
	read     func(uint32) captureReadResult
	now      func() time.Time
	schedule func(time.Duration) bool
	cancel   func()
	submit   func(clipboardJob)

	active       bool
	sequence     uint32
	completedSeq uint32
	origin       uintptr
	started      time.Time
	attempts     int
	lastFailure  captureReadResult
}

func (c *captureSession) changed(sequence uint32, origin uintptr) {
	if sequence != 0 && ((c.active && c.sequence == sequence) || c.completedSeq == sequence) {
		return
	}
	c.stop()
	c.active = true
	c.sequence, c.origin = sequence, origin
	c.started, c.attempts = c.now(), 0
	c.lastFailure = captureReadResult{}
	c.attempt()
}

func (c *captureSession) ignore(sequence uint32) {
	c.stop()
	c.completedSeq = sequence
}

func (c *captureSession) stop() {
	if c.cancel != nil {
		c.cancel()
	}
	c.active = false
}

func (c *captureSession) retry() {
	if !c.active {
		return
	}
	c.cancel()
	if c.now().Sub(c.started) >= clipboardRetryBudget {
		c.finish(c.lastFailure)
		return
	}
	c.attempt()
}

func (c *captureSession) attempt() {
	c.attempts++
	result := c.read(c.sequence)
	if result.superseded {
		// The next WM_CLIPBOARDUPDATE captures the newer sequence with its own
		// source window. Never attach that content to this older request.
		c.stop()
		return
	}
	if result.sequence != 0 {
		// Delayed rendering can advance the sequence while we hold the lock.
		// It still belongs to this snapshot; avoid re-reading its notification.
		c.sequence = result.sequence
	}
	if result.retryable {
		c.lastFailure = result
		remaining := clipboardRetryBudget - c.now().Sub(c.started)
		if remaining > 0 {
			delay := min(clipboardRetryDelay*time.Duration(1<<min(c.attempts-1, 2)), remaining)
			if c.schedule(delay) {
				return
			}
		}
	}
	c.finish(result)
}

func (c *captureSession) finish(result captureReadResult) {
	c.stop()
	if !result.retryable {
		c.completedSeq = c.sequence
	}
	job := clipboardJob{entry: result.entry, reason: result.reason}
	if job.entry != nil {
		job.entry.CaptureWindow = c.origin
		job.entry.Timestamp = c.started.UnixMilli()
	}
	if c.lastFailure.reason != "" && (job.entry != nil || result.retryable) {
		diagnostic := c.lastFailure.diagnostic
		diagnostic.Reason = c.lastFailure.reason
		diagnostic.Sequence = c.sequence
		diagnostic.Attempts = c.attempts
		diagnostic.ElapsedMS = c.now().Sub(c.started).Milliseconds()
		diagnostic.Recovered = job.entry != nil
		job.diagnostic = &diagnostic
	} else if result.reason == SkipReasonReadFailed {
		diagnostic := result.diagnostic
		diagnostic.Reason, diagnostic.Sequence = result.reason, c.sequence
		diagnostic.Attempts = c.attempts
		diagnostic.ElapsedMS = c.now().Sub(c.started).Milliseconds()
		job.diagnostic = &diagnostic
	}
	if job.entry != nil || job.reason != "" {
		c.submit(job)
	}
}

func captureReadFailure(reason SkipReason, stage string, err error, retryable bool) captureReadResult {
	var errno syscall.Errno
	_ = errors.As(err, &errno)
	owner, _, _ := procGetClipboardOwner.Call()
	holder, _, _ := procGetOpenClipboardWindow.Call()
	return captureReadResult{
		reason: reason, retryable: retryable,
		diagnostic: CaptureDiagnostic{
			Stage: stage, ErrorCode: uint32(errno),
			OwnerPID: clipboardWindowPID(owner), HolderPID: clipboardWindowPID(holder),
		},
	}
}

func clipboardWindowPID(hwnd uintptr) uint32 {
	if hwnd == 0 {
		return 0
	}
	var pid uint32
	procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return pid
}
