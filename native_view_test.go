package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"clipbox/internal/clipboard"
	"github.com/egoist/mygo/ui"
)

func TestNativeIMECompositionDoesNotSubmitClipboardAction(t *testing.T) {
	a := newFlowApp(t)
	r := &recordedClipboardEffects{}
	r.install(a)
	n := &nativeUI{app: a, visible: true, filter: "all", settings: defaultAppSettings(), focusSearch: true, items: []clipboard.ClipEntry{{ID: 1, Type: "text", Preview: "测试"}}}
	n.themeLight, n.themeDark = nativeThemes()
	tt := ui.NewTester(n.view, 400, 560)
	tt.Compose("zhong", 5)
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEscape)
	if len(r.actions) != 0 || n.query != "" || n.selected != 0 {
		t.Fatalf("composition escaped into app actions: %+v", r.actions)
	}
	tt.Compose("", 0)
}

func TestNativeSettingsReopenKeepsDraftAndCancelDiscardsSecrets(t *testing.T) {
	a := newFlowApp(t)
	a.ctx = context.Background()
	n := &nativeUI{app: a, settingsTab: "general"}
	n.openSettings()
	n.settings.MaxClips = 123
	n.tools.APIKey = "unsaved-test-key"
	n.tools.Endpoint = "https://example.com"
	n.openSettings()
	if n.settings.MaxClips != 123 || n.tools.APIKey == "" {
		t.Fatal("settings button overwrote draft")
	}
	n.closeSettings()
	if n.tools.APIKey != "" || n.tools.Endpoint != "" || n.settingsOpen {
		t.Fatal("cancel leaked unsaved settings into tools")
	}
}

func TestNativeLayoutAdaptsAcrossDPIAndMinimumSize(t *testing.T) {
	a := newFlowApp(t)
	n := &nativeUI{app: a, visible: true, filter: "all", settings: defaultAppSettings(), focusSearch: true}
	n.themeLight, n.themeDark = nativeThemes()
	tt := ui.NewTester(n.view, 400, 560)
	for _, scale := range []float32{1, 1.25, 1.75, 2} {
		tt.SetScale(scale)
		for _, size := range [][2]int{{400, 560}, {340, 420}} {
			tt.SetSize(size[0], size[1])
			if !tt.HasText("设置") || !tt.Focused("搜索历史") {
				t.Fatalf("controls lost at scale=%v size=%v", scale, size)
			}
		}
	}
}

func TestNativeViewNavigationAndSettings(t *testing.T) {
	a := newTestAppWithStore(t)
	a.ctx = context.Background()
	n := &nativeUI{app: a, visible: true, compact: true, filter: "all", settings: defaultAppSettings(), settingsTab: "general", focusSearch: true, items: []clipboard.ClipEntry{
		{ID: 1, Type: "text", Preview: "第一条", Content: "完整原文", Timestamp: time.Now().UnixMilli()},
		{ID: 2, Type: "text", Preview: "第二条", Timestamp: time.Now().UnixMilli()},
	}}
	n.themeLight, n.themeDark = nativeThemes()
	tt := ui.NewTester(n.view, 400, 560)
	if !tt.Focused("搜索历史") {
		t.Fatal("search did not receive initial focus")
	}
	tt.Key(0, ui.KeyDown)
	if n.selected != 1 {
		t.Fatalf("selected=%d", n.selected)
	}
	tt.Key(0, ui.KeyUp)
	if n.selected != 0 {
		t.Fatalf("selected=%d", n.selected)
	}
	n.detail = n.items[0]
	n.detailText = n.detail.Content
	n.detailOpen = true
	tt.Frame()
	if !tt.HasText("返回列表") && !tt.HasText("← 返回列表") {
		t.Fatal("missing detail back action")
	}
	if err := tt.Click("← 返回列表"); err != nil {
		t.Fatal(err)
	}
	if n.detailOpen {
		t.Fatal("detail did not close")
	}
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	if !n.settingsOpen || !tt.HasText("保存设置") {
		t.Fatal("settings did not open")
	}
	if err := tt.Click("识别与翻译"); err != nil {
		t.Fatal(err)
	}
	if n.settingsTab != "tools" {
		t.Fatal("settings navigation failed")
	}
	if err := tt.Click("返回"); err != nil {
		t.Fatal(err)
	}
	if n.settingsOpen {
		t.Fatal("settings did not close")
	}
}

// These are widget-engine tests, not desktop automation. Real view key handlers
// call real application services; only clipboard/window side effects are fake.
func TestNativeViewEnterAndCopyShortcutUseCapturedRecord(t *testing.T) {
	for _, tc := range []struct {
		name string
		mods ui.Modifiers
		want string
	}{
		{"enter-pastes", 0, "mark,text,hide,paste"},
		{"ctrl-enter-copies", ui.Ctrl, "mark,text,hide"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newFlowApp(t)
			body := "完整原文：自动测试 🧪"
			if err := a.captureClip(clipboard.ClipEntry{Type: "text", Content: body, Preview: "short preview", Timestamp: 1}); err != nil {
				t.Fatal(err)
			}
			items, err := a.store.GetAll(50, 0)
			if err != nil {
				t.Fatal(err)
			}
			r := &recordedClipboardEffects{}
			r.install(a)
			n := &nativeUI{app: a, visible: true, filter: "all", settings: defaultAppSettings(), focusSearch: true, items: items}
			n.themeLight, n.themeDark = nativeThemes()
			tt := ui.NewTester(n.view, 400, 560)
			tt.Key(tc.mods, ui.KeyEnter)
			done := make(chan struct{})
			go func() { n.wg.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("view action stalled")
			}
			if r.text != body || strings.Join(r.actions, ",") != tc.want {
				t.Fatalf("text=%q actions=%v", r.text, r.actions)
			}
		})
	}
}
