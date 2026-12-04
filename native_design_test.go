package main

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"clipbox/internal/clipboard"
	"github.com/egoist/mygo/ui"
)

func TestNativePopupCanResizeWithoutMaximizing(t *testing.T) {
	for _, compact := range []bool{false, true} {
		opts := nativeWindowOptions(&nativeUI{compact: compact})
		if !opts.DisableMaximize || !opts.DisableFullScreen || opts.DisableResize {
			t.Fatal("popup must allow resizing while preventing maximize/fullscreen")
		}
		want := defaultNativeWindowLayout().size(compact)
		if opts.Height != want.Height || opts.Width != want.Width {
			t.Fatalf("unexpected popup dimensions: %dx%d", opts.Width, opts.Height)
		}
	}
}

func TestNativeFirstPageCancelsDeepPageQuery(t *testing.T) {
	a := newFlowApp(t)
	a.ctx = context.Background()
	ctx, cancel := context.WithCancel(a.ctx)
	n := &nativeUI{app: a, visible: true, filter: "all", settings: defaultAppSettings(), offset: 1450, loading: true, query: "保留搜索", queryCancel: cancel, tag: "工作"}
	n.themeLight, n.themeDark = nativeThemes()
	tt := ui.NewTester(n.view, 680, 480)
	if !tt.HasText("第 30 页") {
		t.Fatal("page number missing")
	}
	if err := tt.Click("回到第一页"); err != nil {
		t.Fatal(err)
	}
	n.wg.Wait()
	if n.offset != 0 || ctx.Err() == nil || n.query != "保留搜索" || n.tag != "工作" {
		t.Fatal("first page failed to cancel stale request or lost filters")
	}
}

func TestNativeCopyUsesSelectionWhilePreviewIsStale(t *testing.T) {
	a := newFlowApp(t)
	for i, body := range []string{"旧预览内容", "当前选中内容"} {
		if err := a.captureClip(clipboard.ClipEntry{Type: "text", Content: body, Preview: body, Timestamp: int64(i + 1)}); err != nil {
			t.Fatal(err)
		}
	}
	items, err := a.store.GetAll(50, 0)
	if err != nil {
		t.Fatal(err)
	}
	r := &recordedClipboardEffects{}
	r.install(a)
	n := &nativeUI{app: a, items: items, selected: 0, detailOpen: true, detail: items[1]}
	n.copySelected(false)
	n.wg.Wait()
	if r.text != "当前选中内容" {
		t.Fatalf("copied stale preview: %q", r.text)
	}
}

func TestNativeDesignLayoutAndRenders(t *testing.T) {
	a := newFlowApp(t)
	now := time.Now().UnixMilli()
	items := []clipboard.ClipEntry{
		{ID: 1, Type: "text", Preview: "接口配置 · 开发环境", Content: `{"app":"ClipBox","storage":"local","history":500,"theme":"light"}`, SourceApp: "VS Code", Timestamp: now - 120000, Pinned: true, Tags: "开发"},
		{ID: 2, Type: "text", Preview: "周五发布前检查清单", Content: "发布前检查\n\n1. 检查数据备份\n2. 验证核心交互\n3. 记录性能变化", SourceApp: "记事本", Timestamp: now - 300000},
		{ID: 3, Type: "image", Preview: "[图片]", SourceApp: "截图", Timestamp: now - 480000},
		{ID: 4, Type: "text", Preview: "https://github.com/Know5/Clipbox", SourceApp: "浏览器", Timestamp: now - 800000},
		{ID: 5, Type: "text", Preview: "会议纪要 · 下周的三个重点", SourceApp: "文档", Timestamp: now - 1500000},
	}
	img := image.NewRGBA(image.Rect(0, 0, 320, 180))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{221, 231, 242, 255}), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(30, 30, 290, 150), image.NewUniform(color.RGBA{88, 131, 174, 255}), image.Point{}, draw.Src)
	bitmap := ui.NewBitmap(img)
	n := &nativeUI{app: a, visible: true, filter: "all", detailOpen: true, settings: defaultAppSettings(), items: items, selected: 0, detail: items[0], more: true, thumbs: map[int64]*ui.Bitmap{3: bitmap}, imageLabels: map[int64]string{3: "1920 × 1080 · 2.4 MiB"}}
	n.settings.Theme = "light"
	n.themeLight, n.themeDark = nativeThemes()
	n.detailText, n.detailFormat = nativeTextPreview(n.detail.Content)
	tt := ui.NewTester(n.view, 680, 480)
	writeNativeDesignImage(t, tt, "initial-layout")
	imageRow, ok := tt.Find("历史条目 3")
	if !ok {
		t.Fatal("missing image row")
	}
	textRow, ok := tt.Find("历史条目 1")
	if !ok || textRow.H != imageRow.H || textRow.H != 58 {
		t.Fatalf("unequal row sizes: text=%+v image=%+v", textRow, imageRow)
	}
	for _, scale := range []float32{1, 1.25, 1.75, 2} {
		tt.SetScale(scale)
		for _, label := range []string{"设置", "回到第一页", "下一页", "直接粘贴", "复制"} {
			r, ok := tt.Find(label)
			if !ok || r.X < 0 || r.Y < 0 || r.X+r.W > 681 || r.Y+r.H > 481 {
				t.Fatalf("%s outside window at %v: %+v", label, scale, r)
			}
		}
	}
	tt.SetScale(1.75)
	writeNativeDesignImage(t, tt, "dual-light")
	n.settings.Theme = "dark"
	tt.Frame()
	writeNativeDesignImage(t, tt, "dual-dark")
	n.settings.Theme = "light"
	n.detail = items[2]
	n.selected = 2
	n.detailImage = bitmap
	n.detailMeta = "1920 × 1080 · 2.4 MiB"
	tt.Frame()
	writeNativeDesignImage(t, tt, "dual-image")
	n.compact = true
	n.detailOpen = false
	n.detailImage = nil
	tt.SetSize(372, 480)
	writeNativeDesignImage(t, tt, "compact")
	n.offset = 1450
	tt.Frame()
	writeNativeDesignImage(t, tt, "page-30")
	if !tt.HasText("第 30 页") || !tt.HasText("回到第一页") {
		t.Fatal("deep-page navigation is not discoverable")
	}
	if strings.Join(nativeJSONSpanTexts(nativeJSONSpans(n.detailText, n.themeLight)), "") != n.detailText {
		t.Fatal("JSON coloring changed preview text")
	}
	n.compact = false
	n.detailOpen = true
	n.detail = items[0]
	n.selected = 0
	n.detailText, n.detailFormat = nativeTextPreview(n.detail.Content)
	n.editing = true
	tt.SetSize(680, 480)
	writeNativeDesignImage(t, tt, "editing")
	previous := n.selected
	n.selectRow(2)
	if n.selected != previous || n.detail.ID != items[0].ID {
		t.Fatal("selection changed while editing")
	}
	n.editing = false
	n.settingsOpen = true
	n.settingsTab = "general"
	n.hotkeyKey = "V"
	tt.Frame()
	writeNativeDesignImage(t, tt, "settings")
	for _, label := range []string{"保存设置", "返回"} {
		r, ok := tt.Find(label)
		if !ok || r.Y+r.H > 481 {
			t.Fatalf("settings action %s clipped: %+v", label, r)
		}
	}
	n.compact = true
	tt.SetSize(372, 480)
	writeNativeDesignImage(t, tt, "settings-compact")
	for _, label := range []string{"识别与翻译", "保存设置", "返回"} {
		r, ok := tt.Find(label)
		if !ok || r.X+r.W > 373 || r.Y+r.H > 481 {
			t.Fatalf("compact setting %s clipped: %+v", label, r)
		}
	}
	n.settingsOpen, n.detailOpen = false, false
	for _, size := range [][2]int{{360, 440}, {400, 560}, {600, 760}} {
		tt.SetSize(size[0], size[1])
		drag, ok := tt.Find("拖动窗口")
		if !ok || drag.W < 150 || drag.H < 28 {
			t.Fatalf("drag area too small at %v: %+v", size, drag)
		}
		search, ok := tt.Find("搜索历史")
		if !ok || search.Y < drag.Y+drag.H {
			t.Fatalf("search overlaps drag area at %v", size)
		}
		for _, label := range []string{"设置", "下一页", "回到第一页"} {
			r, ok := tt.Find(label)
			if !ok || r.X+r.W > float32(size[0]+1) || r.Y+r.H > float32(size[1]+1) {
				t.Fatalf("control %s clipped at %v: %+v", label, size, r)
			}
		}
	}
	tt.SetSize(compactWindowWidth, compactWindowHeight)
	writeNativeDesignImage(t, tt, "compact-resizable")
}

func TestNativePreviewBoundsJSONIndentationAndColoring(t *testing.T) {
	deep := strings.Repeat("[", 1000) + "0" + strings.Repeat("]", 1000)
	preview, kind := nativeTextPreview(deep)
	if kind != "JSON" || len(preview) != len(deep) {
		t.Fatal("deep JSON caused indentation expansion")
	}
	light, _ := nativeThemes()
	spans := nativeJSONSpans(strings.Repeat(`{"a":1}`, 3000), light)
	if len(spans) > 1025 {
		t.Fatal("color spans exceeded budget")
	}
}

func nativeJSONSpanTexts(spans []ui.Span) []string {
	texts := make([]string, len(spans))
	for i, s := range spans {
		texts[i] = s.Text
	}
	return texts
}

func writeNativeDesignImage(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("CLIPBOX_DESIGN_REPORT")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}
