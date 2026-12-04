package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"clipbox/internal/clipboard"
	"clipbox/internal/windowutil"
)

type recordedClipboardEffects struct {
	actions  []string
	text     string
	image    []byte
	writeErr error
	pasteErr error
}

func (r *recordedClipboardEffects) install(a *App) {
	a.clipboardEffects = &clipboardEffects{
		markSelfWrite:  func() { r.actions = append(r.actions, "mark") },
		clearSelfWrite: func() { r.actions = append(r.actions, "clear") },
		writeText:      func(text string) error { r.actions = append(r.actions, "text"); r.text = text; return r.writeErr },
		writeImage: func(data []byte) error {
			r.actions = append(r.actions, "image")
			r.image = append([]byte(nil), data...)
			return r.writeErr
		},
		hide:  func() { r.actions = append(r.actions, "hide") },
		paste: func() error { r.actions = append(r.actions, "paste"); return r.pasteErr },
	}
}

func newFlowApp(t *testing.T) *App {
	t.Helper()
	a := newTestAppWithStore(t)
	a.foregroundInfo = func() windowutil.ForegroundInfo {
		return windowutil.ForegroundInfo{ProcessName: "notepad.exe", ProcessPath: `C:\Windows\System32\notepad.exe`, Title: "synthetic-flow.txt"}
	}
	if err := a.saveAppSettings(defaultAppSettings()); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestClipboardFlowCaptureSearchPasteKeepsCompleteUnicodeText(t *testing.T) {
	a := newFlowApp(t)
	body := strings.Repeat("完整正文 🧪 中文\r\n", 1000) + " searchable-needle"
	var emitted ClipHistoryChange
	a.historyChanged = func(change ClipHistoryChange) {
		emitted = change
		stored, err := a.store.GetByID(change.Entry.ID)
		if err != nil || stored == nil || stored.Content != body {
			t.Error("event emitted before committed full text was readable")
		}
	}
	if err := a.captureClip(clipboard.ClipEntry{Type: "text", Content: body, Preview: "short preview", Timestamp: 100}); err != nil {
		t.Fatal(err)
	}
	if emitted.Entry == nil || emitted.Total != 1 || emitted.Entry.Content != "" {
		t.Fatalf("invalid lightweight capture event: %+v", emitted)
	}
	items, more, err := a.store.NativePage(context.Background(), "searchable-needle", "text", "", 0)
	if err != nil || more || len(items) != 1 {
		t.Fatalf("search: %d, %v, %v", len(items), more, err)
	}
	if items[0].Content != "" || items[0].SourceApp != "notepad.exe" {
		t.Fatalf("list projection/source lost: %+v", items[0])
	}
	r := &recordedClipboardEffects{}
	r.install(a)
	if err := a.CopyAndPaste(items[0].ID); err != nil {
		t.Fatal(err)
	}
	if r.text != body {
		t.Fatal("copy used preview instead of complete Unicode text")
	}
	if got := strings.Join(r.actions, ","); got != "mark,text,hide,paste" {
		t.Fatalf("unsafe action order: %s", got)
	}
}

func TestClipboardFlowImageDedupSearchAndCopyOriginal(t *testing.T) {
	a := newFlowApp(t)
	dir := filepath.Join(a.dataDir, "images")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	original := minimalDib()
	first, duplicate := filepath.Join(dir, "first.dib"), filepath.Join(dir, "duplicate.dib")
	for _, path := range []string{first, duplicate} {
		if err := os.WriteFile(path, original, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.captureClip(clipboard.ClipEntry{Type: "image", Content: first, Preview: "image", Timestamp: 1}); err != nil {
		t.Fatal(err)
	}
	items, _, err := a.store.NativePage(context.Background(), "", "image", "", 0)
	if err != nil || len(items) != 1 {
		t.Fatalf("image page: %v %v", items, err)
	}
	id := items[0].ID
	if _, err := a.UpdateClipMetadata(id, "图像测试关键词", "图片"); err != nil {
		t.Fatal(err)
	}
	if err := a.captureClip(clipboard.ClipEntry{Type: "image", Content: duplicate, Preview: "image", Timestamp: 2}); err != nil {
		t.Fatal(err)
	}
	items, _, err = a.store.NativePage(context.Background(), "测试关键词", "image", "图片", 0)
	if err != nil || len(items) != 1 || items[0].ID != id {
		t.Fatalf("dedup lost identity or metadata: %v %v", items, err)
	}
	if _, err := os.Stat(duplicate); !os.IsNotExist(err) {
		t.Fatal("unreferenced duplicate image was not reclaimed")
	}
	r := &recordedClipboardEffects{}
	r.install(a)
	if err := a.CopyAndPaste(id); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(r.image, original) {
		t.Fatal("image copy changed original DIB bytes")
	}
	if got := strings.Join(r.actions, ","); got != "mark,image,hide,paste" {
		t.Fatalf("image action order: %s", got)
	}
}

func TestClipboardFlowCopyModesAndPinnedWindow(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		auto, pinned, explicitPaste bool
		want                        string
	}{
		{"copy", false, false, false, "mark,text,hide"},
		{"auto-paste", true, false, false, "mark,text,hide,paste"},
		{"pinned-copy", false, true, false, "mark,text"},
		{"pinned-paste", false, true, true, "mark,text,paste"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newFlowApp(t)
			settings := defaultAppSettings()
			settings.AutoPaste = tc.auto
			if err := a.saveAppSettings(settings); err != nil {
				t.Fatal(err)
			}
			a.windowPinned = tc.pinned
			if err := a.captureClip(clipboard.ClipEntry{Type: "text", Content: "copy mode", Preview: "copy mode", Timestamp: 1}); err != nil {
				t.Fatal(err)
			}
			items, _, _ := a.store.NativePage(context.Background(), "", "all", "", 0)
			r := &recordedClipboardEffects{}
			r.install(a)
			var err error
			if tc.explicitPaste {
				err = a.CopyAndPaste(items[0].ID)
			} else {
				err = a.CopyToClipboard(items[0].ID)
			}
			if err != nil || strings.Join(r.actions, ",") != tc.want {
				t.Fatalf("actions=%v error=%v", r.actions, err)
			}
		})
	}
}

func TestClipboardFlowWriteFailureDoesNotHideOrPaste(t *testing.T) {
	a := newFlowApp(t)
	id, err := a.store.SaveOrUpdate(clipboard.ClipEntry{Type: "text", Content: "keep window", Preview: "keep", Timestamp: 1})
	if err != nil {
		t.Fatal(err)
	}
	want := errors.New("clipboard is busy")
	r := &recordedClipboardEffects{writeErr: want}
	r.install(a)
	if err := a.CopyAndPaste(id); !errors.Is(err, want) {
		t.Fatalf("error=%v", err)
	}
	if got := strings.Join(r.actions, ","); got != "mark,text,clear" {
		t.Fatalf("write failure performed later effects: %s", got)
	}
}

func TestClipboardFlowMissingImageClearsSelfWriteAndKeepsWindow(t *testing.T) {
	a := newFlowApp(t)
	path := filepath.Join(t.TempDir(), "removed.dib")
	if err := os.WriteFile(path, minimalDib(), 0600); err != nil {
		t.Fatal(err)
	}
	id, err := a.store.SaveOrUpdate(clipboard.ClipEntry{Type: "image", Content: path, Preview: "image", Timestamp: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	r := &recordedClipboardEffects{}
	r.install(a)
	if err := a.CopyAndPaste(id); err == nil {
		t.Fatal("missing payload was accepted")
	}
	if got := strings.Join(r.actions, ","); got != "mark,clear" {
		t.Fatalf("missing payload performed clipboard/focus effects: %s", got)
	}
}

func TestClipboardFlowPasteFailureKeepsCopiedContent(t *testing.T) {
	a := newFlowApp(t)
	id, err := a.store.SaveOrUpdate(clipboard.ClipEntry{Type: "text", Content: "manual paste remains possible", Preview: "manual", Timestamp: 1})
	if err != nil {
		t.Fatal(err)
	}
	want := errors.New("target refused focus")
	r := &recordedClipboardEffects{pasteErr: want}
	r.install(a)
	if err := a.CopyAndPaste(id); !errors.Is(err, want) {
		t.Fatalf("error=%v", err)
	}
	if r.text != "manual paste remains possible" || strings.Join(r.actions, ",") != "mark,text,hide,paste" {
		t.Fatalf("failed paste lost copied text: %+v", r)
	}
}

func TestClipboardFlowLegacyImageRemainsCopyable(t *testing.T) {
	a := newFlowApp(t)
	dib := minimalDib()
	encoded := base64.StdEncoding.EncodeToString(clipboard.DibToBmp(dib))
	id, err := a.store.SaveOrUpdate(clipboard.ClipEntry{Type: "image", Content: encoded, Preview: "legacy", Timestamp: 1})
	if err != nil {
		t.Fatal(err)
	}
	r := &recordedClipboardEffects{}
	r.install(a)
	if err := a.CopyToClipboard(id); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(r.image, dib) {
		t.Fatal("legacy image changed")
	}
}

func TestClipboardFlowFileImageUsesDirectOSBufferPath(t *testing.T) {
	a := newFlowApp(t)
	path := filepath.Join(t.TempDir(), "file.dib")
	if err := os.WriteFile(path, minimalDib(), 0600); err != nil {
		t.Fatal(err)
	}
	id, err := a.store.SaveOrUpdate(clipboard.ClipEntry{Type: "image", Content: path, Preview: "image", Timestamp: 1})
	if err != nil {
		t.Fatal(err)
	}
	r := &recordedClipboardEffects{}
	r.install(a)
	called := ""
	a.clipboardEffects.writeImageFile = func(p string) error { called = p; r.actions = append(r.actions, "file-image"); return nil }
	if err := a.CopyAndPaste(id); err != nil {
		t.Fatal(err)
	}
	if called != path || len(r.image) != 0 || strings.Join(r.actions, ",") != "mark,file-image,hide,paste" {
		t.Fatalf("unexpected image path: %s %v", called, r.actions)
	}
}

func TestClipboardFlowPrivacyRejectsBeforePersistence(t *testing.T) {
	for _, tc := range []struct {
		name      string
		configure func(*AppSettings)
	}{
		{"paused", func(s *AppSettings) { s.CapturePaused = true }},
		{"excluded-source", func(s *AppSettings) { s.ExcludedApps = []string{"notepad.exe"} }},
		{"sensitive", func(s *AppSettings) { s.SkipSensitiveText = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newFlowApp(t)
			settings := defaultAppSettings()
			tc.configure(&settings)
			if err := a.saveAppSettings(settings); err != nil {
				t.Fatal(err)
			}
			a.historyChanged = func(ClipHistoryChange) { t.Error("rejected capture emitted an event") }
			if err := a.captureClip(clipboard.ClipEntry{Type: "text", Content: "password=synthetic-test", Preview: "secret", Timestamp: 1}); err != nil {
				t.Fatal(err)
			}
			count, err := a.store.CountAll()
			if err != nil || count != 0 {
				t.Fatalf("privacy rule failed: count=%d err=%v", count, err)
			}
		})
	}
}

func TestClipboardFlowConcurrentActionsDoNotInterleave(t *testing.T) {
	a := newFlowApp(t)
	var ids []int64
	for _, body := range []string{"one", "two"} {
		id, err := a.store.SaveOrUpdate(clipboard.ClipEntry{Type: "text", Content: body, Preview: body, Timestamp: 1})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	var mu sync.Mutex
	var actions []string
	current := ""
	entered, release := make(chan struct{}), make(chan struct{})
	a.clipboardEffects = &clipboardEffects{markSelfWrite: func() {}, clearSelfWrite: func() {}, writeText: func(s string) error {
		mu.Lock()
		actions = append(actions, "write:"+s)
		current = s
		mu.Unlock()
		if s == "one" {
			close(entered)
			<-release
		}
		return nil
	}, writeImage: func([]byte) error { return nil }, hide: func() {}, paste: func() error { mu.Lock(); actions = append(actions, "paste:"+current); mu.Unlock(); return nil }}
	done := make(chan error, 2)
	go func() { done <- a.CopyAndPaste(ids[0]) }()
	<-entered
	go func() { done <- a.CopyAndPaste(ids[1]) }()
	time.Sleep(10 * time.Millisecond)
	mu.Lock()
	before := append([]string(nil), actions...)
	mu.Unlock()
	close(release)
	for i := 0; i < 2; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if strings.Join(before, ",") != "write:one" || strings.Join(actions, ",") != "write:one,paste:one,write:two,paste:two" {
		t.Fatalf("clipboard actions interleaved: %v -> %v", before, actions)
	}
}
