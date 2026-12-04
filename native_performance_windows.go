package main

import (
	"context"
	"fmt"
	"os"
	"runtime/debug"
	"sync"
	"syscall"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

var (
	nativeTrimWorkingSet = syscall.NewLazyDLL("kernel32.dll").NewProc("SetProcessWorkingSetSizeEx")
	nativeDwmFlush       = syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmFlush")
)

// Reclaim only after an idle transition, never on a periodic timer while using
// the list. Keep model values (including drafts), release decoded images and
// SQLite page cache first, then offer cold pages back to Windows. Private
// commit is reported separately from the resident working set.
func (n *nativeUI) scheduleIdleReclaim() {
	if os.Getenv("CLIPBOX_DISABLE_IDLE_TRIM") == "1" {
		return
	}
	epoch := n.idleEpoch.Add(1)
	time.AfterFunc(2500*time.Millisecond, func() {
		if n.closing.Load() || epoch != n.idleEpoch.Load() {
			return
		}
		allowed := false
		mygo.RunOnMain(func() { allowed = !n.closing.Load() && !n.visible && !n.busy && epoch == n.idleEpoch.Load() })
		if !allowed {
			return
		}
		ctx, cancel := context.WithTimeout(n.app.ctx, time.Second)
		_ = n.app.store.ReleaseIdleMemory(ctx)
		cancel()
		debug.FreeOSMemory()
		mygo.RunOnMain(func() {
			if !n.closing.Load() && !n.visible && !n.busy && epoch == n.idleEpoch.Load() {
				_, _, _ = nativeTrimWorkingSet.Call(^uintptr(0), ^uintptr(0), ^uintptr(0), 0)
			}
		})
	})
}

type nativeFrameProbe struct {
	start time.Time
	ready chan struct{}
	once  sync.Once
}

// The probe is created only for isolated acceptance tests. DrawOver runs after
// rasterizing this view, then a UI-loop barrier lets Present finish. DwmFlush
// waits for the compositor. This measures application dispatch-to-composition,
// not the keyboard driver's delivery time or a monitor's physical scan-out.
func (n *nativeUI) frameDrawn() {
	p := n.probe
	if p == nil || n.loading || n.detailLoading {
		return
	}
	n.probe = nil
	go func() {
		mygo.RunOnMain(func() {})
		if os.Getenv("CLIPBOX_NO_COMPOSITION_WAIT") != "1" {
			_, _, _ = nativeDwmFlush.Call()
		}
		p.once.Do(func() { close(p.ready) })
	}()
}

type nativeScenario struct {
	Action string `json:"action"`
	Query  string `json:"query,omitempty"`
	Filter string `json:"filter,omitempty"`
	Index  int    `json:"index,omitempty"`
	Tab    string `json:"tab,omitempty"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

func (n *nativeUI) measureScenario(s nativeScenario) map[string]any {
	result := map[string]any{"action": s.Action}
	if os.Getenv("CLIPBOX_NO_COMPOSITION_WAIT") == "1" {
		result["timingScope"] = "dispatch-to-render-only"
	} else {
		result["timingScope"] = "dispatch-to-compositor"
	}
	p := &nativeFrameProbe{start: time.Now(), ready: make(chan struct{})}
	var actionErr error
	n.update(func() {
		n.probe = p
		switch s.Action {
		case "show":
			n.show(false, false)
		case "list":
			n.settingsOpen = false
			n.closeDetail()
			if !n.compact {
				n.detailOpen = true
			}
			n.query = ""
			n.filter = "all"
			n.tag = ""
			n.reload(true)
			n.show(false, false)
		case "search":
			n.query = s.Query
			if s.Filter != "" {
				n.filter = s.Filter
			}
			n.reload(true)
		case "detail":
			if s.Index < 0 || s.Index >= len(n.items) {
				actionErr = fmt.Errorf("invalid row %d", s.Index)
				break
			}
			n.selected = s.Index
			n.openDetail()
		case "back":
			n.closeDetail()
			n.settingsOpen = false
			if !n.compact {
				n.openDetail()
			}
		case "settings":
			n.openSettings()
			if s.Tab != "" {
				n.settingsTab = s.Tab
			}
		case "scroll":
			n.list.ScrollTo(s.Index, ui.Start)
		case "layout":
			n.toggleLayout()
		case "resize":
			size := boundedNativeWindowSize(nativeWindowSize{s.Width, s.Height}, n.compact)
			n.win.SetSize(size.Width, size.Height)
		case "page":
			n.page(max(0, s.Index) * 50)
		case "ocr":
			if n.detail.Type != "image" {
				actionErr = fmt.Errorf("select an image before OCR")
				break
			}
			n.startTextTool()
		default:
			actionErr = fmt.Errorf("unknown scenario %q", s.Action)
		}
	})
	if actionErr != nil {
		result["error"] = actionErr.Error()
		return result
	}
	select {
	case <-p.ready:
		result["dispatchToFrameMS"] = float64(time.Since(p.start).Microseconds()) / 1000
	case <-time.After(4 * time.Second):
		result["error"] = "frame did not complete within 4s"
	case <-n.app.ctx.Done():
		result["error"] = "application stopped"
	}
	mygo.RunOnMain(func() {
		if n.probe == p {
			n.probe = nil
		}
		result["items"] = len(n.items)
		result["query"] = n.query
		result["loading"] = n.loading
		result["detailLoading"] = n.detailLoading
		result["detailType"] = n.detail.Type
		result["imageLoaded"] = n.detailImage != nil
		result["sqlMS"] = n.searchMS
	})
	return result
}
