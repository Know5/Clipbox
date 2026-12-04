package main

import (
	"encoding/json"
	"fmt"
	"reflect"
	"runtime/debug"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

func (n *nativeUI) openSettings() {
	if n.settingsOpen {
		return
	}
	// An opaque settings page must not retain the hidden decoded image.
	if !n.editing && !n.toolOpen {
		n.closeDetail()
	}
	n.settings = n.app.GetAppSettings()
	n.savedSettings = n.settings
	n.tools, _ = n.app.GetTextToolsSettings()
	n.savedTools = n.tools
	n.hotkey = n.app.GetHotkeySettings()
	n.hotkeyKey = nativeHotkeyKey(n.hotkey.KeyCode)
	n.excludedApps = strings.Join(n.settings.ExcludedApps, "\n")
	n.excludedTitles = strings.Join(n.settings.ExcludedWindowTitles, "\n")
	n.settingsOpen = true
}

func (n *nativeUI) closeSettings() {
	if n.busy {
		return
	}
	n.settings = n.app.GetAppSettings()
	n.tools = n.savedTools
	n.tools.APIKey = ""
	n.tools.ClearAPIKey = false
	n.settingsOpen = false
	if !n.compact {
		n.openDetail()
	}
	n.focusSearch = true
	if n.dirty && !n.editing && !n.toolOpen {
		n.reload(false)
	}
}

func (n *nativeUI) settingsView(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).Gap(4).Wrap().Children(func() {
		for _, tab := range []struct{ key, label string }{{"general", "常规"}, {"privacy", "记录规则"}, {"storage", "存储"}, {"tools", "识别与翻译"}} {
			b := ui.Button(c.Key(tab.key), tab.label).FontSize(12).Padding(6, 9)
			if n.settingsTab == tab.key {
				b.Background(t.SurfacePressed).TextColor(t.Accent)
			}
			if b.Clicked() {
				n.settingsTab = tab.key
			}
		}
	})
	ui.Scroll(c).Grow(1).MinHeight(0).Children(func() {
		ui.Column(c).Gap(12).Padding(16).Radius(10).Background(t.Surface).Children(func() {
			switch n.settingsTab {
			case "general":
				ui.Text(c, "随时可用，轻巧常驻").FontSize(17).Bold()
				ui.Checkbox(c, &n.settings.StartAtLogin, "开机自动启动")
				if n.settings.StartAtLoginBlocked {
					ui.Text(c, "Windows 已禁用此启动项").TextColor(t.Warning)
					if ui.Button(c, "启用启动项").Disabled(n.busy).Clicked() {
						n.action("启用启动项", func() error {
							_, err := n.app.RepairStartAtLogin()
							n.update(func() { n.settings.StartAtLoginBlocked = n.app.GetAppSettings().StartAtLoginBlocked })
							return err
						})
					}
				}
				ui.Checkbox(c, &n.settings.AutoPaste, "复制时顺带粘贴")
				theme := map[string]string{"light": "浅色", "dark": "深色", "system": "跟随系统"}[n.settings.Theme]
				ui.Row(c).Gap(15).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "外观").Width(90)
					if ui.Select(c, &theme, []string{"浅色", "深色", "跟随系统"}).Changed() {
						if theme == "深色" {
							n.settings.Theme = "dark"
						} else if theme == "浅色" {
							n.settings.Theme = "light"
						} else {
							n.settings.Theme = "system"
						}
					}
				})
				ui.Text(c, "唤起热键").Bold()
				ctrl, alt, shift := n.hotkey.Modifiers&2 != 0, n.hotkey.Modifiers&1 != 0, n.hotkey.Modifiers&4 != 0
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Checkbox(c, &ctrl, "Ctrl")
					ui.Checkbox(c, &alt, "Alt")
					ui.Checkbox(c, &shift, "Shift")
					ui.TextInput(c, &n.hotkeyKey).MaxLength(3).Width(52).Label("快捷键字母或 F1–F24")
					if ui.Button(c, "应用热键").Disabled(n.busy).Clicked() {
						mod := 0
						if ctrl {
							mod |= 2
						}
						if alt {
							mod |= 1
						}
						if shift {
							mod |= 4
						}
						if vk, ok := nativeHotkeyCode(n.hotkeyKey); ok {
							n.action("设置热键", func() error {
								err := n.app.UpdateHotkey(mod, vk)
								n.update(func() { n.hotkey = n.app.GetHotkeySettings() })
								return err
							})
						} else {
							n.status = "请输入字母、数字或 F1–F24"
							n.statusError = true
						}
					}
				})
				n.hotkey.Modifiers = 0
				if ctrl {
					n.hotkey.Modifiers |= 2
				}
				if alt {
					n.hotkey.Modifiers |= 1
				}
				if shift {
					n.hotkey.Modifiers |= 4
				}
				ui.Text(c, "关闭窗口后继续记录；再次唤起直接显示已有窗口。").FontSize(11).TextColor(t.TextMuted)
			case "privacy":
				ui.Text(c, "只留下你需要的内容").FontSize(17).Bold()
				ui.Checkbox(c, &n.settings.CapturePaused, "暂停记录")
				ui.Checkbox(c, &n.settings.RecordImages, "记录图片")
				ui.Checkbox(c, &n.settings.RecordSourceInfo, "记录来源应用与窗口标题")
				ui.Checkbox(c, &n.settings.SkipSensitiveText, "跳过疑似密码、令牌等敏感文本")
				nativeIntField(c, "最短文本长度", &n.settings.MinTextLength, 1, 5000)
				ui.Text(c, "排除应用（进程名或路径，每行一个）").FontSize(12)
				ui.TextArea(c, &n.excludedApps).Height(65).Label("排除应用").MaxLength(20000)
				ui.Text(c, "排除窗口标题（每行一个）").FontSize(12)
				ui.TextArea(c, &n.excludedTitles).Height(65).Label("排除标题").MaxLength(20000)
			case "storage":
				ui.Text(c, "历史与备份").FontSize(17).Bold()
				nativeIntField(c, "保留条数", &n.settings.MaxClips, 50, 10000)
				nativeIntField(c, "保留天数（0 为不限）", &n.settings.RetentionDays, 0, 3650)
				nativeIntField(c, "图片容量上限（MiB）", &n.settings.MaxImageStorageMB, 32, 102400)
				ui.Row(c).Gap(8).Children(func() {
					if ui.Button(c, "导出备份").Disabled(n.busy).Clicked() {
						n.action("导出备份", func() error { _, err := n.app.ExportBackup(); return err })
					}
					if ui.Button(c, "导入备份").Disabled(n.busy).Clicked() {
						n.action("导入备份", func() error { _, err := n.app.ImportBackup(); return err })
					}
					if ui.Button(c, "打开数据目录").Clicked() {
						n.action("打开目录", n.app.OpenDataDir)
					}
				})
				ui.Checkbox(c, &n.settings.AutoBackupEnabled, "定时自动备份")
				ui.TextInput(c, &n.settings.AutoBackupDir).Placeholder("备份目录的完整路径").Label("自动备份目录")
				ui.Row(c).Gap(8).Children(func() {
					if ui.Button(c, "选择备份目录").Disabled(n.busy).Clicked() {
						n.action("选择目录", func() error {
							path, err := n.app.SelectAutoBackupDir()
							n.update(func() {
								if err == nil && path != "" {
									n.settings.AutoBackupDir = path
								}
							})
							return err
						})
					}
					if ui.Button(c, "立即自动备份").Disabled(n.busy).Clicked() {
						n.action("备份", func() error { _, err := n.app.RunAutoBackupNow(); return err })
					}
				})
				ui.Row(c).Gap(10).Children(func() {
					nativeIntField(c, "间隔天数", &n.settings.AutoBackupIntervalDays, 1, 365)
					nativeIntField(c, "保留份数", &n.settings.AutoBackupMaxFiles, 1, 100)
				})
				ui.Row(c).Gap(8).Children(func() {
					if ui.Button(c, "执行清理").Disabled(n.busy).Clicked() {
						n.action("清理", func() error { _, err := n.app.RunCleanupNow(); return err })
					}
					if ui.Button(c, "修复存储").Disabled(n.busy).Clicked() {
						n.action("修复存储", func() error { _, err := n.app.RunStorageMaintenance(); return err })
					}
					label := "清空未置顶"
					if n.clearConfirm {
						label = "确认清空"
					}
					if ui.Button(c, label).TextColor(t.Danger).Disabled(n.busy).Clicked() {
						if n.clearConfirm {
							n.clearConfirm = false
							n.action("清空", func() error { _, err := n.app.ClearAll(); return err })
						} else {
							n.clearConfirm = true
						}
					}
				})
				ui.Text(c, "更新源").FontSize(12)
				ui.TextInput(c, &n.settings.UpdateManifestURL).Placeholder("update-manifest.json 的 HTTPS 地址")
				ui.Row(c).Gap(8).Children(func() {
					if ui.Button(c, "检查更新").Disabled(n.busy).Clicked() {
						url := n.settings.UpdateManifestURL
						n.actionResult("检查更新", func() (string, error) { result, err := n.app.CheckForUpdates(url); return result.Message, err })
					}
					if ui.Button(c, "导出诊断").Disabled(n.busy).Clicked() {
						n.action("导出诊断", func() error { _, err := n.app.ExportDiagnostics(); return err })
					}
				})
			case "tools":
				ui.Text(c, "图片识别与手动翻译").FontSize(17).Bold()
				ui.Text(c, "OCR 使用 Windows 本地引擎；翻译仅在点击后发送文字。").FontSize(11).TextColor(t.TextMuted)
				ui.TextInput(c, &n.tools.OCRLanguage).Placeholder("OCR 语言，例如 zh-Hans-CN；留空自动选择").Label("OCR 语言")
				ui.TextInput(c, &n.tools.Endpoint).Placeholder("兼容 Chat Completions 的 HTTPS API 地址").Label("翻译接口地址")
				ui.TextInput(c, &n.tools.Model).Placeholder("模型名称").Label("翻译模型")
				placeholder := "API Key"
				if n.tools.HasAPIKey {
					placeholder = "已保存 Key；留空保留"
				}
				ui.TextInput(c, &n.tools.APIKey).Password().Placeholder(placeholder).Label("API Key")
				ui.Checkbox(c, &n.tools.ClearAPIKey, "移除已保存的 Key")
				ui.TextInput(c, &n.tools.TargetLanguage).Placeholder("目标语言").Label("翻译目标语言")
			}
		})
	})
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Text(c, n.status).SingleLine().Grow(1).FontSize(11).TextColor(t.TextMuted)
		if ui.Button(c, "返回").Disabled(n.busy).Clicked() {
			n.closeSettings()
		}
		if ui.PrimaryButton(c, "保存设置").Disabled(n.busy).Clicked() {
			n.saveSettings()
		}
	})
}

func nativeHotkeyKey(vk int) string {
	if vk >= 0x70 && vk <= 0x87 {
		return fmt.Sprintf("F%d", vk-0x6f)
	}
	return string(rune(vk))
}
func nativeHotkeyCode(text string) (int, bool) {
	text = strings.ToUpper(strings.TrimSpace(text))
	if strings.HasPrefix(text, "F") && len(text) > 1 {
		if n, err := strconv.Atoi(text[1:]); err == nil && n >= 1 && n <= 24 {
			return 0x6f + n, true
		}
	}
	if len(text) == 1 && (text[0] >= 'A' && text[0] <= 'Z' || text[0] >= '0' && text[0] <= '9') {
		return int(text[0]), true
	}
	return 0, false
}

func nativeIntField(c *ui.Context, label string, value *int, minValue, maxValue int) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(12).Grow(1)
		v := float64(*value)
		if ui.NumberInput(c, &v, float64(minValue), float64(maxValue), 1).Width(110).Changed() {
			*value = int(v)
		}
	})
}

func (n *nativeUI) saveSettings() {
	settings, tools, baseline, oldTools := n.settings, n.tools, n.savedSettings, n.savedTools
	settings.ExcludedApps = strings.Split(n.excludedApps, "\n")
	settings.ExcludedWindowTitles = strings.Split(n.excludedTitles, "\n")
	n.action("保存设置", func() error {
		// The native screen is the only settings editor; tray pause is merged
		// through a patch consisting solely of fields changed by this screen.
		patch := nativeSettingsPatch(baseline, settings)
		saved, err := n.app.PatchAppSettings(patch)
		if err != nil {
			return err
		}
		savedTools := oldTools
		if tools != oldTools {
			savedTools, err = n.app.SaveTextToolsSettings(tools)
		}
		n.update(func() {
			n.settings = saved
			if err == nil {
				n.tools = savedTools
				n.savedTools = savedTools
			}
			if err == nil {
				n.settingsOpen = false
				if !n.compact {
					n.openDetail()
				}
				n.focusSearch = true
			}
		})
		return err
	})
}

func nativeSettingsPatch(before, after AppSettings) map[string]interface{} {
	encode := func(value AppSettings) map[string]interface{} {
		data, _ := json.Marshal(value)
		var fields map[string]interface{}
		_ = json.Unmarshal(data, &fields)
		return fields
	}
	old, next := encode(before), encode(after)
	for key, value := range next {
		if key == "startAtLoginBlocked" || reflect.DeepEqual(old[key], value) {
			delete(next, key)
		}
	}
	return next
}

func (n *nativeUI) startTextTool() {
	n.toolOpen = true
	n.toolResult = ""
	if n.detail.Type == "text" {
		if utf8.RuneCountInString(n.detail.Content) > 20000 {
			n.toolOpen = false
			n.status = "原文超过翻译上限（20,000 字），请先复制需要翻译的片段"
			n.statusError = true
			n.statusUntil = time.Now().Add(8 * time.Second)
			return
		}
		n.toolResult = n.detail.Content
		return
	}
	id, language := n.detail.ID, n.tools.OCRLanguage
	// Once the text tool covers the preview, its decoded pixels are unused.
	n.detailImage = nil
	task := "native-ocr-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	n.busyTask = task
	n.action("识别文字", func() error {
		// Release the preview's now-unreachable pixels before loading the OCR
		// model in the helper. Do this off the UI thread and only per OCR task.
		debug.FreeOSMemory()
		// The helper now owns the work. Let Windows evict the main window's
		// cold pages while it displays a static progress view; no polling GC.
		_, _, _ = nativeTrimWorkingSet.Call(^uintptr(0), ^uintptr(0), ^uintptr(0), 0)
		result, err := n.app.RecognizeClipText(id, language, task)
		n.update(func() {
			if err == nil {
				n.toolResult = result.Text
			}
			n.busyTask = ""
		})
		return err
	})
}
func (n *nativeUI) toolView(c *ui.Context) {
	t := c.Theme()
	ui.Text(c, "识别与翻译").Bold().FontSize(14)
	ui.TextArea(c, &n.toolResult).ReadOnly(n.busy).Grow(1).MinHeight(0).Label("识别或翻译结果")
	ui.TextInput(c, &n.tools.TargetLanguage).Label("目标语言").Placeholder("目标语言")
	ui.Text(c, n.status).FontSize(11).TextColor(t.TextMuted)
	ui.Row(c).Gap(6).Children(func() {
		if n.busy {
			if ui.Button(c, "取消任务").Clicked() {
				n.app.CancelTextTask(n.busyTask)
			}
		} else {
			if ui.Button(c, "返回").Clicked() {
				n.toolOpen = false
				n.toolResult = ""
				if n.detail.Type == "image" {
					n.detail.ID = 0
					n.selectRow(n.selected)
				}
			}
			if ui.Button(c, "翻译").Disabled(strings.TrimSpace(n.toolResult) == "").Clicked() {
				text, target := n.toolResult, n.tools.TargetLanguage
				task := "native-translate-" + strconv.FormatInt(time.Now().UnixNano(), 36)
				n.busyTask = task
				n.action("翻译", func() error {
					result, err := n.app.TranslateText(text, target, task)
					n.update(func() {
						if err == nil {
							n.toolResult = result
						}
						n.busyTask = ""
					})
					return err
				})
			}
			ui.Spacer(c).Grow(1)
			if ui.PrimaryButton(c, "复制结果").Disabled(strings.TrimSpace(n.toolResult) == "").Clicked() {
				text := n.toolResult
				n.action("复制结果", func() error { return n.app.CopyTextResult(text) })
			}
		}
	})
}
