//go:build windows

package main

// Small Windows integrations around a long upload: keep the computer awake,
// show the progress on the taskbar button, flash the button at the end.
// Everything here runs on the window thread (the one that owns the window
// and initialised COM), and every failure is silent: these are comforts.

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procSetThreadExecutionState = kernel32.NewProc("SetThreadExecutionState")
	procFlashWindowEx           = user32.NewProc("FlashWindowEx")
	procGetForegroundWindow     = user32.NewProc("GetForegroundWindow")

	clsidTaskbarList = windows.GUID{Data1: 0x56FDF344, Data2: 0xFD6D, Data3: 0x11D0, Data4: [8]byte{0x95, 0x8A, 0x00, 0x60, 0x97, 0xC9, 0xA0, 0x90}}
	iidTaskbarList3  = windows.GUID{Data1: 0xEA1AFB91, Data2: 0x9E28, Data3: 0x4B86, Data4: [8]byte{0x90, 0xE9, 0x9E, 0x9F, 0x8A, 0x5E, 0xEE, 0x84}}
)

const (
	esContinuous     = 0x80000000
	esSystemRequired = 0x00000001

	// ITaskbarList3 vtable: IUnknown (0-2), ITaskbarList (3-7),
	// ITaskbarList2 (8), then SetProgressValue, SetProgressState.
	tbHrInit           = 3
	tbSetProgressValue = 9
	tbSetProgressState = 10

	TaskbarNone          = 0x0
	TaskbarIndeterminate = 0x1
	TaskbarNormal        = 0x2
	TaskbarError         = 0x4
	TaskbarPaused        = 0x8

	flashwAll       = 0x3
	flashwTimerNoFG = 0xC
)

// keepAwake stops Windows from going to sleep while on is true. The screen
// may still turn off. The request belongs to the calling thread, so it must
// always be made from the window thread.
func keepAwake(on bool) {
	if procSetThreadExecutionState.Find() != nil {
		return
	}
	if on {
		procSetThreadExecutionState.Call(esContinuous | esSystemRequired)
	} else {
		procSetThreadExecutionState.Call(esContinuous)
	}
}

type taskbar struct {
	hwnd  uintptr
	obj   comObj
	tried bool
}

func (t *taskbar) get() comObj {
	if t.obj != nil || t.tried {
		return t.obj
	}
	t.tried = true
	var p comObj
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidTaskbarList)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidTaskbarList3)), uintptr(unsafe.Pointer(&p)))
	if int32(hr) < 0 || p == nil {
		return nil
	}
	if int32(comCall(p, tbHrInit)) < 0 {
		comCall(p, vtRelease)
		return nil
	}
	t.obj = p
	return p
}

// state sets the look of the progress on the taskbar button.
func (t *taskbar) state(s int) {
	if t == nil || t.hwnd == 0 {
		return
	}
	if p := t.get(); p != nil {
		comCall(p, tbSetProgressState, t.hwnd, uintptr(s))
	}
}

// value shows done/total on the taskbar button.
func (t *taskbar) value(done, total int) {
	if t == nil || t.hwnd == 0 || total <= 0 {
		return
	}
	if p := t.get(); p != nil {
		comCall(p, tbSetProgressValue, t.hwnd, uintptr(done), uintptr(total))
	}
}

// flash makes the taskbar button blink until the window is brought to the
// front; nothing happens if it already is.
func flash(hwnd uintptr) {
	if hwnd == 0 || procFlashWindowEx.Find() != nil {
		return
	}
	if fg, _, _ := procGetForegroundWindow.Call(); fg == hwnd {
		return
	}
	info := struct {
		size    uint32
		hwnd    uintptr
		flags   uint32
		count   uint32
		timeout uint32
	}{hwnd: hwnd, flags: flashwAll | flashwTimerNoFG}
	info.size = uint32(unsafe.Sizeof(info))
	procFlashWindowEx.Call(uintptr(unsafe.Pointer(&info)))
}
