package main

import (
	"clipbox/internal/clipboard"
)

// All side effects of a selected-history action live at this OS boundary.
// Tests replace this boundary, while exercising real capture, SQLite, search,
// payload loading, self-write suppression and copy/paste ordering.
type clipboardEffects struct {
	markSelfWrite  func()
	clearSelfWrite func()
	writeText      func(string) error
	writeImage     func([]byte) error
	writeImageFile func(string) error
	hide           func()
	paste          func() error
}

func (a *App) clipEffects() clipboardEffects {
	if a.clipboardEffects != nil {
		return *a.clipboardEffects
	}
	return clipboardEffects{markSelfWrite: clipboard.MarkSelfWrite, clearSelfWrite: clipboard.ClearSelfWrite,
		writeText: clipboard.WriteTextToClipboard, writeImage: clipboard.WriteDibToClipboard, writeImageFile: clipboard.WriteDibFileToClipboard,
		hide: a.hideWindow, paste: a.pasteToLastTarget}
}
