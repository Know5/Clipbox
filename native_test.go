package main

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"clipbox/internal/clipboard"
	"clipbox/internal/storage"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

func TestNativeSettingsPatchPreservesUneditedFields(t *testing.T) {
	before := defaultAppSettings()
	after := before
	after.Theme = "light"
	patch := nativeSettingsPatch(before, after)
	if len(patch) != 1 || patch["theme"] != "light" {
		t.Fatalf("unexpected patch: %#v", patch)
	}
	if _, ok := patch["capturePaused"]; ok {
		t.Fatal("would overwrite pause changed by tray")
	}
}

func TestNativeWindowShowHandlesHiddenStartup(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		visibleAfter, wantCalls int
		wantVisible             bool
	}{
		{"ordinary", 1, 1, true}, {"startup-hidden", 2, 2, true}, {"show-failed", 3, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			got := showNativeWindow(func() { calls++ }, func() bool { return calls >= tc.visibleAfter })
			if got != tc.wantVisible || calls != tc.wantCalls {
				t.Fatalf("visible=%v calls=%d", got, calls)
			}
		})
	}
}

func TestNativeHotkeyRoundTrip(t *testing.T) {
	for _, vk := range []int{0x41, 0x56, 0x30, 0x70, 0x7b, 0x87} {
		text := nativeHotkeyKey(vk)
		got, ok := nativeHotkeyCode(text)
		if !ok || got != vk {
			t.Fatalf("%x => %q => %x, %v", vk, text, got, ok)
		}
	}
	for _, text := range []string{"", "F0", "F25", "!", "你好"} {
		if _, ok := nativeHotkeyCode(text); ok {
			t.Fatalf("accepted %q", text)
		}
	}
}

// Opt-in fixture for real keyboard/clipboard acceptance. No synthetic history
// is inserted: the OS clipboard watcher must populate this library itself.
func TestPrepareNativeFlow(t *testing.T) {
	dir := os.Getenv("CLIPBOX_NATIVE_FLOW_DIR")
	if dir == "" {
		t.Skip("set CLIPBOX_NATIVE_FLOW_DIR to a new test directory")
	}
	if _, err := os.Stat(filepath.Join(dir, "clipbox.db")); err == nil {
		t.Fatal("flow fixture already exists")
	}
	if err := os.MkdirAll(filepath.Join(dir, "images"), 0700); err != nil {
		t.Fatal(err)
	}
	s, err := storage.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SetSettings(map[string]string{"capture_paused": "false", "start_at_login": "false", "hotkey_modifiers": "7", "hotkey_key": "119", "theme": "light", "max_clips": "500"}); err != nil {
		t.Fatal(err)
	}
}

// Explicitly seeded demo/benchmark data, never the user's actual history.
func TestSeedNativeDemo(t *testing.T) {
	dir := os.Getenv("CLIPBOX_NATIVE_DEMO_DIR")
	if dir == "" {
		t.Skip("set CLIPBOX_NATIVE_DEMO_DIR to an empty test directory")
	}
	if _, err := os.Stat(filepath.Join(dir, "clipbox.db")); err == nil {
		t.Fatal("demo directory already contains a database")
	}
	if err := os.MkdirAll(filepath.Join(dir, "images"), 0755); err != nil {
		t.Fatal(err)
	}
	store, err := storage.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Now().UnixMilli()
	for i := 0; i < 500; i++ {
		body := fmt.Sprintf("项目记录 %03d · 搜索、复制、粘贴。\n%s", i, strings.Repeat("本地记录，随时找回。 ", 20))
		if _, err := store.SaveOrUpdate(clipboard.ClipEntry{Type: "text", Content: body, Preview: fmt.Sprintf("项目记录 %03d · 会议笔记与灵感", i), SourceApp: "记事本", Timestamp: now - int64((i+10)*60000)}); err != nil {
			t.Fatal(err)
		}
	}
	samples := []clipboard.ClipEntry{
		{Type: "text", Content: "今天的三个重点\n\n• 把等待变成即时响应\n• 让常用内容触手可及\n• 好工具应该安静地待在后台", Preview: "今天的三个重点", SourceApp: "Notepad", Tags: "工作", Timestamp: now - 360000},
		{Type: "text", Content: "https://github.com/Know5/Clipbox", Preview: "ClipBox · 项目主页", SourceApp: "浏览器", Tags: "参考", Timestamp: now - 180000},
		{Type: "text", Content: "git log --oneline -10\ngit diff --stat\ngo test ./...", Preview: "常用 Git 与 Go 命令", SourceApp: "Terminal", Tags: "开发", Timestamp: now - 120000},
		{Type: "text", Content: "{\n  \"app\": \"ClipBox\",\n  \"storage\": \"local\",\n  \"history\": 500,\n  \"theme\": \"light\"\n}", Preview: "开发配置 · 随时复制", SourceApp: "VS Code", Tags: "开发", Note: "常用开发配置，原始内容保持完整。", Timestamp: now - 60000, Pinned: true},
		{Type: "text", Content: "欢迎使用 ClipBox\n\n复制过的文字与图片，都在这里。\n\n↑↓ 选择记录\nEnter 粘贴回原窗口\nCtrl+Enter 只复制\nEsc 隐藏窗口\n\n这一页使用演示内容，不包含你的真实剪贴板。", Preview: "欢迎使用 ClipBox", SourceApp: "ClipBox", Timestamp: now, Pinned: true},
	}
	for _, entry := range samples {
		if _, err := store.SaveOrUpdate(entry); err != nil {
			t.Fatal(err)
		}
	}
	const width, height = 3840, 2160
	dib := make([]byte, 40+width*height*4)
	binary.LittleEndian.PutUint32(dib, 40)
	binary.LittleEndian.PutUint32(dib[4:], width)
	binary.LittleEndian.PutUint32(dib[8:], height)
	binary.LittleEndian.PutUint16(dib[12:], 1)
	binary.LittleEndian.PutUint16(dib[14:], 32)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			i := 40 + (y*width+x)*4
			dib[i] = byte(180 + x*70/width)
			dib[i+1] = byte(110 + y*110/height)
			dib[i+2] = byte(40 + x*80/width)
			dib[i+3] = 255
		}
	}
	imagePath := filepath.Join(dir, "images", "demo-4k.dib")
	if err := os.WriteFile(imagePath, dib, 0600); err != nil {
		t.Fatal(err)
	}
	thumbnail, err := clipboard.DibToThumbnailDataURL(dib, 160)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveOrUpdate(clipboard.ClipEntry{Type: "image", Content: imagePath, Thumbnail: thumbnail, Preview: "4K 图片 · 按需预览", SourceApp: "截图", Timestamp: now - 90000}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetSettings(map[string]string{"theme": "light", "capture_paused": "true", "start_at_login": "false", "hotkey_modifiers": "7", "hotkey_key": "135", "max_clips": "1000"}); err != nil {
		t.Fatal(err)
	}
}

// Add a real-text OCR fixture to the isolated performance library; the 4K
// gradient remains available to measure image decode independently of OCR.
func TestSeedNativeOCRFixture(t *testing.T) {
	dir := os.Getenv("CLIPBOX_NATIVE_DATA")
	if dir == "" {
		t.Skip("isolated OCR fixture")
	}
	store, err := storage.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const width, height = 1200, 360
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	data, err := os.ReadFile(filepath.Join(os.Getenv("SystemRoot"), "Fonts", "arial.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := opentype.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	face, err := opentype.NewFace(parsed, &opentype.FaceOptions{Size: 42, DPI: 96, Hinting: font.HintingFull})
	if err != nil {
		t.Fatal(err)
	}
	defer face.Close()
	d := font.Drawer{Dst: img, Src: image.Black, Face: face, Dot: fixed.P(30, 130)}
	d.DrawString("Native OCR 12345")
	d.Dot = fixed.P(30, 220)
	d.DrawString("Clipboard history stays on this computer.")
	dib := make([]byte, 40+width*height*4)
	binary.LittleEndian.PutUint32(dib, 40)
	binary.LittleEndian.PutUint32(dib[4:], width)
	binary.LittleEndian.PutUint32(dib[8:], height)
	binary.LittleEndian.PutUint16(dib[12:], 1)
	binary.LittleEndian.PutUint16(dib[14:], 32)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			c := img.RGBAAt(x, y)
			i := 40 + ((height-1-y)*width+x)*4
			dib[i] = c.B
			dib[i+1] = c.G
			dib[i+2] = c.R
			dib[i+3] = 255
		}
	}
	path := filepath.Join(dir, "images", "native-ocr-fixture.dib")
	if err := os.WriteFile(path, dib, 0600); err != nil {
		t.Fatal(err)
	}
	thumb, err := clipboard.DibToThumbnailDataURL(dib, 160)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.SaveOrUpdate(clipboard.ClipEntry{Type: "image", Content: path, Thumbnail: thumb, Preview: "OCR accuracy fixture", Note: "OCR accuracy", Timestamp: time.Now().UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}
	images, err := store.GetByType("image", 200, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range images {
		if strings.Contains(entry.Preview, "4K") {
			if _, err := store.UpdateMetadata(entry.ID, "4K", entry.Tags); err != nil {
				t.Fatal(err)
			}
		}
	}
}
