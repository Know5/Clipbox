package clipboard

import (
	"fmt"
	"io"
	"os"
)

// Populate the one buffer that Windows takes ownership of directly from disk.
// This avoids a second full-image Go allocation during copy/paste. Preparation
// happens before OpenClipboard, keeping its lock away from disk I/O.
func WriteDibFileToClipboard(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Size() < 40 || info.Size() > 50*1024*1024 {
		return fmt.Errorf("无效或过大的图片文件")
	}
	var header [124]byte
	n, _ := file.ReadAt(header[:], 0)
	if _, err := parseDibHeader(header[:n], info.Size()); err != nil {
		return err
	}
	size := int(info.Size())
	h, _, callErrno := procGlobalAlloc.Call(GMEM_MOVEABLE, uintptr(size))
	if h == 0 {
		return callError(callErrno)
	}
	owned := true
	defer func() {
		if owned {
			procGlobalFree.Call(h)
		}
	}()
	ptr, _, callErrno := procGlobalLock.Call(h)
	if ptr == 0 {
		return callError(callErrno)
	}
	_, err = io.ReadFull(file, byteSliceFromPointer(ptr, size))
	procGlobalUnlock.Call(h)
	if err != nil {
		return err
	}
	ok, _, callErrno := procOpenClipboard.Call(0)
	if ok == 0 {
		return callError(callErrno)
	}
	defer procCloseClipboard.Call()
	ok, _, callErrno = procEmptyClipboard.Call()
	if ok == 0 {
		return callError(callErrno)
	}
	ok, _, callErrno = procSetClipboardData.Call(CF_DIB, h)
	if ok == 0 {
		return callError(callErrno)
	}
	owned = false
	recordSelfWriteSeq()
	return nil
}
