package main

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

func (n *nativeUI) textPreviewView(c *ui.Context) {
	t := c.Theme()
	if n.detailFormat == "JSON" && !n.detailRaw {
		if n.previewSpans == nil || n.previewBackground != t.Background {
			n.previewSpans = nativeJSONSpans(n.detailText, t)
			n.previewBackground = t.Background
		}
		ui.Scroll(c.Key(n.detail.ID)).Grow(1).MinHeight(0).MinWidth(0).Radius(6).Background(t.Background).Children(func() {
			ui.RichText(c, n.previewSpans...).Font("Consolas").FontSize(12).LineHeight(1.65).Padding(12).Selectable()
		})
		return
	}
	text := &n.detailText
	if n.detailRaw {
		text = &n.detail.Content
	}
	preview := ui.TextArea(c.Key(n.detail.ID), text).ReadOnly(true).Label("预览正文").Grow(1).MinHeight(0).FontSize(12).LineHeight(1.65).Padding(12).Radius(6).Background(t.Background).Border(0, ui.Transparent)
	if n.detailFormat == "代码" || n.detailFormat == "JSON" {
		preview.Font("Consolas")
	}
}

// Color only a bounded, already validated JSON preview. This is a small lexical
// pass, not a parser/editor service; nothing fetches URLs or executes content.
func nativeJSONSpans(text string, t *ui.Theme) []ui.Span {
	keyColor, valueColor := ui.Hex("#4778ad"), ui.Hex("#27836c")
	numberColor := ui.Hex("#9a5f32")
	if t.Background.R < 100 {
		keyColor, valueColor, numberColor = ui.Hex("#94bce7"), ui.Hex("#8fd3b0"), ui.Hex("#dfb786")
	}
	spans := make([]ui.Span, 0, 64)
	for i := 0; i < len(text); {
		start, color := i, t.Text
		switch {
		case text[i] == '"':
			i++
			for i < len(text) {
				if text[i] == '\\' {
					i = min(i+2, len(text))
					continue
				}
				if text[i] == '"' {
					i++
					break
				}
				i++
			}
			color = valueColor
			if strings.HasPrefix(strings.TrimLeft(text[i:], " \t\r\n"), ":") {
				color = keyColor
			}
		case strings.ContainsRune("-0123456789tfn", rune(text[i])):
			i++
			for i < len(text) && !strings.ContainsRune(",]} \t\r\n", rune(text[i])) {
				i++
			}
			color = numberColor
		default:
			i++
			for i < len(text) && !strings.ContainsRune("\"-0123456789tfn", rune(text[i])) {
				i++
			}
		}
		spans = append(spans, ui.Span{Text: text[start:i], Color: color})
		if len(spans) == 1024 {
			spans = append(spans, ui.Span{Text: text[i:], Color: t.Text})
			break
		}
	}
	return spans
}
