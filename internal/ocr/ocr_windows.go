package ocr

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf16"

	"clipbox/internal/clipboard"
)

//go:embed recognize.ps1
var script string

type Result struct {
	Text     string `json:"text"`
	Language string `json:"language"`
	Scaled   bool   `json:"scaled"`
}

type Language struct {
	Tag  string `json:"tag"`
	Name string `json:"name"`
}

// Windows' OCR engine is loaded only for this request. The helper exits after
// recognition, leaving no model or additional runtime resident in ClipBox.
func Recognize(ctx context.Context, bmp []byte, language string) (Result, error) {
	file, err := os.CreateTemp("", "clipbox-ocr-*.bmp")
	if err != nil {
		return Result{}, fmt.Errorf("无法创建识别临时文件")
	}
	path := file.Name()
	defer os.Remove(path)
	_, writeErr := file.Write(bmp)
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		return Result{}, fmt.Errorf("无法写入识别临时文件")
	}
	return RecognizeFile(ctx, path, language)
}

// RecognizeFile passes an existing DIB/BMP file to the short-lived native
// worker. The main application never reads or duplicates the full screenshot.
func RecognizeFile(ctx context.Context, path, language string) (Result, error) {
	output, err := run(ctx, "recognize", path, language)
	if err != nil {
		return Result{}, err
	}
	var result Result
	if err := json.Unmarshal(output, &result); err != nil {
		return Result{}, fmt.Errorf("无法读取 OCR 结果")
	}
	result.Text = normalizeText(result.Text)
	return result, nil
}

func Languages(ctx context.Context) ([]Language, error) {
	output, err := run(ctx, "languages", "", "")
	if err != nil {
		return nil, err
	}
	var languages []Language
	if err := json.Unmarshal(output, &languages); err != nil {
		return nil, fmt.Errorf("无法读取系统 OCR 语言")
	}
	return languages, nil
}

func run(ctx context.Context, mode, path, language string) ([]byte, error) {
	if os.Getenv("CLIPBOX_OCR_POWERSHELL") != "1" {
		executable, err := os.Executable()
		if err != nil {
			return nil, err
		}
		// The release includes this tiny helper: it does not link the UI,
		// database or HTTP/TLS stack. Tests/development can use the main binary.
		helper := filepath.Join(filepath.Dir(executable), "ClipBox-ocr.exe")
		if info, statErr := os.Stat(helper); statErr == nil && !info.IsDir() {
			executable = helper
		}
		cmd := exec.CommandContext(ctx, executable, "--ocr-native-worker")
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
		cmd.Env = append(os.Environ(), "CLIPBOX_OCR_MODE="+mode, "CLIPBOX_OCR_IMAGE="+path, "CLIPBOX_OCR_LANGUAGE="+language)
		var output, stderr bytes.Buffer
		cmd.Stdout = &output
		cmd.Stderr = &stderr
		err = cmd.Run()
		if ctx.Err() != nil {
			return nil, fmt.Errorf("识别已取消或超时")
		}
		if err == nil && output.Len() > 0 {
			return bytes.TrimSpace(output.Bytes()), nil
		}
		if strings.Contains(stderr.String(), "OCR_LANGUAGE_UNAVAILABLE") {
			return nil, fmt.Errorf("系统没有可用的 OCR 语言，请在 Windows 设置中安装文字识别组件")
		}
		// Legacy/unusual DIB formats retain the system decoder fallback.
		if !strings.Contains(stderr.String(), "OCR_IMAGE_FORMAT_UNSUPPORTED") {
			return nil, fmt.Errorf("Windows 文字识别失败: %s", strings.TrimSpace(stderr.String()))
		}
	}
	if mode == "recognize" {
		// The PowerShell decoder expects a BMP container, while new capture
		// files contain a bare DIB. Add its 14-byte header without reading the
		// whole image into memory, only for unusual-format fallback.
		if file, err := os.Open(path); err == nil {
			var signature [2]byte
			_, _ = file.ReadAt(signature[:], 0)
			if signature != [2]byte{'B', 'M'} {
				info, statErr := file.Stat()
				var headerBytes [124]byte
				n, _ := file.ReadAt(headerBytes[:], 0)
				if statErr == nil {
					header, headerErr := clipboard.BMPFileHeader(headerBytes[:n], info.Size())
					if headerErr == nil {
						temp, tempErr := os.CreateTemp("", "clipbox-ocr-fallback-*.bmp")
						if tempErr == nil {
							defer os.Remove(temp.Name())
							_, writeErr := temp.Write(header[:])
							if writeErr == nil {
								_, writeErr = io.Copy(temp, file)
							}
							closeErr := temp.Close()
							if writeErr == nil && closeErr == nil {
								path = temp.Name()
							}
						}
					}
				}
			}
			file.Close()
		}
	}
	encoded := utf16.Encode([]rune(script))
	data := make([]byte, len(encoded)*2)
	for i, value := range encoded {
		binary.LittleEndian.PutUint16(data[i*2:], value)
	}
	// Resolve the system binary explicitly; never execute a PATH shadow.
	powershell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, powershell, "-NoLogo", "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(data))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	cmd.Env = append(os.Environ(), "CLIPBOX_OCR_MODE="+mode, "CLIPBOX_OCR_IMAGE="+path, "CLIPBOX_OCR_LANGUAGE="+language)
	var output, stderr bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("识别已取消或超时")
		}
		switch {
		case strings.Contains(stderr.String(), "OCR_LANGUAGE_UNAVAILABLE"):
			return nil, fmt.Errorf("系统没有可用的 OCR 语言，请在 Windows 设置 → 语言和区域中安装对应语言的文字识别组件")
		case strings.Contains(stderr.String(), "OCR_IMAGE_TOO_LARGE"):
			return nil, fmt.Errorf("图片尺寸超过系统 OCR 上限，请缩小截图范围后重试")
		default:
			return nil, fmt.Errorf("Windows 文字识别失败，请确认系统 OCR 语言组件可用且图片完整")
		}
	}
	return bytes.TrimSpace(bytes.TrimPrefix(output.Bytes(), []byte{0xef, 0xbb, 0xbf})), nil
}
