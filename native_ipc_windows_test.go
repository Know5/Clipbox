package main

import (
	"context"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
)

func TestNativeIPCOnlyExposesActivationInProduction(t *testing.T) {
	a := newTestAppWithStore(t)
	path, acl, err := userPipe(a.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	l, err := winio.ListenPipe(path, &winio.PipeConfig{SecurityDescriptor: acl})
	if err != nil {
		t.Fatal(err)
	}
	n := &nativeUI{app: a, ready: make(chan struct{}), listener: l}
	done := make(chan struct{})
	go func() { n.accept(); close(done) }()
	t.Cleanup(func() { n.closing.Store(true); l.Close(); <-done })
	c := &ipcClient{path: path, token: "not-a-session"}
	for _, method := range []string{"PatchAppSettings", "CopyAndPaste", "QuitApp", "__scenario", "__settings", "GetRuntimeInfo", "saveAppSettings"} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_, err := c.request(ctx, method, map[string]any{"capturePaused": true})
		cancel()
		if err == nil {
			t.Fatalf("production pipe exposed %s", method)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := c.request(ctx, "__ping"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.request(ctx, "__show"); err != nil {
		t.Fatal(err)
	}
	n.pendingMu.Lock()
	queued := n.pendingShow
	n.pendingMu.Unlock()
	if !queued {
		t.Fatal("startup activation was dropped before UI readiness")
	}
	if a.GetAppSettings().CapturePaused {
		t.Fatal("unauthorized call mutated settings")
	}
}

func TestPipeIdentityIncludesDirectoryAndUserACL(t *testing.T) {
	first, acl, err := userPipe(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := userPipe(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if first == second || acl == "" {
		t.Fatal("instances share an unrestricted pipe")
	}
	if sameToken("", "") || sameToken("one", "two") || !sameToken("token", "token") {
		t.Fatal("token check is inconsistent")
	}
}
