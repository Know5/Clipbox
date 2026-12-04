package main

import (
	"encoding/json"
	"testing"
)

func TestNativeWindowLayoutValidatesStoredGeometry(t *testing.T) {
	for _, input := range []string{"", "{", `{"single":{"width":"wide"}}`} {
		if got := readNativeWindowLayout(input); got != defaultNativeWindowLayout() {
			t.Fatalf("invalid settings: %#v", got)
		}
	}
	got := readNativeWindowLayout(`{"compact":true,"single":{"width":99999,"height":1},"dual":{"width":2,"height":99999}}`)
	if !got.Compact || got.Single != (nativeWindowSize{600, 440}) || got.Dual != (nativeWindowSize{640, 760}) {
		t.Fatalf("unsafe dimensions: %+v", got)
	}
}

func TestNativeWindowLayoutRestoresBothModesAndFlushesOnExit(t *testing.T) {
	a := newFlowApp(t)
	n := &nativeUI{app: a}
	n.loadWindowLayout()
	n.startWindowLayoutWriter()
	for i := 0; i < 200; i++ {
		n.rememberWindowSize(680+i%80, 520+i%40)
	}
	n.rememberWindowSize(810, 610)
	n.toggleLayout()
	n.rememberWindowSize(430, 630)
	// Stop immediately, before the debounce expires: no last resize is lost.
	n.stopWindowLayoutWriter()
	fresh := &nativeUI{app: a}
	fresh.loadWindowLayout()
	if !fresh.compact || fresh.detailOpen || fresh.windowLayout.Single != (nativeWindowSize{430, 630}) || fresh.windowLayout.Dual != (nativeWindowSize{810, 610}) {
		t.Fatalf("restart lost layout: %+v", fresh.windowLayout)
	}
	opts := nativeWindowOptions(fresh)
	if opts.Width != 430 || opts.Height != 630 {
		t.Fatalf("restart options: %dx%d", opts.Width, opts.Height)
	}
	fresh.compact = false
	opts = nativeWindowOptions(fresh)
	if opts.Width != 810 || opts.Height != 610 {
		t.Fatalf("dual size lost: %dx%d", opts.Width, opts.Height)
	}
}

func TestNativeLayoutIgnoresIntermediateModeResize(t *testing.T) {
	a := newFlowApp(t)
	n := &nativeUI{app: a, compact: true, windowLayout: defaultNativeWindowLayout(), applyingWindowLayout: true}
	n.rememberWindowSize(680, 520)
	if n.windowLayout.Single != defaultNativeWindowLayout().Single {
		t.Fatal("mode transition overwrote single size")
	}
	n.applyingWindowLayout = false
	n.rememberWindowSize(0, 0)
	if n.windowLayout.Single != defaultNativeWindowLayout().Single {
		t.Fatal("minimize overwrote single size")
	}
	encoded, err := json.Marshal(n.windowLayout)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.store.SetSetting(nativeWindowLayoutKey, string(encoded)); err != nil {
		t.Fatal(err)
	}
}
