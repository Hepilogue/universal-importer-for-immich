//go:build windows

package main

// Drag and drop of folders and files onto the window.
//
// A web page never sees the path of a dropped file. WebView2 can hand it to
// the host, though: the page sends the dropped File objects with
// chrome.webview.postMessageWithAdditionalObjects("drop", files), and the
// host reads each ICoreWebView2File's path from the message's
// AdditionalObjects (WebView2 Runtime 1.0.1518 and later).
//
// go-webview2 does not expose the message's extra objects, so we register
// a second WebMessageReceived handler of our own on its ICoreWebView2.
// Interface ids and vtable slots come from WebView2.h of the WebView2 SDK.
// Whatever fails, drag and drop is simply unavailable: the page then says
// to use the buttons, as before.

import (
	"reflect"
	"syscall"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

var (
	iidWebMessageArgs2 = windows.GUID{Data1: 0x06FC7AB7, Data2: 0xC90C, Data3: 0x4297, Data4: [8]byte{0x93, 0x89, 0x33, 0xCA, 0x01, 0xCF, 0x6D, 0x5E}}
	iidWebView2File    = windows.GUID{Data1: 0xF2C19559, Data2: 0x6BC1, Data3: 0x4583, Data4: [8]byte{0xA7, 0x57, 0x90, 0x02, 0x1B, 0xE9, 0xAF, 0xEC}}
)

const (
	vtQueryInterface = 0
	// ICoreWebView2Controller
	ctlGetCoreWebView2 = 25
	// ICoreWebView2
	wvAddWebMessageReceived = 34
	// ICoreWebView2WebMessageReceivedEventArgs(2)
	argTryGetString         = 5
	argGetAdditionalObjects = 6
	// ICoreWebView2ObjectCollectionView
	colGetCount        = 3
	colGetValueAtIndex = 4
	// ICoreWebView2File
	fileGetPath = 3
)

// dropHandler is a COM ICoreWebView2WebMessageReceivedEventHandler.
type dropHandler struct {
	vtbl *dropHandlerVtbl
}

type dropHandlerVtbl struct {
	QueryInterface, AddRef, Release, Invoke uintptr
}

var (
	dropVtbl = &dropHandlerVtbl{
		QueryInterface: syscall.NewCallback(func(this, riid, out uintptr) uintptr {
			if out != 0 {
				**(**uintptr)(unsafe.Pointer(&out)) = this
			}
			return 0
		}),
		AddRef:  syscall.NewCallback(func(this uintptr) uintptr { return 1 }),
		Release: syscall.NewCallback(func(this uintptr) uintptr { return 1 }),
		Invoke: syscall.NewCallback(func(this, sender, args uintptr) uintptr {
			if dropTarget != nil {
				dropTarget(dropPaths(args))
			}
			return 0
		}),
	}
	// kept here for the whole life of the program: WebView2 holds a
	// pointer to it that the garbage collector does not know about
	theDropHandler = &dropHandler{vtbl: dropVtbl}
	dropTarget     func([]string)
)

// asObj turns a COM pointer received as uintptr into a comObj without a
// uintptr to unsafe.Pointer conversion that go vet would reject.
func asObj(u uintptr) comObj { return *(*comObj)(unsafe.Pointer(&u)) }

// dropPaths reads the paths of a "drop" message; nil for any other message.
func dropPaths(args uintptr) (paths []string) {
	defer func() {
		if recover() != nil {
			paths = nil
		}
	}()
	if args == 0 {
		return nil
	}
	a := asObj(args)
	var s *uint16
	if int32(comCall(a, argTryGetString, uintptr(unsafe.Pointer(&s)))) < 0 || s == nil {
		return nil
	}
	msg := windows.UTF16PtrToString(s)
	procCoTaskMemFree.Call(uintptr(unsafe.Pointer(s)))
	if msg != "drop" {
		return nil
	}
	var a2 comObj
	if int32(comCall(a, vtQueryInterface, uintptr(unsafe.Pointer(&iidWebMessageArgs2)), uintptr(unsafe.Pointer(&a2)))) < 0 || a2 == nil {
		return nil
	}
	defer comCall(a2, vtRelease)
	var col comObj
	if int32(comCall(a2, argGetAdditionalObjects, uintptr(unsafe.Pointer(&col)))) < 0 || col == nil {
		return nil
	}
	defer comCall(col, vtRelease)
	var n uint32
	if int32(comCall(col, colGetCount, uintptr(unsafe.Pointer(&n)))) < 0 {
		return nil
	}
	for i := uint32(0); i < n && i < 1000; i++ {
		var u comObj
		if int32(comCall(col, colGetValueAtIndex, uintptr(i), uintptr(unsafe.Pointer(&u)))) < 0 || u == nil {
			continue
		}
		var f comObj
		hr := comCall(u, vtQueryInterface, uintptr(unsafe.Pointer(&iidWebView2File)), uintptr(unsafe.Pointer(&f)))
		comCall(u, vtRelease)
		if int32(hr) < 0 || f == nil {
			continue
		}
		var p *uint16
		if int32(comCall(f, fileGetPath, uintptr(unsafe.Pointer(&p)))) >= 0 && p != nil {
			if path := windows.UTF16PtrToString(p); path != "" {
				paths = append(paths, path)
			}
			procCoTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
		}
		comCall(f, vtRelease)
	}
	return paths
}

// enableDrop registers the handler; it returns false when it could not,
// and the page then keeps refusing drops. To be called on the window
// thread, after the window is created.
func enableDrop(w webview2.WebView, onDrop func([]string)) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	// go-webview2 keeps its *edge.Chromium in the unexported field "browser"
	v := reflect.ValueOf(w)
	if v.Kind() != reflect.Pointer || v.Elem().Kind() != reflect.Struct {
		return false
	}
	f := v.Elem().FieldByName("browser")
	if !f.IsValid() || !f.CanAddr() {
		return false
	}
	b := reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem().Interface()
	ch, _ := b.(*edge.Chromium)
	if ch == nil {
		return false
	}
	ctl := ch.GetController()
	if ctl == nil {
		return false
	}
	var core comObj
	if int32(comCall(comObj(unsafe.Pointer(ctl)), ctlGetCoreWebView2, uintptr(unsafe.Pointer(&core)))) < 0 || core == nil {
		return false
	}
	defer comCall(core, vtRelease)
	var token int64
	if int32(comCall(core, wvAddWebMessageReceived, uintptr(unsafe.Pointer(theDropHandler)), uintptr(unsafe.Pointer(&token)))) < 0 {
		return false
	}
	dropTarget = onDrop
	return true
}
