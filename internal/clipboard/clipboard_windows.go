package clipboard

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32                            = syscall.NewLazyDLL("user32.dll")
	kernel32                          = syscall.NewLazyDLL("kernel32.dll")
	procAddClipboardFormatListener    = user32.NewProc("AddClipboardFormatListener")
	procRemoveClipboardFormatListener = user32.NewProc("RemoveClipboardFormatListener")
	procCreateWindowEx                = user32.NewProc("CreateWindowExW")
	procDestroyWindow                 = user32.NewProc("DestroyWindow")
	procDefWindowProc                 = user32.NewProc("DefWindowProcW")
	procRegisterClassEx               = user32.NewProc("RegisterClassExW")
	procGetMessage                    = user32.NewProc("GetMessageW")
	procTranslateMessage              = user32.NewProc("TranslateMessage")
	procDispatchMessage               = user32.NewProc("DispatchMessageW")
	procOpenClipboard                 = user32.NewProc("OpenClipboard")
	procCloseClipboard                = user32.NewProc("CloseClipboard")
	procGetClipboardData              = user32.NewProc("GetClipboardData")
	procIsClipboardFormatAvailable    = user32.NewProc("IsClipboardFormatAvailable")
	procSetClipboardData              = user32.NewProc("SetClipboardData")
	procEmptyClipboard                = user32.NewProc("EmptyClipboard")
	procGlobalLock                    = kernel32.NewProc("GlobalLock")
	procGlobalUnlock                  = kernel32.NewProc("GlobalUnlock")
	procGlobalAlloc                   = kernel32.NewProc("GlobalAlloc")
	procGlobalFree                    = kernel32.NewProc("GlobalFree")
	procGlobalSize                    = kernel32.NewProc("GlobalSize")
	procLstrcpy                       = kernel32.NewProc("lstrcpyW")
	procPostThreadMessageW            = user32.NewProc("PostThreadMessageW")
	procGetWindowThreadProcessId      = user32.NewProc("GetWindowThreadProcessId")
	procRegisterClipboardFormat       = user32.NewProc("RegisterClipboardFormatW")
	procGetClipboardSequenceNumber    = user32.NewProc("GetClipboardSequenceNumber")
	procGetForegroundWindow           = user32.NewProc("GetForegroundWindow")
	procGetClipboardOwner             = user32.NewProc("GetClipboardOwner")
	procGetOpenClipboardWindow        = user32.NewProc("GetOpenClipboardWindow")
	procCountClipboardFormats         = user32.NewProc("CountClipboardFormats")
	procSetTimer                      = user32.NewProc("SetTimer")
	procKillTimer                     = user32.NewProc("KillTimer")
)

const (
	CF_UNICODETEXT     = 13
	CF_DIB             = 8
	WM_CLIPBOARDUPDATE = 0x031D
	WM_TIMER           = 0x0113
	WM_QUIT_MSG        = 0x0012
	GMEM_MOVEABLE      = 0x0002
	ERROR_CLASS_EXISTS = 1410
)

type ClipEntry struct {
	ID            int64   `json:"id"`
	Type          string  `json:"type"`
	Content       string  `json:"content"`
	Preview       string  `json:"preview"`
	Thumbnail     string  `json:"thumbnail,omitempty"`
	Timestamp     int64   `json:"timestamp"`
	Pinned        bool    `json:"pinned"`
	SourceApp     string  `json:"sourceApp,omitempty"`
	SourceTitle   string  `json:"sourceTitle,omitempty"`
	SourcePath    string  `json:"sourcePath,omitempty"`
	Note          string  `json:"note,omitempty"`
	Tags          string  `json:"tags,omitempty"`
	ContentHash   string  `json:"-"`
	CaptureWindow uintptr `json:"-"`
	pendingImage  bool
}

type OnClipChangeFunc func(entry ClipEntry)

// imageDir is set during init so the clipboard package knows where to store image files.
var imageDir string

// selfWrite is set to 1 when the app itself is writing to the clipboard,
// so the watcher ignores the next update(s) matching selfWriteSeq.
var (
	selfWrite    int32
	selfWriteSeq uint32
)

// SkipReason 解释为什么一次剪贴板更新没有产生可记录条目。
type SkipReason string

const (
	SkipReasonBusyClipboard   SkipReason = "clipboard busy"
	SkipReasonPrivateContent  SkipReason = "private content"
	SkipReasonOversizedText   SkipReason = "oversized text"
	SkipReasonOversizedImage  SkipReason = "oversized image"
	SkipReasonUnsupportedType SkipReason = "unsupported type"
	SkipReasonReadFailed      SkipReason = "read failed"
)

// OnClipSkipFunc 在跳过一次剪贴板更新时被调用，便于上层给用户可见反馈。
type OnClipSkipFunc func(reason SkipReason)

// SetImageDir configures where DIB image files will be stored.

func SetImageDir(dir string) {
	imageDir = dir
}

// MarkSelfWrite sets a flag so the watcher ignores the next clipboard update(s).
// Call this before programmatically writing to the clipboard.
func MarkSelfWrite() {
	atomic.StoreInt32(&selfWrite, 1)
}

// ClearSelfWrite clears the self-write marker if a programmatic clipboard
// write failed before Windows could emit a clipboard update.
func ClearSelfWrite() {
	atomic.StoreInt32(&selfWrite, 0)
	atomic.StoreUint32(&selfWriteSeq, 0)
}

func clipboardSequenceNumber() uint32 {
	seq, _, _ := procGetClipboardSequenceNumber.Call()
	return uint32(seq)
}

func recordSelfWriteSeq() {
	if atomic.CompareAndSwapInt32(&selfWrite, 1, 0) {
		atomic.StoreUint32(&selfWriteSeq, clipboardSequenceNumber())
	}
}

// PanicLogger is set by the host application to receive panic reports from
// internal goroutines and syscall callbacks. If nil, panics are silently
// recovered.
var PanicLogger func(format string, args ...interface{})

func recoverPanic(name string) {
	if r := recover(); r != nil {
		if PanicLogger != nil {
			PanicLogger("panic in %s: %v", name, r)
		}
	}
}

// Windows 约定的剪贴板隐私格式：密码管理器（1Password、KeePass、Bitwarden 等）
// 复制敏感内容时会附带这些格式，剪贴板管理器应跳过记录。
var privacyFormatsOnce sync.Once
var (
	fmtExcludeMonitor    uintptr // ExcludeClipboardContentFromMonitorProcessing：存在即排除
	fmtCanIncludeHistory uintptr // CanIncludeInClipboardHistory：DWORD 值为 0 表示不进入历史
	fmtViewerIgnore      uintptr // Clipboard Viewer Ignore：旧约定（Ditto 等），存在即排除
)

func registerPrivacyFormats() {
	privacyFormatsOnce.Do(func() {
		fmtExcludeMonitor = registerClipboardFormat("ExcludeClipboardContentFromMonitorProcessing")
		fmtCanIncludeHistory = registerClipboardFormat("CanIncludeInClipboardHistory")
		fmtViewerIgnore = registerClipboardFormat("Clipboard Viewer Ignore")
	})
}

func registerClipboardFormat(name string) uintptr {
	ptr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0
	}
	id, _, _ := procRegisterClipboardFormat.Call(uintptr(unsafe.Pointer(ptr)))
	return id
}

// clipboardMarkedPrivate reports whether the current clipboard content is
// marked by its source app as excluded from history/monitoring.
// Caller must hold the clipboard open.
func clipboardMarkedPrivate() bool {
	registerPrivacyFormats()
	if fmtExcludeMonitor != 0 {
		if ret, _, _ := procIsClipboardFormatAvailable.Call(fmtExcludeMonitor); ret != 0 {
			return true
		}
	}
	if fmtViewerIgnore != 0 {
		if ret, _, _ := procIsClipboardFormatAvailable.Call(fmtViewerIgnore); ret != 0 {
			return true
		}
	}
	if fmtCanIncludeHistory != 0 {
		if ret, _, _ := procIsClipboardFormatAvailable.Call(fmtCanIncludeHistory); ret != 0 {
			if value, ok := readClipboardDword(fmtCanIncludeHistory); ok && value == 0 {
				return true
			}
		}
	}
	return false
}

func readClipboardDword(format uintptr) (uint32, bool) {
	h, _, _ := procGetClipboardData.Call(format)
	if h == 0 {
		return 0, false
	}
	sz, _, _ := procGlobalSize.Call(h)
	if sz < 4 {
		return 0, false
	}
	ptr, _, _ := procGlobalLock.Call(h)
	if ptr == 0 {
		return 0, false
	}
	defer procGlobalUnlock.Call(h)
	data := byteSliceFromPointer(ptr, 4)
	if len(data) < 4 {
		return 0, false
	}
	return uint32(data[0]) | uint32(data[1])<<8 | uint32(data[2])<<16 | uint32(data[3])<<24, true
}

type clipboardJob struct {
	entry      *ClipEntry
	reason     SkipReason
	diagnostic *CaptureDiagnostic
}

type Watcher struct {
	hwnd         atomic.Uintptr
	callback     OnClipChangeFunc
	onSkip       OnClipSkipFunc
	onDiagnostic func(CaptureDiagnostic)
	filter       func(string) bool
	readSnapshot func(uint32) captureReadResult
	capture      captureSession
	jobs         chan clipboardJob
	queuedBytes  atomic.Int64
	workerDone   chan struct{}
	loopDone     chan struct{}
	stopCh       chan struct{}
	stopOnce     sync.Once
	startOnce    sync.Once
}

func NewWatcher(callback OnClipChangeFunc) *Watcher {
	return &Watcher{
		callback: callback,
		stopCh:   make(chan struct{}),
	}
}

// SetSkipCallback 注册跳过原因回调。nil 表示不报告跳过。
func (w *Watcher) SetSkipCallback(callback OnClipSkipFunc) {
	if w == nil {
		return
	}
	w.onSkip = callback
}

func (w *Watcher) SetDiagnosticCallback(callback func(CaptureDiagnostic)) {
	w.onDiagnostic = callback
}

// SetCaptureFilter runs before opening the system clipboard. Pausing capture
// or disabling images therefore avoids reading/allocating their contents.
func (w *Watcher) SetCaptureFilter(filter func(string) bool) {
	w.filter = filter
}

func (w *Watcher) reportSkip(reason SkipReason) {
	if w == nil || w.onSkip == nil {
		return
	}
	w.onSkip(reason)
}

type wndClassEx struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   syscall.Handle
	icon       syscall.Handle
	cursor     syscall.Handle
	background syscall.Handle
	menuName   *uint16
	className  *uint16
	iconSm     syscall.Handle
}

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ x, y int32 }
}

type rawSliceHeader struct {
	data uintptr
	len  int
	cap  int
}

//go:nocheckptr
func byteSliceFromPointer(addr uintptr, length int) []byte {
	if addr == 0 || length <= 0 {
		return nil
	}
	header := rawSliceHeader{data: addr, len: length, cap: length}
	return *(*[]byte)(unsafe.Pointer(&header))
}

//go:nocheckptr
func uint16SliceFromPointer(addr uintptr, length int) []uint16 {
	if addr == 0 || length <= 0 {
		return nil
	}
	header := rawSliceHeader{data: addr, len: length, cap: length}
	return *(*[]uint16)(unsafe.Pointer(&header))
}

var globalWatcher *Watcher

func clipboardWndProc(hwnd uintptr, umsg uint32, wParam, lParam uintptr) uintptr {
	if umsg == WM_CLIPBOARDUPDATE {
		defer recoverPanic("clipboardWndProc")
		seq := clipboardSequenceNumber()
		if (seq != 0 && seq == atomic.LoadUint32(&selfWriteSeq)) || atomic.CompareAndSwapInt32(&selfWrite, 1, 0) {
			if w := globalWatcher; w != nil {
				w.capture.ignore(seq)
			}
			return 0
		}
		if w := globalWatcher; w != nil {
			origin, _, _ := procGetForegroundWindow.Call()
			w.capture.changed(seq, origin)
		}
		return 0
	}
	if umsg == WM_TIMER && wParam == clipboardRetryTimerID {
		defer recoverPanic("clipboard:retry")
		if w := globalWatcher; w != nil {
			w.capture.retry()
		}
		return 0
	}
	ret, _, _ := procDefWindowProc.Call(hwnd, uintptr(umsg), wParam, lParam)
	return ret
}

func (w *Watcher) Start() error {
	var startErr error
	w.startOnce.Do(func() {
		globalWatcher = w
		w.jobs = make(chan clipboardJob, 16)
		w.workerDone = make(chan struct{})
		w.loopDone = make(chan struct{})
		go w.runJobs()
		initCh := make(chan error, 1)
		go w.messageLoop(initCh)

		select {
		case startErr = <-initCh:
		case <-time.After(3 * time.Second):
			startErr = fmt.Errorf("clipboard watcher did not finish startup in time")
		}
	})
	return startErr
}

func (w *Watcher) Stop() {
	w.stopOnce.Do(func() {
		close(w.stopCh)
		if hwnd := w.hwnd.Load(); hwnd != 0 {
			threadID, _, _ := procGetWindowThreadProcessId.Call(hwnd, 0)
			procPostThreadMessageW.Call(threadID, WM_QUIT_MSG, 0, 0)
		}
	})
	// Database shutdown must not race the worker finishing a captured image.
	if w.workerDone != nil {
		<-w.workerDone
	}
	if w.loopDone != nil {
		<-w.loopDone
	}
}

func (w *Watcher) enqueueJob(job clipboardJob) {
	if w.jobs == nil {
		return
	}
	// Count bytes as well as jobs: 16 pending 50 MiB screenshots must never
	// turn a clipboard burst into an 800 MiB resident queue.
	const queueBudget = 64 * 1024 * 1024
	bytes := clipboardJobBytes(job)
	for w.queuedBytes.Load()+bytes > queueBudget {
		select {
		case old := <-w.jobs:
			w.queuedBytes.Add(-clipboardJobBytes(old))
			discardPendingImage(old)
		default:
			discardPendingImage(job)
			return
		}
	}
	w.queuedBytes.Add(bytes)
	select {
	case w.jobs <- job:
	default:
		select {
		case old := <-w.jobs:
			w.queuedBytes.Add(-clipboardJobBytes(old))
			discardPendingImage(old)
		default:
		}
		select {
		case w.jobs <- job:
		default:
			w.queuedBytes.Add(-bytes)
			discardPendingImage(job)
		}
	}
}

func discardPendingImage(job clipboardJob) {
	if job.entry != nil && job.entry.pendingImage && job.entry.Content != "" {
		_ = os.Remove(job.entry.Content)
	}
}

func clipboardJobBytes(job clipboardJob) int64 {
	if job.entry == nil {
		return 0
	}
	return int64(len(job.entry.Content) + len(job.entry.Thumbnail))
}

func (w *Watcher) runJobs() {
	defer close(w.workerDone)
	for job := range w.jobs {
		w.queuedBytes.Add(-clipboardJobBytes(job))
		select {
		case <-w.stopCh:
			discardPendingImage(job)
			for pending := range w.jobs {
				discardPendingImage(pending)
			}
			return
		default:
		}
		w.processJob(job)
	}
}

func (w *Watcher) processJob(job clipboardJob) {
	defer recoverPanic("clipboard:worker")
	if job.diagnostic != nil && w.onDiagnostic != nil {
		w.onDiagnostic(*job.diagnostic)
	}
	if job.entry != nil && w.callback != nil {
		if job.entry.pendingImage {
			if err := finishSpooledImage(job.entry); err != nil {
				discardPendingImage(job)
				w.reportSkip(SkipReasonReadFailed)
				return
			}
			job.entry.pendingImage = false
		}
		w.callback(*job.entry)
	} else if job.reason != "" {
		w.reportSkip(job.reason)
	}
}

func (w *Watcher) messageLoop(initCh chan<- error) {
	defer close(w.loopDone)
	defer close(w.jobs)
	defer recoverPanic("clipboard:messageLoop")
	// Retire this thread with its Windows message queue when the goroutine
	// exits. Unlocking it can leave WM_QUIT for a later watcher on the same
	// recycled Go thread if Stop raced the stopCh check below.
	runtime.LockOSThread()

	className, _ := syscall.UTF16PtrFromString("ClipboxWatcher")

	wcx := wndClassEx{
		wndProc:   syscall.NewCallback(clipboardWndProc),
		className: className,
	}
	wcx.size = uint32(unsafe.Sizeof(wcx))

	ret, _, err := procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wcx)))
	if ret == 0 && err != syscall.Errno(ERROR_CLASS_EXISTS) {
		initCh <- fmt.Errorf("register clipboard watcher window class: %w", callError(err))
		return
	}

	hwnd, _, _ := procCreateWindowEx.Call(
		0, uintptr(unsafe.Pointer(className)), 0,
		0, 0, 0, 0, 0, 0, 0, 0, 0,
	)
	if hwnd == 0 {
		initCh <- fmt.Errorf("create clipboard watcher window: %w", syscall.GetLastError())
		return
	}
	w.hwnd.Store(hwnd)
	defer func() { procRemoveClipboardFormatListener.Call(hwnd); procDestroyWindow.Call(hwnd); w.hwnd.Store(0) }()
	read := w.readSnapshot
	if read == nil {
		read = func(sequence uint32) captureReadResult { return readClipboardJob(w.filter, sequence) }
	}
	w.capture = captureSession{
		read: read,
		now:  time.Now,
		schedule: func(delay time.Duration) bool {
			ret, _, _ := procSetTimer.Call(hwnd, clipboardRetryTimerID, uintptr(max(1, delay.Milliseconds())), 0)
			return ret != 0
		},
		cancel: func() { procKillTimer.Call(hwnd, clipboardRetryTimerID) },
		submit: w.enqueueJob,
	}
	defer w.capture.stop()

	ret, _, err = procAddClipboardFormatListener.Call(hwnd)
	if ret == 0 {
		initCh <- fmt.Errorf("add clipboard format listener: %w", callError(err))
		return
	}
	initCh <- nil

	var m msg
	for {
		select {
		case <-w.stopCh:
			return
		default:
			ret, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(ret) <= 0 {
				return
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
		}
	}
}

func readClipboardJob(filter func(string) bool, sequence uint32) captureReadResult {
	allowText, allowImage := true, true
	if filter != nil {
		allowText, allowImage = filter("text"), filter("image")
	}
	if !allowText && !allowImage {
		return captureReadResult{sequence: sequence}
	}
	return readClipboardSnapshot(allowText, allowImage, sequence)
}

func readClipboardSnapshot(allowText, allowImage bool, sequence uint32) (result captureReadResult) {
	ret, _, err := procOpenClipboard.Call(0)
	if ret == 0 {
		result = captureReadFailure(SkipReasonBusyClipboard, "open", err, true)
		result.sequence = sequence
		return result
	}
	defer procCloseClipboard.Call()
	current := clipboardSequenceNumber()
	if sequence != 0 && current != 0 && sequence != current {
		return captureReadResult{superseded: true}
	}
	// Read the final sequence before releasing the lock. GetClipboardData can
	// cause a source app to render a promised format and advance the sequence.
	defer func() { result.sequence = clipboardSequenceNumber() }()

	// 尊重来源应用的隐私标记（密码管理器等），跳过记录。
	if clipboardMarkedPrivate() {
		return captureReadResult{reason: SkipReasonPrivateContent}
	}

	if ret, _, _ := procIsClipboardFormatAvailable.Call(CF_DIB); ret != 0 {
		if !allowImage {
			return captureReadResult{}
		}
		return spoolClipboardImage()
	}

	if ret, _, _ := procIsClipboardFormatAvailable.Call(CF_UNICODETEXT); ret != 0 {
		if !allowText {
			return captureReadResult{}
		}
		return readTextFromClipboard()
	}

	if count, _, err := procCountClipboardFormats.Call(); count == 0 {
		return captureReadFailure(SkipReasonReadFailed, "formats", err, true)
	}
	return captureReadResult{reason: SkipReasonUnsupportedType}
}
func readTextFromClipboard() captureReadResult {
	h, _, err := procGetClipboardData.Call(CF_UNICODETEXT)
	if h == 0 {
		return captureReadFailure(SkipReasonReadFailed, "text data", err, true)
	}

	// Get the actual size of the global memory block.
	sz, _, err := procGlobalSize.Call(h)
	if sz == 0 {
		return captureReadFailure(SkipReasonReadFailed, "text size", err, true)
	}
	if sz > 10*1024*1024 { // sanity: refuse >10 MB of text
		return captureReadResult{reason: SkipReasonOversizedText}
	}

	ptr, _, err := procGlobalLock.Call(h)
	if ptr == 0 {
		return captureReadFailure(SkipReasonReadFailed, "text lock", err, true)
	}
	defer procGlobalUnlock.Call(h)

	// Use unsafe.Slice instead of a massive [1<<20]uint16 array to avoid
	// creating a huge array type in the compiled binary.
	count := int(sz / 2)
	if count < 1 {
		return captureReadFailure(SkipReasonReadFailed, "text size", nil, true)
	}
	utf16Slice := uint16SliceFromPointer(ptr, count)
	text := syscall.UTF16ToString(utf16Slice)
	if text == "" {
		return captureReadFailure(SkipReasonReadFailed, "text empty", nil, true)
	}

	preview := truncateRunes(text, 200)

	return captureReadResult{entry: &ClipEntry{
		Type:      "text",
		Content:   text,
		Preview:   preview,
		Timestamp: time.Now().UnixMilli(),
	}}
}

func truncateRunes(text string, max int) string {
	if max <= 0 {
		return ""
	}
	count := 0
	for i := range text {
		if count == max {
			return text[:i]
		}
		count++
	}
	return text
}

// DibToThumbnailDataURL converts common 24/32-bit uncompressed DIB data into
// a compact PNG data URL for list previews.
func DibToThumbnailDataURL(dib []byte, maxSide int) (string, error) {
	if maxSide <= 0 {
		maxSide = 160
	}

	info, err := parseDibInfo(dib)
	if err != nil {
		return "", err
	}
	if info.width <= 0 || info.height <= 0 {
		return "", fmt.Errorf("invalid DIB dimensions")
	}
	if info.bitCount != 24 && info.bitCount != 32 {
		return "", fmt.Errorf("unsupported DIB bit depth: %d", info.bitCount)
	}
	if info.compression != 0 && info.compression != 3 {
		return "", fmt.Errorf("unsupported DIB compression: %d", info.compression)
	}

	dstW, dstH := scaledDimensions(info.width, info.height, maxSide)
	img := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	for y := 0; y < dstH; y++ {
		srcY := y * info.height / dstH
		for x := 0; x < dstW; x++ {
			srcX := x * info.width / dstW
			c, ok := dibPixel(dib, info, srcX, srcY)
			if !ok {
				return "", fmt.Errorf("DIB pixel data out of range")
			}
			img.SetRGBA(x, y, c)
		}
	}

	var buf bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := encoder.Encode(&buf, img); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

// LoadDibFromFile reads a DIB file from disk and returns the raw bytes.
func LoadDibFromFile(filePath string) ([]byte, error) {
	return os.ReadFile(filePath)
}

// ── BMP / DIB conversion ────────────────────────────────────────────

type dibInfo struct {
	headerSize  int
	width       int
	height      int
	topDown     bool
	bitCount    uint16
	compression uint32
	pixelOffset int
	rowStride   int
}

func parseDibInfo(dib []byte) (dibInfo, error) {
	return parseDibHeader(dib, int64(len(dib)))
}

func parseDibHeader(dib []byte, size int64) (dibInfo, error) {
	if len(dib) < 40 {
		return dibInfo{}, fmt.Errorf("DIB too small")
	}

	headerSize := int(readU32(dib, 0))
	if headerSize < 40 || int64(headerSize) > size {
		return dibInfo{}, fmt.Errorf("invalid DIB header size")
	}

	width := int(readI32(dib, 4))
	rawHeight := readI32(dib, 8)
	height := int(rawHeight)
	topDown := false
	if height < 0 {
		topDown = true
		height = -height
	}
	if width <= 0 || height <= 0 {
		return dibInfo{}, fmt.Errorf("invalid DIB dimensions")
	}

	bitCount := readU16(dib, 14)
	compression := readU32(dib, 16)
	pixelOffset := headerSize
	clrUsed := uint32(0)
	if len(dib) >= 36 {
		clrUsed = readU32(dib, 32)
	}
	if clrUsed > 0 {
		pixelOffset += int(clrUsed * 4)
	} else if bitCount <= 8 {
		pixelOffset += int((1 << bitCount) * 4)
	} else if compression == 3 && headerSize == 40 {
		pixelOffset += 12
	}

	bytesPerPixel := int(bitCount / 8)
	if bytesPerPixel <= 0 {
		return dibInfo{}, fmt.Errorf("invalid DIB bit depth")
	}
	rowStride := ((width*bytesPerPixel + 3) / 4) * 4
	if pixelOffset < 0 || int64(pixelOffset) > size || rowStride <= 0 || int64(rowStride) > size-int64(pixelOffset) || int64(height) > (size-int64(pixelOffset))/int64(rowStride) {
		return dibInfo{}, fmt.Errorf("DIB pixel data truncated")
	}

	return dibInfo{
		headerSize:  headerSize,
		width:       width,
		height:      height,
		topDown:     topDown,
		bitCount:    bitCount,
		compression: compression,
		pixelOffset: pixelOffset,
		rowStride:   rowStride,
	}, nil
}

func readPreviewableDIBHeader(source io.ReaderAt, size int64, maxSide int) (dibInfo, error) {
	var header [124]byte
	n, _ := source.ReadAt(header[:], 0)
	info, err := parseDibHeader(header[:n], size)
	if err != nil {
		return dibInfo{}, err
	}
	if (info.bitCount != 24 && info.bitCount != 32) || (info.compression != 0 && info.compression != 3) || maxSide < 1 || maxSide > 2048 || size > 50*1024*1024 {
		return dibInfo{}, fmt.Errorf("unsupported preview format")
	}
	return info, nil
}

// DIBPreview samples only the rows needed by a bounded detail preview. A 4K
// source stays on disk instead of being read into a full-resolution buffer.
func DIBPreview(source io.ReaderAt, size int64, maxSide int) (*image.RGBA, error) {
	info, err := readPreviewableDIBHeader(source, size, maxSide)
	if err != nil {
		return nil, err
	}
	width, height := scaledDimensions(info.width, info.height, maxSide)
	preview := image.NewRGBA(image.Rect(0, 0, width, height))
	row := make([]byte, info.rowStride)
	bytesPerPixel := int(info.bitCount / 8)
	for y := 0; y < height; y++ {
		sourceY := y * info.height / height
		if !info.topDown {
			sourceY = info.height - 1 - sourceY
		}
		if _, err := source.ReadAt(row, int64(info.pixelOffset+sourceY*info.rowStride)); err != nil {
			return nil, err
		}
		for x := 0; x < width; x++ {
			sourceX := x * info.width / width * bytesPerPixel
			destination := y*preview.Stride + x*4
			preview.Pix[destination] = row[sourceX+2]
			preview.Pix[destination+1] = row[sourceX+1]
			preview.Pix[destination+2] = row[sourceX]
			alpha := byte(255)
			if bytesPerPixel == 4 && row[sourceX+3] != 0 {
				alpha = row[sourceX+3]
			}
			preview.Pix[destination+3] = alpha
		}
	}
	return preview, nil
}

// DIBGrayPreview reads only the source rows needed by Windows OCR, without
// allocating the full DIB or a second RGBA image. Grayscale needs one byte
// per pixel instead of four; OCR does not use the color channels.
func DIBGrayPreview(source io.ReaderAt, size int64, maxSide int) (*image.Gray, bool, error) {
	info, err := readPreviewableDIBHeader(source, size, maxSide)
	if err != nil {
		return nil, false, err
	}
	w, h := scaledDimensions(info.width, info.height, maxSide)
	gray := image.NewGray(image.Rect(0, 0, w, h))
	row := make([]byte, info.rowStride)
	bpp := int(info.bitCount / 8)
	for y := 0; y < h; y++ {
		sy := y * info.height / h
		if !info.topDown {
			sy = info.height - 1 - sy
		}
		if _, err := source.ReadAt(row, int64(info.pixelOffset+sy*info.rowStride)); err != nil {
			return nil, false, err
		}
		for x := 0; x < w; x++ {
			sx := x * info.width / w * bpp
			gray.Pix[y*gray.Stride+x] = byte((uint32(row[sx+2])*77 + uint32(row[sx+1])*150 + uint32(row[sx])*29 + 128) >> 8)
		}
	}
	return gray, w != info.width || h != info.height, nil
}

func readU16(data []byte, offset int) uint16 {
	return uint16(data[offset]) | uint16(data[offset+1])<<8
}

// DibDimensions returns the pixel width and height stored in a DIB's
// BITMAPINFOHEADER. A negative biHeight (top-down DIB) is reported as its
// absolute value. ok is false when the header is too short or the dimensions
// are not positive.
func DibDimensions(dib []byte) (width, height int, ok bool) {
	if len(dib) < 12 {
		return 0, 0, false
	}
	width = int(readI32(dib, 4))
	height = int(readI32(dib, 8))
	if height < 0 {
		height = -height
	}
	if width <= 0 || height <= 0 {
		return 0, 0, false
	}
	return width, height, true
}

func readU32(data []byte, offset int) uint32 {
	return uint32(data[offset]) |
		uint32(data[offset+1])<<8 |
		uint32(data[offset+2])<<16 |
		uint32(data[offset+3])<<24
}

func readI32(data []byte, offset int) int32 {
	return int32(readU32(data, offset))
}

func scaledDimensions(width, height, maxSide int) (int, int) {
	if width <= maxSide && height <= maxSide {
		return width, height
	}
	if width >= height {
		dstW := maxSide
		dstH := height * maxSide / width
		if dstH < 1 {
			dstH = 1
		}
		return dstW, dstH
	}
	dstH := maxSide
	dstW := width * maxSide / height
	if dstW < 1 {
		dstW = 1
	}
	return dstW, dstH
}

func dibPixel(dib []byte, info dibInfo, x, y int) (color.RGBA, bool) {
	if x < 0 || x >= info.width || y < 0 || y >= info.height {
		return color.RGBA{}, false
	}
	fileY := y
	if !info.topDown {
		fileY = info.height - 1 - y
	}

	bytesPerPixel := int(info.bitCount / 8)
	offset := info.pixelOffset + fileY*info.rowStride + x*bytesPerPixel
	if offset < 0 || offset+bytesPerPixel > len(dib) {
		return color.RGBA{}, false
	}

	b := dib[offset]
	g := dib[offset+1]
	r := dib[offset+2]
	a := uint8(255)
	if info.bitCount == 32 {
		a = dib[offset+3]
		if a == 0 {
			a = 255
		}
	}
	return color.RGBA{R: r, G: g, B: b, A: a}, true
}

func dibToBmp(dib []byte) []byte {
	header, err := BMPFileHeader(dib, int64(len(dib)))
	if err != nil {
		return nil
	}
	bmp := make([]byte, len(dib)+14)
	copy(bmp, header[:])
	copy(bmp[14:], dib)
	return bmp
}

// BMPFileHeader only needs the first bytes of a DIB, so stored image files
// can be served without loading and rewrapping their pixel data in memory.
func BMPFileHeader(dib []byte, size int64) ([14]byte, error) {
	var header [14]byte
	if len(dib) < 40 || size < 40 || size > 50*1024*1024 {
		return header, fmt.Errorf("invalid DIB size")
	}
	headerSize := int64(binary.LittleEndian.Uint32(dib[:4]))
	if headerSize < 40 || headerSize > size {
		return header, fmt.Errorf("invalid DIB header")
	}
	bitCount := binary.LittleEndian.Uint16(dib[14:16])
	compression := binary.LittleEndian.Uint32(dib[16:20])
	colors := int64(binary.LittleEndian.Uint32(dib[32:36]))
	offset := headerSize
	if colors > 0 {
		offset += colors * 4
	} else if bitCount <= 8 {
		offset += int64(1<<bitCount) * 4
	} else if compression == 3 && headerSize == 40 {
		offset += 12
	}
	if offset > size {
		return header, fmt.Errorf("truncated DIB")
	}
	header[0], header[1] = 'B', 'M'
	binary.LittleEndian.PutUint32(header[2:6], uint32(size+14))
	binary.LittleEndian.PutUint32(header[10:14], uint32(offset+14))
	return header, nil
}

func DibToBmp(dib []byte) []byte {
	return dibToBmp(dib)
}

func BmpToDib(bmp []byte) []byte {
	if len(bmp) < 14 {
		return nil
	}
	return bmp[14:]
}

// ── Clipboard write helpers ──────────────────────────────────────────

func callError(err error) error {
	if err != nil && err != syscall.Errno(0) {
		return err
	}
	if last := syscall.GetLastError(); last != syscall.Errno(0) {
		return last
	}
	return syscall.EINVAL
}

// WriteDibToClipboard writes raw DIB data directly to the clipboard.
func WriteDibToClipboard(dibData []byte) error {
	if len(dibData) == 0 {
		return syscall.EINVAL
	}

	ret, _, _ := procOpenClipboard.Call(0)
	if ret == 0 {
		return syscall.GetLastError()
	}
	defer procCloseClipboard.Call()

	ret, _, err := procEmptyClipboard.Call()
	if ret == 0 {
		return callError(err)
	}

	size := len(dibData)
	hMem, _, err := procGlobalAlloc.Call(GMEM_MOVEABLE, uintptr(size))
	if hMem == 0 {
		return callError(err)
	}

	ptr, _, err := procGlobalLock.Call(hMem)
	if ptr == 0 {
		procGlobalFree.Call(hMem)
		return callError(err)
	}

	copy(byteSliceFromPointer(ptr, size), dibData)
	procGlobalUnlock.Call(hMem)

	ret, _, err = procSetClipboardData.Call(CF_DIB, hMem)
	if ret == 0 {
		procGlobalFree.Call(hMem)
		return callError(err)
	}
	recordSelfWriteSeq()
	return nil
}

func WriteTextToClipboard(text string) error {
	ret, _, _ := procOpenClipboard.Call(0)
	if ret == 0 {
		return syscall.GetLastError()
	}
	defer procCloseClipboard.Call()

	ret, _, err := procEmptyClipboard.Call()
	if ret == 0 {
		return callError(err)
	}

	utf16, err := syscall.UTF16FromString(text)
	if err != nil {
		return err
	}
	size := len(utf16) * 2

	hMem, _, err := procGlobalAlloc.Call(GMEM_MOVEABLE, uintptr(size))
	if hMem == 0 {
		return callError(err)
	}

	ptr, _, err := procGlobalLock.Call(hMem)
	if ptr == 0 {
		procGlobalFree.Call(hMem)
		return callError(err)
	}

	copy(uint16SliceFromPointer(ptr, len(utf16)), utf16)
	procGlobalUnlock.Call(hMem)

	ret, _, err = procSetClipboardData.Call(CF_UNICODETEXT, hMem)
	if ret == 0 {
		procGlobalFree.Call(hMem)
		return callError(err)
	}
	recordSelfWriteSeq()
	return nil
}
