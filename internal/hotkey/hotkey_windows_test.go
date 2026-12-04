package hotkey

import (
	"errors"
	"syscall"
	"testing"
	"time"
)

func TestIsHotkeyOccupiedError(t *testing.T) {
	occupied := &RegisterHotkeyError{Err: syscall.Errno(1409), Occupied: true}
	if !IsHotkeyOccupiedError(occupied) {
		t.Fatal("IsHotkeyOccupiedError(occupied) = false, want true")
	}
	other := &RegisterHotkeyError{Err: syscall.Errno(1410), Occupied: false}
	if IsHotkeyOccupiedError(other) {
		t.Fatal("IsHotkeyOccupiedError(other) = true, want false")
	}
	if IsHotkeyOccupiedError(syscall.Errno(1409)) {
		// Raw errno also indicates ERROR_HOTKEY_ALREADY_REGISTERED.
	} else {
		t.Fatal("IsHotkeyOccupiedError(errno 1409) = false, want true")
	}
	if IsHotkeyOccupiedError(errors.New("boom")) {
		t.Fatal("IsHotkeyOccupiedError(generic) = true, want false")
	}
	if msg := occupied.Error(); msg == "" {
		t.Fatal("RegisterHotkeyError.Error() is empty")
	}
}

// Exercise the actual Windows registration/message loop without injecting a
// keyboard event into the user's desktop. This is not physical hotkey coverage.
func TestHotkeyWindowsMessageDeliveryAndShutdown(t *testing.T) {
	m := NewManager()
	if err := m.Start(ModControl|ModAlt|ModShift, 0x87); err != nil {
		t.Fatal(err)
	}
	defer m.Stop()
	m.mu.Lock()
	tid := m.threadID
	m.mu.Unlock()
	ok, _, err := procPostThreadMessage.Call(uintptr(tid), wmHotkey, hotkeyID, 0)
	if ok == 0 {
		t.Fatal(err)
	}
	select {
	case <-m.Events:
	case <-time.After(time.Second):
		t.Fatal("registered thread did not deliver its hotkey message")
	}
	m.Stop()
	m.mu.Lock()
	running := m.running
	m.mu.Unlock()
	if running {
		t.Fatal("hotkey registration survived stop")
	}
}
