package main

import (
	"encoding/json"
	"time"
)

const nativeWindowLayoutKey = "native_window_layout"

type nativeWindowSize struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

type nativeWindowLayout struct {
	Compact bool             `json:"compact"`
	Single  nativeWindowSize `json:"single"`
	Dual    nativeWindowSize `json:"dual"`
}

func defaultNativeWindowLayout() nativeWindowLayout {
	return nativeWindowLayout{
		Single: nativeWindowSize{compactWindowWidth, compactWindowHeight},
		Dual:   nativeWindowSize{defaultWindowWidth, defaultWindowHeight},
	}
}

func nativeWindowLimits(compact bool) (minimum, maximum nativeWindowSize) {
	if compact {
		return nativeWindowSize{360, 440}, nativeWindowSize{600, 760}
	}
	return nativeWindowSize{640, 440}, nativeWindowSize{960, 760}
}

func boundedNativeWindowSize(size nativeWindowSize, compact bool) nativeWindowSize {
	defaults := defaultNativeWindowLayout()
	fallback := defaults.Dual
	if compact {
		fallback = defaults.Single
	}
	if size.Width <= 0 {
		size.Width = fallback.Width
	}
	if size.Height <= 0 {
		size.Height = fallback.Height
	}
	minimum, maximum := nativeWindowLimits(compact)
	return nativeWindowSize{
		Width:  max(minimum.Width, min(size.Width, maximum.Width)),
		Height: max(minimum.Height, min(size.Height, maximum.Height)),
	}
}

func (l nativeWindowLayout) size(compact bool) nativeWindowSize {
	if compact {
		return boundedNativeWindowSize(l.Single, true)
	}
	return boundedNativeWindowSize(l.Dual, false)
}

func readNativeWindowLayout(encoded string) nativeWindowLayout {
	layout := defaultNativeWindowLayout()
	if encoded != "" {
		if json.Unmarshal([]byte(encoded), &layout) != nil {
			return defaultNativeWindowLayout()
		}
	}
	layout.Single = boundedNativeWindowSize(layout.Single, true)
	layout.Dual = boundedNativeWindowSize(layout.Dual, false)
	return layout
}

func (n *nativeUI) loadWindowLayout() {
	encoded, err := n.app.store.GetSetting(nativeWindowLayoutKey)
	if err != nil {
		n.app.logErrorf("load window layout: %v", err)
	}
	n.windowLayout = readNativeWindowLayout(encoded)
	n.compact = n.windowLayout.Compact
	n.detailOpen = !n.compact
}

// The UI thread queues value snapshots. One worker coalesces resize events and
// writes only after a short pause; there is no idle polling or per-frame I/O.
// Closing the queue flushes its final value before the database is closed.
func (n *nativeUI) startWindowLayoutWriter() {
	n.windowLayoutWrites = make(chan nativeWindowLayout, 1)
	n.windowLayoutDone = make(chan struct{})
	go func() {
		defer close(n.windowLayoutDone)
		var pending nativeWindowLayout
		var dirty bool
		var timer *time.Timer
		var tick <-chan time.Time
		flush := func() {
			if !dirty {
				return
			}
			encoded, err := json.Marshal(pending)
			if err == nil {
				err = n.app.store.SetSetting(nativeWindowLayoutKey, string(encoded))
			}
			if err != nil {
				n.app.logErrorf("save window layout: %v", err)
			}
			dirty = false
		}
		for {
			select {
			case layout, ok := <-n.windowLayoutWrites:
				if !ok {
					if timer != nil {
						timer.Stop()
					}
					flush()
					return
				}
				pending, dirty = layout, true
				if timer == nil {
					timer = time.NewTimer(300 * time.Millisecond)
				} else {
					timer.Reset(300 * time.Millisecond)
				}
				tick = timer.C
			case <-tick:
				flush()
				tick = nil
			}
		}
	}()
}

func (n *nativeUI) queueWindowLayoutSave() {
	if n.windowLayoutWrites == nil {
		return
	}
	n.windowLayout.Compact = n.compact
	select {
	case n.windowLayoutWrites <- n.windowLayout:
	default:
		select {
		case <-n.windowLayoutWrites:
		default:
		}
		n.windowLayoutWrites <- n.windowLayout
	}
}

func (n *nativeUI) stopWindowLayoutWriter() {
	if n.windowLayoutWrites == nil {
		return
	}
	close(n.windowLayoutWrites)
	<-n.windowLayoutDone
	n.windowLayoutWrites = nil
}

func (n *nativeUI) rememberWindowSize(width, height int) {
	if n.applyingWindowLayout || width <= 0 || height <= 0 {
		return
	}
	size := boundedNativeWindowSize(nativeWindowSize{width, height}, n.compact)
	previous := &n.windowLayout.Dual
	if n.compact {
		previous = &n.windowLayout.Single
	}
	if *previous == size {
		return
	}
	*previous = size
	n.queueWindowLayoutSave()
}

func (n *nativeUI) windowResized() {
	if n.win == nil || n.closing.Load() || n.applyingWindowLayout || n.win.IsMinimized() {
		return
	}
	n.rememberWindowSize(n.win.Size())
}
