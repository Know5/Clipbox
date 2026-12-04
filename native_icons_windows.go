package main

import "github.com/egoist/mygo/ui"

// A handful of static vector strokes; no image files, icon font or raster cache.
func nativeIcon(path string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">` + path + `</svg>`))
}

var (
	iconSearch   = nativeIcon(`<circle cx="10.5" cy="10.5" r="6.5"/><path d="m16 16 4.5 4.5"/>`)
	iconPin      = nativeIcon(`<path d="m8 3 8 0-1 6 3 3v2H6v-2l3-3-1-6M12 14v7"/>`)
	iconPanels   = nativeIcon(`<rect x="3" y="4" width="18" height="16" rx="3"/><path d="M11 4v16"/>`)
	iconSettings = nativeIcon(`<path d="M4 7h16M4 17h16"/><circle cx="9" cy="7" r="2.5" fill="white"/><circle cx="15" cy="17" r="2.5" fill="white"/>`)
	iconClose    = nativeIcon(`<path d="m6 6 12 12M18 6 6 18"/>`)
	iconBack     = nativeIcon(`<path d="m14 6-6 6 6 6"/>`)
	iconNext     = nativeIcon(`<path d="m10 6 6 6-6 6"/>`)
	iconText     = nativeIcon(`<path d="M5 5h14M12 5v14M8 19h8"/>`)
	iconImage    = nativeIcon(`<rect x="3" y="4" width="18" height="16" rx="3"/><circle cx="8" cy="9" r="1.5"/><path d="m4 17 5-5 4 4 3-3 4 4"/>`)
)

func nativeIconButton(c *ui.Context, icon *ui.SVG, label string) ui.Element {
	return ui.Button(c.Key(label), "").Label(label).Tooltip(label).Size(28, 28).Padding(6).
		Border(0, ui.Transparent).Background(ui.Transparent).Radius(6).
		Children(func() { ui.Icon(c, icon).Size(16, 16) })
}
