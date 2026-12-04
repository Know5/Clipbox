package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"clipbox/internal/clipboard"
	"clipbox/internal/ocr"
)

func main() {
	if ocr.RunWorker() {
		return
	}
	dataDir, err := resolveDataDir()
	if err != nil {
		showFatalStartupError(err)
		return
	}
	imageDir := filepath.Join(dataDir, "images")
	if err := os.MkdirAll(imageDir, 0755); err != nil {
		showFatalStartupError(err)
		return
	}
	clipboard.SetImageDir(imageDir)
	if err := runNative(dataDir, hasArg("--hidden")); err != nil {
		showFatalStartupError(err)
	}
}
func hasArg(name string) bool {
	for _, arg := range os.Args[1:] {
		if arg == name {
			return true
		}
	}
	return false
}

// resolveDataDir picks a writable per-user directory for ClipBox data.
// It never returns a relative path: if %USERPROFILE% is unset (so that
// os.UserHomeDir fails or is empty) it falls back to the OS config dir and
// finally to the executable's own folder, so a stranger's data can never
// scatter into System32 or an arbitrary working directory.
func resolveDataDir() (string, error) {
	for i, arg := range os.Args[1:] {
		if arg == "--data-dir" && i+2 < len(os.Args) {
			dir, err := filepath.Abs(os.Args[i+2])
			if err != nil {
				return "", err
			}
			if err := os.MkdirAll(dir, 0755); err != nil {
				return "", err
			}
			return dir, nil
		}
	}

	base := ""
	if home, err := os.UserHomeDir(); err == nil {
		base = strings.TrimSpace(home)
	}
	if !filepath.IsAbs(base) {
		if cfg, err := os.UserConfigDir(); err == nil && filepath.IsAbs(cfg) {
			base = cfg
		} else if exe, err := os.Executable(); err == nil {
			base = filepath.Dir(exe)
		}
	}
	if !filepath.IsAbs(base) {
		return "", fmt.Errorf("无法确定可写的数据目录：请确认当前用户目录可访问")
	}
	dataDir := filepath.Join(base, ".clipbox")
	if err := os.MkdirAll(dataDir, 0755); err != nil {
		return "", fmt.Errorf("无法创建数据目录 %s：%w", dataDir, err)
	}
	return dataDir, nil
}
