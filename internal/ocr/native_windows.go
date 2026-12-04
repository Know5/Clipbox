package ocr

// The small WinRT ABI surface below follows Microsoft's public interface
// definitions for Windows.Media.Ocr, Globalization.Language, and
// Graphics.Imaging.SoftwareBitmap. Every acquired interface/HSTRING is released
// on the same MTA thread. The worker exits after each user-requested operation.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"clipbox/internal/clipboard"
	"golang.org/x/sys/windows"
)

var (
	combase            = syscall.NewLazyDLL("combase.dll")
	roInitialize       = combase.NewProc("RoInitialize")
	roUninitialize     = combase.NewProc("RoUninitialize")
	roFactory          = combase.NewProc("RoGetActivationFactory")
	createHString      = combase.NewProc("WindowsCreateString")
	deleteHString      = combase.NewProc("WindowsDeleteString")
	readHString        = combase.NewProc("WindowsGetStringRawBuffer")
	copyRTMemory       = syscall.NewLazyDLL("kernel32.dll").NewProc("RtlMoveMemory")
	iidOCREngine       = windows.GUID{Data1: 0x5bffa85a, Data2: 0x3384, Data3: 0x3540, Data4: [8]byte{0x99, 0x40, 0x69, 0x91, 0x20, 0xd4, 0x28, 0xa8}}
	iidLanguageFactory = windows.GUID{Data1: 0x9b0252ac, Data2: 0x0c27, Data3: 0x44f8, Data4: [8]byte{0xb7, 0x92, 0x97, 0x93, 0xfb, 0x66, 0xc6, 0x3e}}
	iidBitmapFactory   = windows.GUID{Data1: 0xc99feb69, Data2: 0x2d62, Data3: 0x4d47, Data4: [8]byte{0xa6, 0xb3, 0x4f, 0xdb, 0x6a, 0x07, 0xfd, 0xf8}}
	iidBufferFactory   = windows.GUID{Data1: 0x71af914d, Data2: 0xc10f, Data3: 0x484b, Data4: [8]byte{0xbc, 0x50, 0x14, 0xbc, 0x62, 0x3b, 0x3a, 0x27}}
	iidBufferAccess    = windows.GUID{Data1: 0x905a0fef, Data2: 0xbc53, Data3: 0x11df, Data4: [8]byte{0x8c, 0x49, 0, 0x1e, 0x4f, 0xc6, 0x86, 0xda}}
	iidAsyncInfo       = windows.GUID{Data1: 0x36, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
)

type rtObject struct{ vtbl *[24]uintptr }

//go:uintptrescapes
func (p *rtObject) call(slot int, args ...uintptr) error {
	if p == nil {
		return fmt.Errorf("Windows OCR interface unavailable")
	}
	values := append([]uintptr{uintptr(unsafe.Pointer(p))}, args...)
	hr, _, _ := syscall.SyscallN(p.vtbl[slot], values...)
	if int32(hr) < 0 {
		return fmt.Errorf("Windows OCR HRESULT 0x%08x", uint32(hr))
	}
	return nil
}
func (p *rtObject) release() {
	if p != nil {
		_, _, _ = syscall.SyscallN(p.vtbl[2], uintptr(unsafe.Pointer(p)))
	}
}
func (p *rtObject) query(iid *windows.GUID) (*rtObject, error) {
	var out *rtObject
	err := p.call(0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	return out, err
}
func rtString(value string) (uintptr, error) {
	chars := utf16.Encode([]rune(value))
	var out uintptr
	var ptr *uint16
	if len(chars) > 0 {
		ptr = &chars[0]
	}
	hr, _, _ := createHString.Call(uintptr(unsafe.Pointer(ptr)), uintptr(len(chars)), uintptr(unsafe.Pointer(&out)))
	runtime.KeepAlive(chars)
	if int32(hr) < 0 {
		return 0, fmt.Errorf("cannot create Windows string")
	}
	return out, nil
}
func takeRTString(handle uintptr) string {
	if handle == 0 {
		return ""
	}
	defer deleteHString.Call(handle)
	var length uint32
	ptr, _, _ := readHString.Call(handle, uintptr(unsafe.Pointer(&length)))
	if ptr == 0 || length == 0 {
		return ""
	}
	units := make([]uint16, int(length))
	_, _, _ = copyRTMemory.Call(uintptr(unsafe.Pointer(&units[0])), ptr, uintptr(length)*2)
	return string(utf16.Decode(units))
}
func (p *rtObject) stringProperty(slot int) (string, error) {
	var handle uintptr
	err := p.call(slot, uintptr(unsafe.Pointer(&handle)))
	if err != nil {
		return "", err
	}
	return takeRTString(handle), nil
}
func activation(name string, iid *windows.GUID) (*rtObject, error) {
	h, err := rtString(name)
	if err != nil {
		return nil, err
	}
	defer deleteHString.Call(h)
	var out *rtObject
	hr, _, _ := roFactory.Call(h, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 {
		return nil, fmt.Errorf("Windows OCR component unavailable (0x%08x)", uint32(hr))
	}
	return out, nil
}

// RunWorker handles the internal helper before any clipboard/UI initialization.
// It returns false in the normal application and tests.
func RunWorker() bool {
	if len(os.Args) < 2 || os.Args[1] != "--ocr-native-worker" {
		return false
	}
	runtime.LockOSThread()
	hr, _, _ := roInitialize.Call(1)
	if int32(hr) < 0 {
		fmt.Fprint(os.Stderr, "OCR_INIT_FAILED")
		return true
	}
	defer roUninitialize.Call()
	runtime.GOMAXPROCS(1)
	debug.SetGCPercent(40)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	statics, err := activation("Windows.Media.Ocr.OcrEngine", &iidOCREngine)
	if err != nil {
		fmt.Fprint(os.Stderr, err)
		return true
	}
	defer statics.release()
	var value any
	if os.Getenv("CLIPBOX_OCR_MODE") == "languages" {
		value, err = nativeLanguages(statics)
	} else {
		value, err = nativeRecognize(ctx, statics, os.Getenv("CLIPBOX_OCR_IMAGE"), os.Getenv("CLIPBOX_OCR_LANGUAGE"))
	}
	if err != nil {
		fmt.Fprint(os.Stderr, err)
		return true
	}
	_ = json.NewEncoder(os.Stdout).Encode(value)
	return true
}

func nativeLanguages(statics *rtObject) ([]Language, error) {
	var list *rtObject
	if err := statics.call(7, uintptr(unsafe.Pointer(&list))); err != nil {
		return nil, err
	}
	defer list.release()
	var count uint32
	if err := list.call(7, uintptr(unsafe.Pointer(&count))); err != nil {
		return nil, err
	}
	result := make([]Language, 0, count)
	for i := uint32(0); i < count; i++ {
		var lang *rtObject
		if err := list.call(6, uintptr(i), uintptr(unsafe.Pointer(&lang))); err != nil {
			return nil, err
		}
		tag, err := lang.stringProperty(6)
		name, err2 := lang.stringProperty(8)
		lang.release()
		if err != nil {
			return nil, err
		}
		if err2 != nil {
			return nil, err2
		}
		result = append(result, Language{Tag: tag, Name: name})
	}
	return result, nil
}

func nativeRecognize(ctx context.Context, statics *rtObject, path, language string) (Result, error) {
	var result Result
	var engine *rtObject
	if language != "" {
		factory, err := activation("Windows.Globalization.Language", &iidLanguageFactory)
		if err != nil {
			return result, err
		}
		defer factory.release()
		tag, err := rtString(language)
		if err != nil {
			return result, err
		}
		defer deleteHString.Call(tag)
		var lang *rtObject
		if err := factory.call(6, tag, uintptr(unsafe.Pointer(&lang))); err != nil {
			return result, err
		}
		defer lang.release()
		if err := statics.call(9, uintptr(unsafe.Pointer(lang)), uintptr(unsafe.Pointer(&engine))); err != nil {
			return result, err
		}
	} else if err := statics.call(10, uintptr(unsafe.Pointer(&engine))); err != nil {
		return result, err
	}
	if engine == nil {
		return result, fmt.Errorf("OCR_LANGUAGE_UNAVAILABLE")
	}
	defer engine.release()
	var limit uint32
	if err := statics.call(6, uintptr(unsafe.Pointer(&limit))); err != nil {
		return result, err
	}
	file, err := os.Open(path)
	if err != nil {
		return result, fmt.Errorf("OCR_IMAGE_UNAVAILABLE")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return result, err
	}
	var signature [2]byte
	_, _ = file.ReadAt(signature[:], 0)
	var source io.ReaderAt = file
	size := info.Size()
	if signature == [2]byte{'B', 'M'} {
		source = io.NewSectionReader(file, 14, size-14)
		size -= 14
	}
	gray, scaled, err := clipboard.DIBGrayPreview(source, size, min(int(limit), 2048))
	if err != nil {
		return result, fmt.Errorf("OCR_IMAGE_FORMAT_UNSUPPORTED")
	}
	result.Scaled = scaled
	bufferFactory, err := activation("Windows.Storage.Streams.Buffer", &iidBufferFactory)
	if err != nil {
		return result, err
	}
	defer bufferFactory.release()
	var buffer *rtObject
	if err := bufferFactory.call(6, uintptr(len(gray.Pix)), uintptr(unsafe.Pointer(&buffer))); err != nil {
		return result, err
	}
	defer buffer.release()
	access, err := buffer.query(&iidBufferAccess)
	if err != nil {
		return result, err
	}
	var ptr *byte
	err = access.call(3, uintptr(unsafe.Pointer(&ptr)))
	if err != nil {
		access.release()
		return result, err
	}
	copy(unsafe.Slice(ptr, len(gray.Pix)), gray.Pix)
	access.release()
	if err := buffer.call(8, uintptr(len(gray.Pix))); err != nil {
		return result, err
	}
	bitmapFactory, err := activation("Windows.Graphics.Imaging.SoftwareBitmap", &iidBitmapFactory)
	if err != nil {
		return result, err
	}
	defer bitmapFactory.release()
	var bitmap *rtObject
	if err := bitmapFactory.call(7, 62, uintptr(gray.Rect.Dx()), uintptr(gray.Rect.Dy()), 2, uintptr(unsafe.Pointer(&bitmap))); err != nil {
		return result, err
	}
	defer bitmap.release()
	if err := bitmap.call(17, uintptr(unsafe.Pointer(buffer))); err != nil {
		return result, err
	}
	gray = nil
	debug.FreeOSMemory()
	var async *rtObject
	if err := engine.call(6, uintptr(unsafe.Pointer(bitmap)), uintptr(unsafe.Pointer(&async))); err != nil {
		return result, err
	}
	defer async.release()
	asyncInfo, err := async.query(&iidAsyncInfo)
	if err != nil {
		return result, err
	}
	defer asyncInfo.release()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		var status uint32
		if err := asyncInfo.call(7, uintptr(unsafe.Pointer(&status))); err != nil {
			return result, err
		}
		if status == 1 {
			break
		}
		if status > 1 {
			return result, fmt.Errorf("OCR_RECOGNITION_FAILED")
		}
		select {
		case <-ctx.Done():
			_ = asyncInfo.call(9)
			return result, ctx.Err()
		case <-ticker.C:
		}
	}
	var recognized *rtObject
	if err := async.call(8, uintptr(unsafe.Pointer(&recognized))); err != nil {
		return result, err
	}
	defer recognized.release()
	var lines *rtObject
	if err := recognized.call(6, uintptr(unsafe.Pointer(&lines))); err != nil {
		return result, err
	}
	defer lines.release()
	var count uint32
	if err := lines.call(7, uintptr(unsafe.Pointer(&count))); err != nil {
		return result, err
	}
	texts := make([]string, 0, count)
	for i := uint32(0); i < count; i++ {
		var line *rtObject
		if err := lines.call(6, uintptr(i), uintptr(unsafe.Pointer(&line))); err != nil {
			return result, err
		}
		text, err := line.stringProperty(7)
		line.release()
		if err != nil {
			return result, err
		}
		texts = append(texts, text)
	}
	result.Text = normalizeText(strings.Join(texts, "\n"))
	var lang *rtObject
	if err := engine.call(7, uintptr(unsafe.Pointer(&lang))); err == nil && lang != nil {
		result.Language, _ = lang.stringProperty(6)
		lang.release()
	}
	return result, nil
}
