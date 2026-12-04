package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"clipbox/internal/storage"
	"github.com/egoist/mygo"
)

// Real process + SQLite restart check. It uses its own empty, paused library,
// does not change the startup registration and injects no keyboard/clipboard.
func TestNativeWindowLayoutSurvivesProcessRestart(t *testing.T) {
	executable := os.Getenv("CLIPBOX_LAYOUT_EXE")
	if executable == "" {
		t.Skip("set CLIPBOX_LAYOUT_EXE for isolated restart acceptance")
	}
	dir := t.TempDir()
	store, err := storage.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetSettings(map[string]string{"capture_paused": "true", "start_at_login": "false", "hotkey_modifiers": "7", "hotkey_key": "134"}); err != nil {
		t.Fatal(err)
	}
	store.Close()
	startupBefore := startupRegistryValue()
	t.Cleanup(func() {
		if startupRegistryValue() != startupBefore {
			t.Error("restart test changed startup registration")
		}
	})
	token := rand.Text()
	path, _, err := userPipe(dir)
	if err != nil {
		t.Fatal(err)
	}
	client := &ipcClient{path: path, token: token}
	request := func(method string, args ...any) json.RawMessage {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		data, err := client.request(ctx, method, args...)
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		return data
	}
	launch := func() func() {
		cmd := exec.Command(executable, "--isolated", "--hidden", "--data-dir", dir)
		cmd.Env = append(os.Environ(), "CLIPBOX_ISOLATED_TOKEN="+token, "CLIPBOX_TEST_NOFOCUS=1", "CLIPBOX_NO_COMPOSITION_WAIT=1")
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		stopped := false
		stop := func() {
			if stopped {
				return
			}
			stopped = true
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_, _ = client.request(ctx, "QuitApp")
			select {
			case <-done:
			case <-time.After(4 * time.Second):
				_ = cmd.Process.Kill()
				<-done
				t.Error("native shutdown timed out")
			}
		}
		t.Cleanup(stop)
		deadline := time.Now().Add(8 * time.Second)
		for {
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			data, err := client.request(ctx, "GetRuntimeInfo")
			cancel()
			var state struct{ HWND uintptr }
			if err == nil && json.Unmarshal(data, &state) == nil && state.HWND != 0 {
				break
			}
			if time.Now().After(deadline) {
				log, _ := os.ReadFile(filepath.Join(dir, "clipbox.log"))
				t.Fatalf("startup did not create native window: last error=%v response=%s log=%s stderr=%s", err, data, log, stderr.String())
			}
			time.Sleep(25 * time.Millisecond)
		}
		return stop
	}
	scenario := func(s nativeScenario) {
		var result map[string]any
		if err := json.Unmarshal(request("__scenario", s), &result); err != nil {
			t.Fatal(err)
		}
		if message, ok := result["error"]; ok {
			t.Fatalf("%s: %v", s.Action, message)
		}
	}
	check := func(compact bool, w, h int) {
		var state struct {
			Compact, Resizable, Maximized bool
			Bounds                        mygo.Rectangle
			WindowLayout                  nativeWindowLayout
		}
		if err := json.Unmarshal(request("GetRuntimeInfo"), &state); err != nil {
			t.Fatal(err)
		}
		if state.Compact != compact || !state.Resizable || state.Maximized || state.Bounds.Width != w || state.Bounds.Height != h {
			t.Fatalf("restored geometry incorrect: %+v", state)
		}
		t.Logf("compact=%v restored=%dx%d; resizable=%v", compact, w, h, state.Resizable)
	}
	stop := launch()
	scenario(nativeScenario{Action: "list"})
	scenario(nativeScenario{Action: "resize", Width: 810, Height: 610})
	scenario(nativeScenario{Action: "layout"})
	scenario(nativeScenario{Action: "resize", Width: 430, Height: 630})
	check(true, 430, 630)
	stop()
	stop = launch()
	check(true, 430, 630)
	scenario(nativeScenario{Action: "show"})
	scenario(nativeScenario{Action: "layout"})
	check(false, 810, 610)
	stop()
	stop = launch()
	check(false, 810, 610)
	scenario(nativeScenario{Action: "show"})
	scenario(nativeScenario{Action: "layout"})
	check(true, 430, 630)
	stop()
}
