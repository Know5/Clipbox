package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"clipbox/internal/clipboard"
	"clipbox/internal/windowutil"
	"github.com/Microsoft/go-winio"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// nativeUI owns presentation state on MyGo's UI thread. The existing App owns
// storage, capture and OS integration; there is no UI subprocess or UI RPC.
type nativeUI struct {
	app                  *App
	win                  *mygo.Window
	ready                chan struct{}
	closing              atomic.Bool
	pendingMu            sync.Mutex
	pendingShow          bool
	pendingSettings      bool
	wg                   sync.WaitGroup
	listener             net.Listener
	clientCount          atomic.Int32
	query                string
	filter               string
	tag                  string
	tagsOpen             bool
	tagsLoading          bool
	tagOptions           []ClipTag
	tagSeq               uint64
	items                []clipboard.ClipEntry
	selected             int
	hoverID              int64
	hoverSince           time.Time
	list                 ui.ListState
	more                 bool
	offset               int
	loading              bool
	dirty                bool
	visible              bool
	detailOpen           bool
	compact              bool
	windowLayout         nativeWindowLayout
	applyingWindowLayout bool
	windowLayoutWrites   chan nativeWindowLayout
	windowLayoutDone     chan struct{}
	settingsOpen         bool
	settingsTab          string
	helpOpen             bool
	settings             AppSettings
	savedSettings        AppSettings
	tools                TextToolsSettings
	hotkey               HotkeyConfig
	hotkeyKey            string
	savedTools           TextToolsSettings
	excludedApps         string
	excludedTitles       string
	status               string
	statusError          bool
	statusUntil          time.Time
	queryCancel          context.CancelFunc
	querySeq             uint64
	detailCancel         context.CancelFunc
	detailSeq            uint64
	detail               clipboard.ClipEntry
	detailText           string
	detailFormat         string
	detailRaw            bool
	previewSpans         []ui.Span
	previewBackground    ui.Color
	detailImage          *ui.Bitmap
	detailMeta           string
	detailLoading        bool
	detailRequestedID    int64
	detailSlots          chan struct{}
	note                 string
	tags                 string
	editing              bool
	deleteID             int64
	clearConfirm         bool
	busy                 bool
	busyTask             string
	toolResult           string
	toolOpen             bool
	focusSearch          bool
	shownAt              time.Time
	lastShowUS           atomic.Int64
	searchMS             float64
	lastSearchUS         atomic.Int64
	idleEpoch            atomic.Uint64
	probe                *nativeFrameProbe
	thumbs               map[int64]*ui.Bitmap
	imageLabels          map[int64]string
	thumbPending         map[int64]bool
	thumbOrder           []int64
	thumbContext         context.Context
	thumbCancel          context.CancelFunc
	thumbSlots           chan struct{}
	themeLight           *ui.Theme
	themeDark            *ui.Theme
}

func runNative(dataDir string, hidden bool) error {
	// The native view keeps only one page and a bounded preview. Keep GC's
	// headroom proportional to that live set rather than the former web host.
	debug.SetMemoryLimit(32 * 1024 * 1024)
	debug.SetGCPercent(40)
	// Two runnable Go workers suffice for one small popup plus capture/SQLite.
	// Avoid per-CPU scheduler and raster buffers scaling with a 32-core host.
	if os.Getenv("GOMAXPROCS") == "" {
		runtime.GOMAXPROCS(min(2, runtime.NumCPU()))
	}
	// This compact, mostly static popup needs no GPU device or texture cache.
	if os.Getenv("MYGO_GPU") == "" {
		_ = os.Setenv("MYGO_GPU", "0")
	}
	path, descriptor, err := userPipe(dataDir)
	if err != nil {
		return err
	}
	listener, err := winio.ListenPipe(path, &winio.PipeConfig{SecurityDescriptor: descriptor, InputBufferSize: 4096, OutputBufferSize: 4096})
	if err != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		method := "__ping"
		if !hidden {
			method = "__show"
		}
		_, err = (&ipcClient{path: path}).request(ctx, method)
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n := &nativeUI{app: NewApp(dataDir, true), ready: make(chan struct{}), listener: listener, filter: "all", selected: -1, dirty: true, detailOpen: true, settingsTab: "general", focusSearch: true, thumbSlots: make(chan struct{}, 2)}
	n.app.native = n
	if hasArg("--isolated") && hasArg("--test-pinned") {
		n.app.windowPinned = true
	}
	n.app.startup(ctx)
	if n.app.store == nil {
		listener.Close()
		return fmt.Errorf("无法打开 ClipBox 数据库")
	}
	n.settings = n.app.GetAppSettings()
	n.loadWindowLayout()
	n.startWindowLayoutWriter()
	n.tools, _ = n.app.GetTextToolsSettings()
	n.hotkey = n.app.GetHotkeySettings()
	n.hotkeyKey = nativeHotkeyKey(n.hotkey.KeyCode)
	n.themeLight, n.themeDark = nativeThemes()
	n.app.logInfof("native backend initialized")
	mygo.App.SetName(appName)
	mygo.App.SetVersion(appVersion)
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.WhenReady(func() {
		n.app.logInfof("native event loop ready")
		n.win = mygo.NewWindow(nativeWindowOptions(n))
		n.win.OnResize(n.windowResized)
		n.app.logInfof("native window created")
		n.win.OnClose(func(e *mygo.CloseEvent) {
			if !n.closing.Load() {
				e.PreventDefault()
				n.hide()
			}
		})
		n.win.OnBlur(func() {
			if hasArg("--isolated") && os.Getenv("CLIPBOX_TEST_NOFOCUS") == "1" {
				return
			}
			if !n.app.GetWindowPinned() && !n.settingsOpen && !n.busy && !n.editing && !n.toolOpen {
				n.hide()
			}
		})
		n.pendingMu.Lock()
		close(n.ready)
		pendingShow, pendingSettings := n.pendingShow, n.pendingSettings
		n.pendingShow, n.pendingSettings = false, false
		n.pendingMu.Unlock()
		n.reload(false)
		n.win.OnReadyToShow(func() {
			if !hidden || pendingShow {
				go n.show(false, pendingSettings)
			} else {
				n.scheduleIdleReclaim()
			}
		})
	})
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { n.closing.Store(true); cancel(); listener.Close() })
	go n.accept()
	err = mygo.App.Run()
	n.closing.Store(true)
	cancel()
	listener.Close()
	n.wg.Wait()
	n.stopWindowLayoutWriter()
	n.app.shutdown(ctx)
	return err
}

func (n *nativeUI) update(fn func()) {
	if n.closing.Load() {
		return
	}
	select {
	case <-n.ready:
		mygo.RunOnMain(func() {
			if !n.closing.Load() {
				fn()
				n.win.Invalidate()
			}
		})
	default:
	}
}

func (n *nativeUI) show(captureTarget, settings bool) {
	n.idleEpoch.Add(1)
	started := time.Now()
	target := uintptr(0)
	if captureTarget {
		target = windowutil.ForegroundWindow()
	}
	n.pendingMu.Lock()
	select {
	case <-n.ready:
		n.pendingMu.Unlock()
	default:
		n.pendingShow = true
		n.pendingSettings = n.pendingSettings || settings
		if target != 0 {
			n.app.mu.Lock()
			n.app.lastTarget = target
			n.app.mu.Unlock()
		}
		n.pendingMu.Unlock()
		return
	}
	n.update(func() {
		if target != 0 && target != n.win.NativeHandle() {
			n.app.mu.Lock()
			n.app.lastTarget = target
			n.app.mu.Unlock()
		}
		n.shownAt = started
		n.visible = true
		if !n.compact && !n.settingsOpen {
			n.detailOpen = true
		}
		n.focusSearch = true
		n.refreshAccent()
		n.app.mu.Lock()
		n.app.windowVisible = true
		n.app.mu.Unlock()
		if settings {
			n.openSettings()
		}
		if n.dirty {
			n.reload(false)
		} else if n.detailOpen && n.detail.ID == 0 {
			n.selectRow(n.selected)
		}
		n.list.ScrollTo(0, ui.Start)
		if os.Getenv("CLIPBOX_TEST_NOFOCUS") != "1" {
			x, y := getCursorPos()
			hwnd := n.win.NativeHandle()
			if w, h, ok := windowutil.WindowSize(hwnd); ok {
				if area, ok := windowutil.MonitorWorkArea(x, y); ok {
					px, py := windowutil.PlaceNearCursor(x, y, w, h, area, 10)
					windowutil.MoveWindow(hwnd, px, py)
				}
			}
		}
		show := n.win.Show
		inactive := hasArg("--isolated") && os.Getenv("CLIPBOX_TEST_NOFOCUS") == "1"
		if inactive {
			show = n.win.ShowInactive
		}
		shown := showNativeWindow(show, n.win.IsVisible)
		if shown && !inactive {
			n.win.Focus()
		}
		if !shown {
			n.visible = false
			n.app.mu.Lock()
			n.app.windowVisible = false
			n.app.mu.Unlock()
			n.app.logErrorf("native window did not become visible")
		}
	})
	n.app.updateTrayState()
}

// The first Win32 ShowWindow honors STARTUPINFO.wShowWindow and may ignore
// SW_SHOW for a hidden process launch. Retry only the ignored first show.
// Keeping this small boundary separate makes the startup behavior testable
// without sending keys, touching the clipboard or requiring a desktop.
func showNativeWindow(show func(), visible func() bool) bool {
	show()
	if visible() {
		return true
	}
	show()
	return visible()
}

func (n *nativeUI) hide() {
	n.update(func() {
		if !n.visible {
			return
		}
		n.visible = false
		n.app.mu.Lock()
		n.app.windowVisible = false
		n.app.mu.Unlock()
		n.win.Hide()
		if n.queryCancel != nil {
			n.queryCancel()
			n.querySeq++
			n.loading = false
		}
		if n.thumbCancel != nil {
			n.thumbCancel()
		}
		if n.detailCancel != nil {
			n.detailCancel()
		}
		n.detailSeq++
		n.detailLoading = false
		n.detailImage = nil
		n.thumbs = nil
		n.dirty = true
		if !n.editing && !n.toolOpen {
			n.detail = clipboard.ClipEntry{}
			n.detailText = ""
			n.previewSpans = nil
			n.detailOpen = false
		}
		n.deleteID = 0
		n.tagsOpen, n.helpOpen = false, false
		n.scheduleIdleReclaim()
	})
	n.app.updateTrayState()
}

func (n *nativeUI) quit() { mygo.App.Quit() }

func (n *nativeUI) event(name string, data ...any) {
	// Storage/settings callers may still hold their locks. Never synchronously
	// wait for a view that can read those same services.
	if n.closing.Load() {
		return
	}
	select {
	case <-n.ready:
	default:
		return
	}
	n.win.Update(func() {
		if n.closing.Load() {
			return
		}
		switch name {
		case "clips:updated", "clips:changed":
			n.dirty = true
			if n.visible && !n.editing && !n.toolOpen && !n.settingsOpen {
				n.reload(false)
			} else {
				n.scheduleIdleReclaim()
			}
		case "settings:updated":
			if !n.settingsOpen {
				n.settings = n.app.GetAppSettings()
			}
		case "clip:skipped":
			if len(data) > 0 {
				if payload, ok := data[0].(map[string]string); ok {
					n.status = payload["message"]
					n.statusError = true
					n.statusUntil = time.Now().Add(8 * time.Second)
				}
			}
		}
	})
}

func (n *nativeUI) reload(reset bool) {
	if reset {
		n.offset = 0
		n.selected = 0
		n.list = ui.ListState{}
	}
	if n.queryCancel != nil {
		n.queryCancel()
	}
	n.hoverID = 0
	if n.detailCancel != nil {
		n.detailCancel()
	}
	n.detailSeq++
	n.detailLoading = false
	if !n.editing && !n.toolOpen {
		n.detail = clipboard.ClipEntry{}
		n.detailText = ""
		n.previewSpans = nil
		n.detailImage = nil
	}
	ctx, cancel := context.WithTimeout(n.app.ctx, 3*time.Second)
	n.queryCancel = cancel
	n.querySeq++
	seq := n.querySeq
	query, kind, tag, offset := n.query, n.filter, n.tag, n.offset
	n.loading = true
	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		defer cancel()
		start := time.Now()
		items, more, err := n.app.store.NativePage(ctx, query, kind, tag, offset)
		elapsed := time.Since(start)
		if ctx.Err() != nil {
			if ctx.Err() == context.DeadlineExceeded {
				n.update(func() {
					if seq == n.querySeq {
						n.loading = false
						n.status = "搜索超时，请缩短关键词或重试"
						n.statusError = true
					}
				})
			}
			return
		}
		n.update(func() {
			if seq != n.querySeq {
				return
			}
			n.loading = false
			if err != nil {
				n.status = err.Error()
				n.statusError = true
				return
			}
			previousID := int64(0)
			if n.selected >= 0 && n.selected < len(n.items) {
				previousID = n.items[n.selected].ID
			}
			n.items, n.more, n.dirty = items, more, false
			if n.thumbCancel != nil {
				n.thumbCancel()
			}
			n.thumbContext, n.thumbCancel = context.WithCancel(n.app.ctx)
			n.thumbs = make(map[int64]*ui.Bitmap)
			n.imageLabels = make(map[int64]string)
			n.thumbPending = make(map[int64]bool)
			n.thumbOrder = nil
			n.searchMS = float64(elapsed.Microseconds()) / 1000
			n.lastSearchUS.Store(elapsed.Microseconds())
			n.selected = 0
			for i := range items {
				if items[i].ID == previousID {
					n.selected = i
					break
				}
			}
			if len(items) == 0 {
				if n.detailCancel != nil {
					n.detailCancel()
				}
				n.detailSeq++
				n.detailLoading = false
				n.selected = -1
				n.detail = clipboard.ClipEntry{}
				n.detailImage = nil
				n.detailText = ""
			} else if n.visible && n.detailOpen && !n.editing && !n.toolOpen {
				n.detail.ID = 0
				n.selectRow(n.selected)
			}
		})
	}()
}

// Only virtualized rows request a decoded image. Two concurrent reads and a
// 24-entry cap keep a page of 50 screenshots from decoding all 50 at once.
func (n *nativeUI) ensureThumbnail(item clipboard.ClipEntry) {
	if n.thumbContext == nil || n.thumbContext.Err() != nil || n.thumbPending[item.ID] {
		return
	}
	if _, ok := n.thumbs[item.ID]; ok {
		return
	}
	if item.Type != "image" && item.SourcePath == "" {
		return
	}
	n.thumbPending[item.ID] = true
	ctx, seq := n.thumbContext, n.querySeq
	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		select {
		case n.thumbSlots <- struct{}{}:
			defer func() { <-n.thumbSlots }()
		case <-ctx.Done():
			return
		}
		if ctx.Err() != nil {
			return
		}
		url, label := item.Thumbnail, ""
		if item.Type == "image" {
			if entry, err := n.app.store.GetNativeDetail(ctx, item.ID); err == nil && entry != nil {
				if meta, ok := readClipImageMeta(entry.Content); ok {
					label = fmt.Sprintf("%d×%d · %.1f MB", meta.Width, meta.Height, float64(meta.Bytes)/(1024*1024))
				}
			}
		} else {
			url, _ = n.app.GetSourceIcon(item.SourcePath)
		}
		var bitmap *ui.Bitmap
		if _, raw, ok := strings.Cut(url, ","); ok && len(raw) < 512*1024 {
			if png, err := base64.StdEncoding.DecodeString(raw); err == nil {
				bitmap, _ = ui.DecodeBitmap(png)
			}
		}
		if ctx.Err() != nil {
			return
		}
		n.update(func() {
			if seq != n.querySeq || ctx.Err() != nil {
				return
			}
			delete(n.thumbPending, item.ID)
			if len(n.thumbOrder) >= 24 {
				old := n.thumbOrder[0]
				n.thumbOrder = n.thumbOrder[1:]
				delete(n.thumbs, old)
				delete(n.imageLabels, old)
			}
			n.thumbs[item.ID] = bitmap
			n.imageLabels[item.ID] = label
			n.thumbOrder = append(n.thumbOrder, item.ID)
		})
	}()
}

func (n *nativeUI) selectRow(index int) {
	if n.editing || n.toolOpen || n.busy {
		return
	}
	if index < 0 || index >= len(n.items) {
		return
	}
	n.selected = index
	if !n.detailOpen {
		return
	}
	id := n.items[index].ID
	if n.detail.ID == id || n.detailLoading && n.detailRequestedID == id {
		return
	}
	if n.detailCancel != nil {
		n.detailCancel()
	}
	ctx, cancel := context.WithCancel(n.app.ctx)
	n.detailCancel = cancel
	n.detailSeq++
	seq := n.detailSeq
	n.detailLoading = true
	n.detailRequestedID = id
	if n.detailSlots == nil {
		n.detailSlots = make(chan struct{}, 1)
	}
	n.detail = clipboard.ClipEntry{}
	n.detailImage = nil
	n.detailText = ""
	n.previewSpans = nil
	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		select {
		case n.detailSlots <- struct{}{}:
			defer func() { <-n.detailSlots }()
		case <-ctx.Done():
			return
		}
		if ctx.Err() != nil {
			return
		}
		entry, err := n.app.store.GetNativeDetail(ctx, id)
		var bitmap *ui.Bitmap
		meta := ""
		if err == nil && entry != nil && entry.Type == "image" {
			bitmap, meta, err = loadNativePreview(*entry)
		}
		if ctx.Err() != nil {
			return
		}
		n.update(func() {
			if seq != n.detailSeq {
				return
			}
			n.detailLoading = false
			if err != nil {
				n.status = err.Error()
				n.statusError = true
			}
			if entry != nil {
				n.detail = *entry
				if entry.Type == "text" {
					n.detailText, n.detailFormat = nativeTextPreview(entry.Content)
				} else {
					n.detailFormat = "图片"
				}
				n.detailRaw = false
				n.note = entry.Note
				n.tags = entry.Tags
			}
			n.detailImage, n.detailMeta = bitmap, meta
		})
	}()
}

func (n *nativeUI) action(label string, work func() error) {
	n.actionResult(label, func() (string, error) { return label + "完成", work() })
}

func (n *nativeUI) actionResult(label string, work func() (string, error)) {
	if n.busy {
		return
	}
	n.busy = true
	n.status = label
	n.statusError = false
	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		message, err := work()
		n.update(func() {
			n.busy = false
			n.status = message
			n.statusError = err != nil
			n.statusUntil = time.Now().Add(8 * time.Second)
			if err != nil {
				n.status = err.Error()
			}
			if n.dirty && n.visible && !n.editing && !n.toolOpen && !n.settingsOpen {
				n.reload(false)
			} else if n.visible && n.detailOpen && n.detail.ID == 0 && !n.detailLoading && !n.settingsOpen {
				n.selectRow(n.selected)
			}
		})
	}()
}

func (n *nativeUI) refreshAccent() {
	hex, err := n.app.GetSystemAccentColor()
	if err != nil || hex == "" {
		return
	}
	for _, theme := range []*ui.Theme{n.themeLight, n.themeDark} {
		accent := ui.Hex(hex)
		theme.Accent = accent
		theme.AccentHover = accent.Mix(ui.Hex("#000000"), .1)
		theme.AccentPressed = accent.Mix(ui.Hex("#000000"), .2)
		if .2126*float64(accent.R)+.7152*float64(accent.G)+.0722*float64(accent.B) > 145 {
			theme.AccentText = ui.Hex("#101010")
		} else {
			theme.AccentText = ui.Hex("#ffffff")
		}
	}
}

func (n *nativeUI) loadTags() {
	n.tagSeq++
	seq := n.tagSeq
	n.tagsLoading = true
	query, filter := n.query, n.filter
	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		tags, err := n.app.GetClipTags(query, filter)
		n.update(func() {
			if seq != n.tagSeq {
				return
			}
			n.tagsLoading = false
			if err != nil {
				n.status = err.Error()
				n.statusError = true
			} else {
				n.tagOptions = tags
			}
		})
	}()
}

// Only single-instance activation is exposed in production. Test diagnostics
// use an explicit isolated instance and a random token, never a public RPC API.
func (n *nativeUI) accept() {
	for {
		conn, err := n.listener.Accept()
		if err != nil {
			return
		}
		if n.clientCount.Add(1) > 8 {
			n.clientCount.Add(-1)
			conn.Close()
			continue
		}
		go func() {
			defer n.clientCount.Add(-1)
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			var req ipcRequest
			if json.NewDecoder(io.LimitReader(conn, 4096)).Decode(&req) != nil {
				return
			}
			if n.closing.Load() {
				return
			}
			var value any = true
			switch req.Method {
			case "__ping":
			case "__show":
				n.show(false, false)
			default:
				if !hasArg("--isolated") || len(os.Getenv("CLIPBOX_ISOLATED_TOKEN")) < 20 || !sameToken(req.Token, os.Getenv("CLIPBOX_ISOLATED_TOKEN")) {
					return
				}
				switch req.Method {
				case "HideWindow":
					n.hide()
				case "QuitApp":
					go n.quit()
				case "GetRuntimeInfo":
					var mem debug.GCStats
					debug.ReadGCStats(&mem)
					n.app.mu.Lock()
					visible := n.app.windowVisible
					n.app.mu.Unlock()
					value = map[string]any{"native": true, "visible": visible, "lastShowUS": n.lastShowUS.Load(), "lastSearchUS": n.lastSearchUS.Load(), "gcCount": mem.NumGC}
					var heap runtime.MemStats
					runtime.ReadMemStats(&heap)
					value.(map[string]any)["goHeapMiB"] = float64(heap.HeapAlloc) / (1024 * 1024)
					value.(map[string]any)["goSysMiB"] = float64(heap.Sys-heap.HeapReleased) / (1024 * 1024)
					mygo.RunOnMain(func() {
						if n.win == nil {
							return
						}
						value.(map[string]any)["hwnd"] = n.win.NativeHandle()
						value.(map[string]any)["windowVisible"] = n.win.IsVisible()
						value.(map[string]any)["bounds"] = n.win.Bounds()
						value.(map[string]any)["compact"] = n.compact
						value.(map[string]any)["resizable"] = n.win.IsResizable()
						value.(map[string]any)["maximized"] = n.win.IsMaximized()
						value.(map[string]any)["windowLayout"] = n.windowLayout
						value.(map[string]any)["busy"] = n.busy
						value.(map[string]any)["status"] = n.status
						value.(map[string]any)["resultCharacters"] = len([]rune(n.toolResult))
					})
				case "__snapshot":
					image, err := n.win.CapturePage()
					if err != nil {
						value = err.Error()
					} else {
						_ = os.WriteFile(filepath.Join(n.app.dataDir, "native-snapshot.png"), image, 0600)
					}
				case "__settings":
					n.show(false, true)
				case "__scenario":
					var scenario nativeScenario
					if len(req.Args) != 1 || json.Unmarshal(req.Args[0], &scenario) != nil {
						return
					}
					value = n.measureScenario(scenario)
				default:
					return
				}
			}
			data, _ := json.Marshal(value)
			_ = json.NewEncoder(conn).Encode(ipcResponse{Value: data})
		}()
	}
}

func nativeFileFilters(filters []fileFilter) []mygo.FileFilter {
	var result []mygo.FileFilter
	for _, f := range filters {
		extensions := strings.Split(strings.ReplaceAll(f.Pattern, "*.", ""), ";")
		result = append(result, mygo.FileFilter{Name: f.DisplayName, Extensions: extensions})
	}
	return result
}
func (n *nativeUI) saveDialog(o fileDialogOptions) (string, error) {
	return mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: n.win, Title: o.Title, DefaultPath: filepath.Join(o.DefaultDirectory, o.DefaultFilename), Filters: nativeFileFilters(o.Filters)})
}
func (n *nativeUI) openDialog(o fileDialogOptions, directory bool) (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: n.win, Title: o.Title, DefaultPath: o.DefaultDirectory, Directory: directory, Filters: nativeFileFilters(o.Filters)})
	if len(paths) > 0 {
		return paths[0], err
	}
	return "", err
}

func limitedText(text string, limit int) string {
	count := 0
	for index := range text {
		if count == limit {
			return text[:index] + "\n\n…预览已截断；复制和导出仍使用完整内容。"
		}
		count++
	}
	return text
}
