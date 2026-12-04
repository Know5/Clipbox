package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const nativePreviewCharacters = 16384

func nativeWindowOptions(n *nativeUI) mygo.WindowOptions {
	size := n.windowLayout.size(n.compact)
	minimum, maximum := nativeWindowLimits(n.compact)
	return mygo.WindowOptions{
		Title: appName, Width: size.Width, Height: size.Height,
		MinWidth: minimum.Width, MinHeight: minimum.Height, MaxWidth: maximum.Width, MaxHeight: maximum.Height,
		Hidden: true, Frameless: true, CornerRadius: 12, AlwaysOnTop: true, SkipTaskbar: true,
		DisableMaximize: true, DisableFullScreen: true,
		BackgroundColor: "#f5f6f8", Content: ui.View(n.view),
	}
}

func (n *nativeUI) toggleLayout() {
	if n.busy || n.editing || n.toolOpen || n.settingsOpen {
		return
	}
	if n.win != nil {
		n.rememberWindowSize(n.win.Size())
	}
	n.compact = !n.compact
	if n.compact {
		n.closeDetail()
	} else {
		n.detailOpen = true
		n.openDetail()
	}
	if n.win != nil {
		size := n.windowLayout.size(n.compact)
		minimum, maximum := nativeWindowLimits(n.compact)
		n.applyingWindowLayout = true
		// Ignore intermediate OS size events while changing mode constraints.
		n.win.SetMinimumSize(0, 0)
		n.win.SetMaximumSize(maximum.Width, maximum.Height)
		n.win.SetMinimumSize(minimum.Width, minimum.Height)
		n.win.SetSize(size.Width, size.Height)
		n.applyingWindowLayout = false
	}
	n.queueWindowLayoutSave()
}

func nativeTextPreview(text string) (string, string) {
	preview := limitedText(text, nativePreviewCharacters)
	trimmed := strings.TrimSpace(preview)
	if utf8.RuneCountInString(text) <= nativePreviewCharacters &&
		(strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")) && json.Valid([]byte(trimmed)) {
		if !nativeJSONIndentable(trimmed) {
			return preview, "JSON"
		}
		var formatted bytes.Buffer
		if json.Indent(&formatted, []byte(trimmed), "", "  ") == nil && formatted.Len() <= 64*1024 {
			return limitedText(formatted.String(), nativePreviewCharacters), "JSON"
		}
	}
	if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "func ") ||
		strings.HasPrefix(trimmed, "import ") || strings.HasPrefix(trimmed, "SELECT ") ||
		strings.HasPrefix(trimmed, "git ") {
		return preview, "代码"
	}
	if !strings.ContainsAny(trimmed, " \n\r\t") && (strings.HasPrefix(trimmed, "https://") || strings.HasPrefix(trimmed, "http://")) {
		return preview, "链接"
	}
	return preview, "文本"
}

// Indentation multiplies nesting by line count. Bound both before allocating
// the pretty representation, including adversarial deeply nested valid JSON.
func nativeJSONIndentable(text string) bool {
	if len(text) > 8192 {
		return false
	}
	depth, quoted, escaped := 0, false, false
	for _, r := range text {
		if quoted {
			if escaped {
				escaped = false
			} else if r == '\\' {
				escaped = true
			} else if r == '"' {
				quoted = false
			}
			continue
		}
		switch r {
		case '"':
			quoted = true
		case '{', '[':
			depth++
			if depth > 16 {
				return false
			}
		case '}', ']':
			depth--
		}
	}
	return true
}

func nativeRowTitle(preview, kind string) string {
	if kind == "image" && (preview == "" || preview == "[图片]") {
		return "图片"
	}
	for _, line := range strings.Split(preview, "\n") {
		if title := strings.TrimSpace(line); title != "" {
			return title
		}
	}
	return "文本"
}
