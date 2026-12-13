//go:build windows

package main

// The window: a Windows 11 style HTML page
// (ui/index.html) shown by Microsoft Edge WebView2, which is part of
// Windows 11 (and of every up-to-date Windows 10).

import (
	_ "embed"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

//go:embed ui/index.html
var indexHTML string

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	dwmapi = windows.NewLazySystemDLL("dwmapi.dll")

	procSetWindowLongPtrW     = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProcW       = user32.NewProc("CallWindowProcW")
	procPostMessageW          = user32.NewProc("PostMessageW")
	procGetDpiForSystem       = user32.NewProc("GetDpiForSystem")
	procGetSystemMetrics      = user32.NewProc("GetSystemMetrics")
	procOpenClipboard         = user32.NewProc("OpenClipboard")
	procCloseClipboard        = user32.NewProc("CloseClipboard")
	procEmptyClipboard        = user32.NewProc("EmptyClipboard")
	procSetClipboardData      = user32.NewProc("SetClipboardData")
	procDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
	procGlobalAlloc           = kernel32.NewProc("GlobalAlloc")
	procGlobalLock            = kernel32.NewProc("GlobalLock")
	procGlobalUnlock          = kernel32.NewProc("GlobalUnlock")
	procGlobalFree            = kernel32.NewProc("GlobalFree")
)

const (
	wmClose         = 0x0010
	wmSettingChange = 0x001A
	gwlpWndProc     = ^uintptr(3) // -4
)

func init() { runtime.LockOSThread() } // WebView2 and COM live on the main thread

func main() {
	// The window has no console: a Go crash would vanish silently. Keep it
	// in logs\crash.log instead.
	if err := os.MkdirAll(logsDir(), 0o755); err == nil {
		if f, err := os.OpenFile(filepath.Join(logsDir(), "crash.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			_ = debug.SetCrashOutput(f, debug.CrashOptions{})
			f.Close() // SetCrashOutput keeps its own copy
		}
	}

	a := &app{s: loadSettings()}
	if a.s.Lang == "" {
		a.s.Lang = systemLang()
	}
	english.Store(a.s.Lang == "en")
	a.key, a.admin = unprotect(a.s.APIKeyEnc), unprotect(a.s.AdminKeyEnc)

	dark := systemDark()
	bg := "FFF3F3F3"
	if dark {
		bg = "FF202020"
	}
	// Avoids a white flash before the page is painted (neutral grey, so the
	// byte order of the value does not matter).
	_ = os.Setenv("WEBVIEW2_DEFAULT_BACKGROUND_COLOR", bg)

	scale := 1.0
	if procGetDpiForSystem.Find() == nil { // Windows 10 1607 and later
		if r, _, _ := procGetDpiForSystem.Call(); r >= 96 {
			scale = float64(r) / 96
		}
	}
	sw, sh := screenSize()
	width := min(int(1220*scale), sw*94/100)
	height := min(int(840*scale), sh*90/100)

	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     os.Getenv("UNIVERSAL_IMPORTER_DEBUG") != "",
		DataPath:  filepath.Join(localDir(), "WebView2"),
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  appTitle,
			Width:  uint(width),
			Height: uint(height),
			IconId: 1,
			Center: true,
		},
	})
	if w == nil {
		noWebView2()
		os.Exit(1)
	}
	a.w = w
	a.hwnd = uintptr(w.Window())
	a.tb = &taskbar{hwnd: a.hwnd}
	w.SetSize(min(int(860*scale), width), min(int(600*scale), height), webview2.HintMin)
	a.applyTitleBar()
	a.subclass()
	a.bind()
	a.dropOK = enableDrop(w, a.dropped)
	w.SetHtml(indexHTML)
	w.Run()
	a.saveNow()
}

func noWebView2() {
	msg := T("Cette fenêtre a besoin de Microsoft Edge WebView2, qui fait partie de Windows 11 mais semble absent ici.\n\nOuvrir la page de téléchargement de Microsoft ?")
	title, _ := windows.UTF16PtrFromString(appTitle)
	text, _ := windows.UTF16PtrFromString(msg)
	const mbYesNo, mbIconWarning, idYes = 0x4, 0x30, 6
	if r, _ := windows.MessageBox(0, text, title, mbYesNo|mbIconWarning); r == idYes {
		openPath("https://go.microsoft.com/fwlink/p/?LinkId=2124703")
	}
}

func screenSize() (int, int) {
	const smCxScreen, smCyScreen = 0, 1
	x, _, _ := procGetSystemMetrics.Call(smCxScreen)
	y, _, _ := procGetSystemMetrics.Call(smCyScreen)
	if x == 0 || y == 0 {
		return 1920, 1080
	}
	return int(x), int(y)
}

// --- theme --------------------------------------------------------------

func systemDark() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err == nil && v == 0
}

// accentColors returns the Windows accent colour as Windows 11 apps use it:
// a darker shade on a light background, a lighter one on a dark background.
// Empty strings mean "keep the default blue".
func accentColors() (light, dark string) {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Explorer\Accent`, registry.QUERY_VALUE)
	if err != nil {
		return "", ""
	}
	defer k.Close()
	p, _, err := k.GetBinaryValue("AccentPalette")
	if err != nil || len(p) < 32 {
		return "", ""
	}
	// 8 colours of 4 bytes (R, G, B, A), lightest first; 3 is the accent.
	c := func(i int) string { return fmt.Sprintf("#%02x%02x%02x", p[i*4], p[i*4+1], p[i*4+2]) }
	return c(4), c(1)
}

func (a *app) applyTitleBar() {
	dark := systemDark()
	var on uint32
	caption := uint32(0x00F3F3F3) // COLORREF 0x00BBGGRR
	if dark {
		on, caption = 1, 0x00202020
	}
	if procDwmSetWindowAttribute.Find() != nil {
		return
	}
	const useImmersiveDarkMode, captionColor = 20, 35
	_, _, _ = procDwmSetWindowAttribute.Call(a.hwnd, useImmersiveDarkMode, uintptr(unsafe.Pointer(&on)), 4)
	_, _, _ = procDwmSetWindowAttribute.Call(a.hwnd, captionColor, uintptr(unsafe.Pointer(&caption)), 4)
}

// --- window procedure: confirm before closing during an upload -----------

var origWndProc uintptr

func (a *app) subclass() {
	cb := windows.NewCallback(func(hwnd, msg, wp, lp uintptr) uintptr {
		switch msg {
		case wmClose:
			if !a.allowClose && a.busy() {
				if !a.closeAfter {
					a.emit("confirmClose", nil)
				}
				return 0
			}
			a.saveNow()
		case wmSettingChange:
			if lp != 0 && windows.UTF16PtrToString(*(**uint16)(unsafe.Pointer(&lp))) == "ImmersiveColorSet" {
				a.applyTitleBar()
				l, d := accentColors()
				a.emit("theme", map[string]string{"accentLight": l, "accentDark": d})
			}
		}
		r, _, _ := procCallWindowProcW.Call(origWndProc, hwnd, msg, wp, lp)
		return r
	})
	origWndProc, _, _ = procSetWindowLongPtrW.Call(a.hwnd, gwlpWndProc, cb)
}

func (a *app) postClose() {
	_, _, _ = procPostMessageW.Call(a.hwnd, wmClose, 0, 0)
}

// --- clipboard -------------------------------------------------------------

func setClipboard(s string) error {
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return err
	}
	if r, _, e := procOpenClipboard.Call(0); r == 0 {
		return e
	}
	defer procCloseClipboard.Call()
	_, _, _ = procEmptyClipboard.Call()
	const gmemMoveable, cfUnicodeText = 0x0002, 13
	size := uintptr(len(u) * 2)
	h, _, e := procGlobalAlloc.Call(gmemMoveable, size)
	if h == 0 {
		return e
	}
	p, _, e := procGlobalLock.Call(h)
	if p == 0 {
		procGlobalFree.Call(h)
		return e
	}
	dst := unsafe.Slice(*(**byte)(unsafe.Pointer(&p)), size)
	for i, c := range u {
		binary.LittleEndian.PutUint16(dst[i*2:], c)
	}
	procGlobalUnlock.Call(h)
	if r, _, e := procSetClipboardData.Call(cfUnicodeText, h); r == 0 {
		procGlobalFree.Call(h)
		return e
	}
	return nil
}
