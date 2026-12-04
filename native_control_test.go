package main

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestNativeControl(t *testing.T) {
	dir := os.Getenv("CLIPBOX_CONTROL_DIR")
	if dir == "" {
		t.Skip("external isolated test control")
	}
	path, _, err := userPipe(dir)
	if err != nil {
		t.Fatal(err)
	}
	client := &ipcClient{path: path, token: os.Getenv("CLIPBOX_ISOLATED_TOKEN")}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	method := os.Getenv("CLIPBOX_CONTROL_METHOD")
	if method == "" {
		method = "GetRuntimeInfo"
	}
	data, err := client.request(ctx, method)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(string(data))
}
