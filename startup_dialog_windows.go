package main

import (
	"syscall"
	"unsafe"
)

var (
	dlgUser32       = syscall.NewLazyDLL("user32.dll")
	procMessageBoxW = dlgUser32.NewProc("MessageBoxW")
)

const (
	mbOK            = 0x00000000
	mbIconError     = 0x00000010
	mbIconWarning   = 0x00000030
	mbSetForeground = 0x00010000
	mbTopMost       = 0x00040000
)

// showFatalStartupError shows a blocking native error box when the app cannot
// even establish a data directory, before the native UI event loop exists.
func showFatalStartupError(err error) {
	messageBox(appName+" 无法启动", err.Error(), mbOK|mbIconError)
}

func messageBox(title, text string, flags uint32) int {
	titlePtr, _ := syscall.UTF16PtrFromString(title)
	textPtr, _ := syscall.UTF16PtrFromString(text)
	ret, _, _ := procMessageBoxW.Call(
		0,
		uintptr(unsafe.Pointer(textPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		uintptr(flags|mbSetForeground|mbTopMost),
	)
	return int(ret)
}
