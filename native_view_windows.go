package main

import (
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"clipbox/internal/clipboard"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func nativeThemes() (*ui.Theme, *ui.Theme) {
	light, dark := ui.LightTheme(), ui.DarkTheme()
	light.Background = ui.Hex("#f5f6f8")
	light.Surface = ui.Hex("#ffffff")
	light.Text = ui.Hex("#26313d")
	light.TextMuted = ui.Hex("#687586")
	light.Border = ui.Hex("#e4e8ee")
	light.SurfaceHover = ui.Hex("#edf0f4")
	light.SurfacePressed = ui.Hex("#e5eaf1")
	dark.Background = ui.Hex("#191d24")
	dark.Surface = ui.Hex("#232933")
	dark.Text = ui.Hex("#e7ecf3")
	dark.TextMuted = ui.Hex("#98a5b5")
	dark.Border = ui.Hex("#333d4b")
	dark.SurfaceHover = ui.Hex("#293241")
	dark.SurfacePressed = ui.Hex("#334054")
	for _, t := range []*ui.Theme{light, dark} {
		t.Font = "Microsoft YaHei UI"
		t.FontSize = 13
		t.Radius = 7
		t.Accent = ui.Hex("#3979bc")
		t.AccentHover = ui.Hex("#306ba9")
		t.AccentPressed = ui.Hex("#285d95")
		t.AccentText = ui.Hex("#ffffff")
	}
	dark.Accent = ui.Hex("#83afd9")
	dark.AccentText = ui.Hex("#142638")
	return light, dark
}

func (n *nativeUI) view(c *ui.Context) {
	t := n.themeLight
	if n.settings.Theme == "dark" || n.settings.Theme == "system" && mygo.Theme.IsDark() {
		t = n.themeDark
	}
	c.SetTheme(t)
	if !n.busy && !n.statusUntil.IsZero() {
		if time.Now().After(n.statusUntil) {
			n.status = ""
			n.statusUntil = time.Time{}
		} else if n.visible {
			c.After(time.Until(n.statusUntil))
		}
	}
	if !n.visible {
		ui.Column(c).Fill().Background(t.Background)
		return
	}
	width, _ := c.Size()
	split := !n.compact && width >= 600 && !n.settingsOpen
	ui.Column(c).Fill().Padding(10).Gap(8).Background(t.Background).DrawOver(func(*ui.Painter, ui.Rect) { n.frameDrawn() }).Children(func() {
		n.headerView(c, split)
		if n.settingsOpen {
			n.settingsView(c)
			return
		}
		if !(n.detailOpen && !split) {
			ui.Row(c).Gap(4).Height(28).Shrink(0).AlignItems(ui.Center).Children(func() {
				for _, f := range []struct{ key, label string }{{"all", "全部"}, {"text", "文本"}, {"image", "图片"}, {"pinned", "置顶"}} {
					button := ui.Button(c.Key(f.key), f.label).Height(28).FontSize(12).Border(0, ui.Transparent)
					button.Disabled(n.editing || n.toolOpen || n.busy)
					if n.filter == f.key {
						button.Background(t.Accent.Mix(t.Background, .9)).TextColor(t.Accent)
					} else {
						button.Background(ui.Transparent).TextColor(t.TextMuted)
					}
					if button.Clicked() {
						n.filter = f.key
						n.reload(true)
					}
				}
				ui.Spacer(c).Grow(1)
				if n.tag != "" {
					if ui.Button(c, limitedText(n.tag, 8)+" ×").Height(26).Disabled(n.editing || n.toolOpen).Clicked() {
						n.tag = ""
						n.reload(true)
					}
				}
				tagsButton := ui.Button(c, "标签").FontSize(11).Height(25).Padding(2, 5).Disabled(n.editing || n.toolOpen)
				if tagsButton.Clicked() {
					n.tagsOpen = !n.tagsOpen
					if n.tagsOpen {
						n.loadTags()
					}
				}
				ui.Popover(c, tagsButton, &n.tagsOpen, func() {
					if n.tagsLoading {
						ui.Text(c, "正在读取标签…")
						return
					}
					if ui.Button(c, "全部标签").Clicked() {
						n.tag = ""
						n.tagsOpen = false
						n.reload(true)
					}
					ui.Scroll(c).MaxHeight(210).Children(func() {
						for _, tag := range n.tagOptions {
							if ui.Button(c, fmt.Sprintf("%s (%d)", tag.Name, tag.Count)).Clicked() {
								n.tag = tag.Name
								n.tagsOpen = false
								n.reload(true)
							}
						}
					})
				})
				if n.loading {
					ui.Text(c, "搜索中…").FontSize(11).TextColor(t.TextMuted)
				}
			})
		}
		ui.Row(c).Basis(0).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Gap(10).Children(func() {
			if split || !n.detailOpen {
				pane := ui.Column(c.Key("history-pane")).FillHeight().MinHeight(0).MinWidth(0)
				if split {
					pane.Width(286).Shrink(0)
				} else {
					pane.Grow(1)
				}
				pane.Children(func() { n.listView(c) })
			}
			if split || n.detailOpen {
				n.detailView(c)
			}
		})
		if !n.editing && !n.toolOpen {
			n.pagingView(c)
		}
		ui.Row(c).AlignItems(ui.Center).Gap(10).Height(18).Shrink(0).Children(func() {
			if n.status != "" {
				color := t.TextMuted
				if n.statusError {
					color = t.Danger
				}
				ui.Text(c, n.status).SingleLine().Grow(1).TextColor(color).FontSize(11)
			} else {
				ui.Text(c, "↑↓ 预览 · 单击 / Enter 粘贴").FontSize(10).Grow(1).TextColor(t.TextMuted)
			}
			label := "●  本地保存"
			color := t.Success
			if n.settings.CapturePaused {
				label = "Ⅱ  已暂停"
				color = t.Warning
			}
			ui.Text(c, label).FontSize(10).TextColor(color)
		})
	})
	ui.Modal(c, &n.helpOpen, func() {
		ui.Text(c, "快捷键").Bold()
		ui.Text(c, "↑↓ 选择与预览　Ctrl+Home 第一页\nEnter 粘贴　Ctrl+Enter 复制\nCtrl+1…9 复制　Alt+1…9 粘贴\nSpace 详情　P 置顶　Delete 删除\nEsc 返回 / 隐藏\nP、Delete、Space 在列表获得焦点时生效")
		if ui.Button(c, "关闭帮助").Clicked() {
			n.helpOpen = false
		}
	})
	if c.Shortcut(0, ui.KeyEscape) {
		n.escape()
	}
	if !n.settingsOpen && !n.editing && !n.toolOpen {
		if c.Shortcut(ui.Ctrl, ui.KeyHome) {
			n.page(0)
		}
		if c.Shortcut(ui.Ctrl, ui.KeyEnter) {
			n.copySelected(false)
		}
		if c.Shortcut(0, ui.KeySpace) && !c.FocusTakesText() {
			n.openDetail()
		}
		if !c.FocusTakesText() {
			if c.Shortcut(0, ui.KeyP) {
				n.pinSelected()
			}
			if c.Shortcut(0, ui.KeyDelete) {
				n.requestDelete()
			}
			if c.Shortcut(0, ui.KeyHome) {
				n.page(0)
			}
		}
		for i, key := range []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9} {
			if c.Shortcut(ui.Ctrl, key) && i < len(n.items) {
				n.selected = i
				n.copySelected(false)
			}
			if c.Shortcut(ui.Alt, key) && i < len(n.items) {
				n.selected = i
				n.copySelected(true)
			}
		}
	}
	if n.visible && !n.shownAt.IsZero() {
		elapsed := time.Since(n.shownAt)
		n.lastShowUS.Store(elapsed.Microseconds())
		n.shownAt = time.Time{}
	}
}

func (n *nativeUI) headerView(c *ui.Context, split bool) {
	t := c.Theme()
	ui.Row(c).AlignItems(ui.Center).Gap(4).Height(30).Shrink(0).Children(func() {
		// Keep a broad, unambiguous drag target above the editable search field.
		drag := ui.Row(c.Key("window-drag")).Label("拖动窗口").Grow(1).MinWidth(100).FillHeight().AlignItems(ui.Center).Gap(9).DragWindow().Tooltip("按住标题栏拖动 · 边缘可调整大小")
		drag.Children(func() {
			ui.Text(c, "ClipBox").Bold().FontSize(13)
			mode := "双栏"
			if n.compact {
				mode = "单栏"
			}
			ui.Text(c, mode).FontSize(10).TextColor(t.TextMuted)
		})
		_ = drag.WindowDoubleClicked()
		pin := nativeIconButton(c, iconPin, "固定窗口")
		if n.app.GetWindowPinned() {
			pin.TextColor(t.Accent).Background(t.Accent.Mix(t.Background, .9))
		}
		if pin.Clicked() {
			n.app.ToggleWindowPin()
		}
		layoutLabel := "切换为单栏"
		if n.compact {
			layoutLabel = "展开双栏预览"
		}
		if nativeIconButton(c, iconPanels, layoutLabel).Disabled(n.busy || n.editing || n.toolOpen || n.settingsOpen).Clicked() {
			n.toggleLayout()
		}
		if nativeIconButton(c, iconSettings, "设置").Clicked() {
			n.openSettings()
		}
		if ui.Button(c, "?").Label("快捷键帮助").Tooltip("快捷键帮助").Size(24, 28).Padding(0).Border(0, ui.Transparent).Background(ui.Transparent).Clicked() {
			n.helpOpen = !n.helpOpen
		}
		if nativeIconButton(c, iconClose, "隐藏窗口").Clicked() {
			n.hide()
		}
	})
	if n.settingsOpen {
		return
	}
	if n.detailOpen && !split {
		ui.Row(c).Height(32).Shrink(0).Children(func() {
			if ui.Button(c, "← 返回列表").FontSize(11).Border(0, ui.Transparent).Background(ui.Transparent).Disabled(n.busy).Clicked() {
				n.closeDetail()
			}
		})
		return
	}
	ui.Row(c).Height(34).Shrink(0).Padding(0, 10).Gap(7).Radius(7).Background(t.Surface).Border(1, t.Border).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, iconSearch).Size(14, 14).TextColor(t.TextMuted)
		search := ui.TextInput(c.Key("search"), &n.query).Placeholder("搜索历史…").Label("搜索历史").MaxLength(2000).Height(30).Grow(1).MinWidth(0).Padding(0).Background(ui.Transparent).Border(0, ui.Transparent).OnTextKey(n.searchKey).Disabled(n.editing || n.toolOpen)
		if n.focusSearch {
			search.Focus()
			n.focusSearch = false
		}
		if search.Changed() && !search.Composing() {
			n.reload(true)
		}
	})
}

func (n *nativeUI) pagingView(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).Height(30).Shrink(0).Gap(5).AlignItems(ui.Center).Children(func() {
		if ui.Button(c, "回到第一页").Label("回到第一页").FontSize(11).Height(28).Padding(0, 9).Disabled(n.offset == 0 || n.busy).Clicked() {
			n.page(0)
		}
		ui.Spacer(c).Grow(1)
		if nativeIconButton(c, iconBack, "上一页").Disabled(n.offset == 0 || n.loading || n.busy).Clicked() {
			n.page(max(0, n.offset-50))
		}
		ui.Textf(c, "第 %d 页", n.offset/50+1).FontSize(11).TextColor(t.TextMuted)
		if nativeIconButton(c, iconNext, "下一页").Disabled(!n.more || n.loading || n.busy).Clicked() {
			n.page(n.offset + 50)
		}
	})
}

func (n *nativeUI) listView(c *ui.Context) {
	t := c.Theme()
	n.list.Selected = &n.selected
	n.list.Key = func(i int) any { return n.items[i].ID }
	n.list.Label = func(i int) string { return n.items[i].Preview }
	n.list.SelectionColor = t.Accent.Mix(t.Surface, .88)
	n.list.SelectionTextColor = t.Text
	list := ui.List(c, &n.list, len(n.items), func(i int) {
		item := n.items[i]
		n.ensureThumbnail(item)
		row := ui.Row(c.Key(item.ID)).Label(fmt.Sprintf("历史条目 %d", item.ID)).Height(58).Shrink(0).Padding(8).Gap(9).AlignItems(ui.Center).Radius(7).Tooltip(strings.TrimSpace(item.SourceApp + " · " + item.SourceTitle))
		row.Children(func() {
			ui.Column(c).Size(44, 36).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).Radius(6).Background(t.Accent.Mix(t.Surface, .94)).Children(func() {
				if bitmap := n.thumbs[item.ID]; bitmap != nil {
					w, h := float32(20), float32(20)
					if item.Type == "image" {
						w, h = 44, 36
					}
					ui.Image(c, bitmap).Size(w, h).Fit(ui.Contain).Radius(4)
				} else {
					icon := iconText
					if item.Type == "image" {
						icon = iconImage
					}
					ui.Icon(c, icon).Size(19, 19).TextColor(t.Accent)
				}
			})
			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				ui.Text(c, nativeRowTitle(item.Preview, item.Type)).SingleLine().FontSize(12).TextColor(t.Text)
				source := item.SourceApp
				if source == "" {
					source = "本地剪贴板"
				}
				if label := n.imageLabels[item.ID]; item.Type == "image" && label != "" {
					source = label
				}
				if item.Pinned {
					source = "置顶 · " + source
				}
				ui.Text(c, source+" · "+relativeTime(item.Timestamp)).SingleLine().FontSize(10).TextColor(t.TextMuted)
			})
			if ui.Button(c.Key("detail"), "···").Padding(0).Size(22, 24).FontSize(12).Border(0, ui.Transparent).Background(ui.Transparent).Label("查看详情").Disabled(n.editing || n.toolOpen || n.busy).Clicked() {
				n.selected = i
				n.openDetail()
			}
		})
		row.ContextMenu(func(m *ui.Menu) {
			if m.Item("复制").Chosen() {
				n.selected = i
				n.copySelected(false)
			}
			if m.Item("复制并粘贴").Chosen() {
				n.selected = i
				n.copySelected(true)
			}
			if m.Item("详情").Chosen() {
				n.selected = i
				n.openDetail()
			}
			if m.Item("置顶").Checked(item.Pinned).Chosen() {
				id := item.ID
				n.action("置顶", func() error { return n.app.TogglePin(id) })
			}
			if m.Item("删除…").Chosen() {
				n.selected = i
				n.openDetail()
				n.deleteID = item.ID
			}
		})
		if row.RowClicked() && !n.editing && !n.toolOpen {
			n.selected = i
			n.copySelected(true)
		}
		if row.Hovered() && !n.compact && !n.editing && !n.toolOpen && !n.busy {
			if n.hoverID != item.ID {
				n.hoverID, n.hoverSince = item.ID, time.Now()
			}
			if remaining := 120*time.Millisecond - time.Since(n.hoverSince); remaining > 0 {
				c.After(remaining)
			} else if n.selected != i || !n.detailOpen {
				n.detailOpen = true
				n.selectRow(i)
			}
		}
	}).Grow(1).MinHeight(0).Gap(3).Disabled(n.editing || n.toolOpen || n.busy)
	if list.Changed() {
		n.selectRow(n.selected)
	}
	if list.Submitted() {
		n.copySelected(true)
	}
	if len(n.items) == 0 {
		ui.Text(c, "暂无记录\n复制一段文字或截图，即可在这里找到。").TextColor(t.TextMuted).Padding(18)
	}
}

func (n *nativeUI) detailView(c *ui.Context) {
	t := c.Theme()
	ui.Column(c.Key("preview-pane")).Grow(1).FillHeight().MinWidth(0).MinHeight(0).Padding(14).Gap(10).Radius(9).Background(t.Surface).Border(1, t.Border).Children(func() {
		if n.toolOpen {
			n.toolView(c)
			return
		}
		if n.detail.ID == 0 {
			ui.Text(c, "内容预览").FontSize(14).Bold()
			ui.Spacer(c).Grow(1)
			text := "选择一条记录查看内容"
			if n.detailLoading {
				text = "正在读取…"
			}
			ui.Text(c, text).TextColor(t.TextMuted)
			ui.Spacer(c).Grow(1)
			return
		}
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			label := n.detailFormat
			if label == "" {
				label = "文本"
			}
			if n.detail.Type == "image" {
				label = "图片"
			}
			ui.Text(c, label).FontSize(10).TextColor(t.Accent).Padding(3, 6).Radius(4).Background(t.Accent.Mix(t.Surface, .92))
			ui.Text(c, "内容预览").FontSize(12).Bold().Grow(1)
			if n.detail.Type == "text" && n.detailFormat == "JSON" {
				label := "原文"
				if n.detailRaw {
					label = "排版"
				}
				if ui.Button(c, label).FontSize(10).Height(24).Padding(0, 7).Clicked() {
					n.detailRaw = !n.detailRaw
				}
			}
		})
		ui.Text(c, n.detail.SourceApp+" · "+time.UnixMilli(n.detail.Timestamp).Format("01-02 15:04")).SingleLine().FontSize(10).TextColor(t.TextMuted)
		if n.detailImage != nil {
			ui.Column(c).Grow(1).MinHeight(0).Background(t.Background).Radius(6).Padding(6).Children(func() {
				ui.Image(c, n.detailImage).Grow(1).MinHeight(0).FillWidth().Fit(ui.Contain).Radius(4)
			})
			ui.Text(c, n.detailMeta).FontSize(10).TextColor(t.TextMuted)
		} else if n.detail.Type == "text" {
			n.textPreviewView(c)
			if utf8.RuneCountInString(n.detail.Content) > nativePreviewCharacters {
				ui.Text(c, "长文本仅显示前 16,384 字 · 复制保留全文").FontSize(10).TextColor(t.TextMuted)
			}
		} else {
			ui.Text(c, "图片预览不可用").TextColor(t.TextMuted).Grow(1)
		}
		if n.editing {
			ui.TextInput(c, &n.note).Placeholder("备注").Label("备注").MaxLength(2000)
			ui.TextInput(c, &n.tags).Placeholder("标签，以逗号分隔").Label("标签").MaxLength(800)
			ui.Row(c).Gap(6).Children(func() {
				if ui.PrimaryButton(c, "保存").Disabled(n.busy).Clicked() {
					id, note, tags := n.detail.ID, n.note, n.tags
					n.action("保存备注", func() error {
						_, err := n.app.UpdateClipMetadata(id, note, tags)
						n.update(func() {
							if err == nil {
								n.editing = false
								n.detail.ID = 0
								n.selectRow(n.selected)
							}
						})
						return err
					})
				}
				if ui.Button(c, "取消").Clicked() {
					n.editing = false
					n.note = n.detail.Note
					n.tags = n.detail.Tags
				}
			})
		} else {
			if n.detail.Note != "" {
				ui.Text(c, n.detail.Note).FontSize(11).TextColor(t.TextMuted).SingleLine()
			}
			if n.detail.Tags != "" {
				ui.Row(c).Gap(5).Height(24).Shrink(0).Children(func() {
					if ui.Button(c, limitedText(n.detail.Tags, 22)).Height(24).FontSize(10).Padding(0, 8).Clicked() {
						n.tag = strings.TrimSpace(strings.Split(n.detail.Tags, ",")[0])
						if n.compact {
							n.closeDetail()
						}
						n.reload(true)
					}
				})
			}
			ui.Row(c).Gap(4).Children(func() {
				pin := "置顶"
				if n.detail.Pinned {
					pin = "取消置顶"
				}
				if ui.Button(c, pin).FontSize(11).Height(25).Padding(0, 7).Border(0, ui.Transparent).Background(ui.Transparent).Disabled(n.busy).Clicked() {
					n.pinSelected()
				}
				if ui.Button(c, "备注").FontSize(11).Height(25).Padding(0, 7).Border(0, ui.Transparent).Background(ui.Transparent).Clicked() {
					n.editing = true
				}
				if ui.Button(c, "导出").FontSize(11).Height(25).Padding(0, 7).Border(0, ui.Transparent).Background(ui.Transparent).Disabled(n.busy).Clicked() {
					id := n.detail.ID
					n.action("导出", func() error { _, err := n.app.ExportClip(id); return err })
				}
				label := "删除"
				if n.deleteID == n.detail.ID {
					label = "确认删除"
				}
				if ui.Button(c, label).FontSize(11).Height(25).Padding(0, 7).Border(0, ui.Transparent).Background(ui.Transparent).TextColor(t.Danger).Disabled(n.busy).Clicked() {
					n.requestDelete()
				}
			})
			ui.Row(c).Gap(6).Children(func() {
				toolLabel := "翻译"
				if n.detail.Type == "image" {
					toolLabel = "识别文字"
				}
				if ui.Button(c, toolLabel).FontSize(11).Disabled(n.busy).Clicked() {
					n.startTextTool()
				}
				ui.Spacer(c).Grow(1)
				if ui.Button(c, "复制").Disabled(n.busy).Clicked() {
					n.copySelected(false)
				}
				if ui.PrimaryButton(c, "直接粘贴").Disabled(n.busy).Clicked() {
					n.copySelected(true)
				}
			})
		}
	})
}

func (n *nativeUI) searchKey(k ui.TextKey) bool {
	switch {
	case k.Key == ui.KeyDown && k.Mods == 0:
		if !n.loading && n.more && n.selected >= len(n.items)-1 {
			n.page(n.offset + 50)
			return true
		}
		n.selectRow(min(len(n.items)-1, n.selected+1))
		n.list.ScrollTo(n.selected, ui.Center)
		return true
	case k.Key == ui.KeyHome && k.Mods == 0:
		// Keep the normal caret-to-start behavior while editing a query.
		return false
	case k.Key == ui.KeyHome && k.Mods == ui.Ctrl:
		n.page(0)
		return true
	case k.Key == ui.KeyUp && k.Mods == 0:
		if !n.loading && n.offset > 0 && n.selected <= 0 {
			n.page(max(0, n.offset-50))
			return true
		}
		n.selectRow(max(0, n.selected-1))
		n.list.ScrollTo(n.selected, ui.Center)
		return true
	case k.Key == ui.KeyEnter:
		n.copySelected(k.Mods&ui.Ctrl == 0)
		return true
	case k.Key == ui.KeyEscape:
		n.escape()
		return true
	case k.Key == ui.KeySpace && k.Text() == "":
		n.openDetail()
		return true
	}
	return false
}
func (n *nativeUI) escape() {
	if n.helpOpen {
		n.helpOpen = false
		return
	}
	if n.tagsOpen {
		n.tagsOpen = false
		return
	}
	if n.toolOpen {
		if !n.busy {
			n.toolOpen = false
			n.toolResult = ""
			if n.detail.Type == "image" {
				n.detail.ID = 0
				n.selectRow(n.selected)
			}
		}
		return
	}
	if n.editing {
		n.editing = false
		if n.dirty {
			n.reload(false)
		}
		return
	}
	if n.settingsOpen {
		n.closeSettings()
		return
	}
	if n.detailOpen && n.compact {
		n.closeDetail()
		return
	}
	if n.query != "" {
		n.query = ""
		n.reload(true)
	} else {
		n.hide()
	}
}
func (n *nativeUI) openDetail() {
	if n.busy || n.editing || n.toolOpen {
		return
	}
	if n.selected < 0 || n.selected >= len(n.items) {
		return
	}
	n.detailOpen = true
	n.selectRow(n.selected)
}
func (n *nativeUI) closeDetail() {
	if n.busy {
		return
	}
	n.detailOpen = false
	n.editing = false
	n.toolOpen = false
	n.toolResult = ""
	n.detailImage = nil
	n.detailLoading = false
	n.detailText = ""
	n.detailFormat = ""
	n.previewSpans = nil
	n.detail = clipboard.ClipEntry{}
	n.focusSearch = true
	if n.detailCancel != nil {
		n.detailCancel()
	}
	n.detailSeq++
	if n.dirty {
		n.reload(false)
	}
}
func (n *nativeUI) copySelected(paste bool) {
	if n.selected < 0 || n.selected >= len(n.items) || n.busy {
		return
	}
	id := n.items[n.selected].ID
	n.action("复制", func() error {
		if paste {
			return n.app.CopyAndPaste(id)
		}
		return n.app.CopyToClipboard(id)
	})
}

func (n *nativeUI) page(offset int) {
	if n.busy || n.editing || n.toolOpen {
		return
	}
	if offset == n.offset && !n.loading {
		n.selectRow(0)
		n.list.ScrollTo(0, ui.Start)
		return
	}
	n.offset = offset
	n.selected = 0
	n.items = nil
	if n.detailCancel != nil {
		n.detailCancel()
	}
	n.detailSeq++
	n.detail = clipboard.ClipEntry{}
	n.detailImage = nil
	n.detailText = ""
	n.previewSpans = nil
	n.detailLoading = false
	n.list = ui.ListState{}
	n.reload(false)
}
func (n *nativeUI) pinSelected() {
	if n.busy || n.selected < 0 || n.selected >= len(n.items) {
		return
	}
	id := n.items[n.selected].ID
	if n.detailOpen && n.detail.ID != 0 {
		id = n.detail.ID
	}
	n.action("置顶", func() error { return n.app.TogglePin(id) })
}
func (n *nativeUI) requestDelete() {
	if n.busy || n.selected < 0 || n.selected >= len(n.items) {
		return
	}
	id := n.items[n.selected].ID
	if n.detailOpen && n.detail.ID != 0 {
		id = n.detail.ID
	}
	if n.deleteID != id {
		n.deleteID = id
		n.status = "再次删除以确认"
		n.statusError = true
		n.statusUntil = time.Now().Add(5 * time.Second)
		return
	}
	n.deleteID = 0
	n.action("删除", func() error {
		err := n.app.DeleteClip(id)
		n.update(func() {
			if err == nil && n.detail.ID == id {
				n.detailOpen = !n.compact
				n.detail = clipboard.ClipEntry{}
				n.detailImage = nil
				n.detailText = ""
				n.focusSearch = true
			}
		})
		return err
	})
}

func relativeTime(ms int64) string {
	d := time.Since(time.UnixMilli(ms))
	switch {
	case d < time.Minute:
		return "刚刚"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return time.UnixMilli(ms).Format("01/02")
	}
}

func loadNativePreview(entry clipboard.ClipEntry) (*ui.Bitmap, string, error) {
	file, err := os.Open(entry.Content)
	if err == nil {
		defer file.Close()
		info, err := file.Stat()
		if err != nil {
			return nil, "", err
		}
		// The detail pane is ~340 DIPs wide; 640 px covers a 175% display
		// without retaining a megapixel source plus renderer copies.
		preview, err := clipboard.DIBPreview(file, info.Size(), 640)
		if err == nil {
			label := fmt.Sprintf("原图 %.1f MiB · 等比预览", float64(info.Size())/(1024*1024))
			if meta, ok := readClipImageMeta(entry.Content); ok {
				label = fmt.Sprintf("%d × %d · %.1f MiB", meta.Width, meta.Height, float64(meta.Bytes)/(1024*1024))
			}
			return ui.NewBitmap(preview), label, nil
		}
	}
	// An unusual/legacy bitmap uses its already bounded stored thumbnail.
	_, data, ok := strings.Cut(entry.Thumbnail, ",")
	if ok {
		png, err := base64.StdEncoding.DecodeString(data)
		if err == nil {
			bitmap, err := ui.DecodeBitmap(png)
			return bitmap, "缩略图 · 复制和导出使用原图", err
		}
	}
	return nil, "", fmt.Errorf("图片预览不可用，仍可复制或导出原图")
}
