//go:build windows

package main

// The Windows "Open" dialog (IFileOpenDialog), called directly.
//
// It replaces github.com/harry1453/go-common-file-dialog, which crashes when
// built with Go 1.26: it calls syscall.Syscall with an argument count of 1
// while passing 2 arguments, and Go 1.26 now really passes only the
// announced count, so the dialog received garbage for its parent window,
// title and folder. Everything here goes through SyscallN and checks every
// HRESULT.

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ole32                           = windows.NewLazySystemDLL("ole32.dll")
	shell32                         = windows.NewLazySystemDLL("shell32.dll")
	procCoCreateInstance            = ole32.NewProc("CoCreateInstance")
	procCoTaskMemFree               = ole32.NewProc("CoTaskMemFree")
	procSHCreateItemFromParsingName = shell32.NewProc("SHCreateItemFromParsingName")

	clsidFileOpenDialog = windows.GUID{Data1: 0xDC1C5A9C, Data2: 0xE88A, Data3: 0x4DDE, Data4: [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	iidFileOpenDialog   = windows.GUID{Data1: 0xD57C7288, Data2: 0xD4AD, Data3: 0x4768, Data4: [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}
	iidShellItem        = windows.GUID{Data1: 0x43826D1E, Data2: 0xE718, Data3: 0x42EE, Data4: [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE}}

	errDialogCancelled = errors.New("cancelled")
)

// vtable slots
const (
	vtRelease = 2
	// IFileOpenDialog (IModalWindow, IFileDialog)
	fdShow          = 3
	fdSetFileTypes  = 4
	fdSetOptions    = 9
	fdGetOptions    = 10
	fdSetFolder     = 12
	fdSetTitle      = 17
	fdGetResult     = 20
	fdSetClientGuid = 24
	fdGetResults    = 27
	// IShellItem
	siGetDisplayName = 5
	// IShellItemArray
	siaGetCount  = 7
	siaGetItemAt = 8

	fosPickFolders       = 0x20
	fosForceFileSystem   = 0x40
	fosAllowMultiselect  = 0x200
	fosPathMustExist     = 0x800
	fosFileMustExist     = 0x1000
	sigdnFileSysPath     = 0x80058000
	hrCancelled          = 0x800704C7 // HRESULT_FROM_WIN32(ERROR_CANCELLED)
	clsctxInprocServer   = 0x1
	fileDialogRoleFolder = 1
	fileDialogRoleZips   = 2
)

type comObj unsafe.Pointer

func comCall(obj comObj, slot int, args ...uintptr) uint32 {
	vtbl := *(*unsafe.Pointer)(obj)
	fn := *(*uintptr)(unsafe.Add(vtbl, uintptr(slot)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{uintptr(obj)}, args...)...)
	return uint32(r)
}

func hrErr(what string, hr uint32) error {
	if hr == hrCancelled {
		return errDialogCancelled
	}
	if int32(hr) < 0 {
		return fmt.Errorf("%s : erreur 0x%08X", what, hr)
	}
	return nil
}

type fileFilter struct{ name, pattern string }

// openDialog shows the Windows "Open" dialog and returns the chosen paths
// (nil if cancelled). folders picks folders instead of files.
func openDialog(owner uintptr, title, startDir string, folders bool, filters []fileFilter, role int) ([]string, error) {
	var dlg comObj
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidFileOpenDialog)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidFileOpenDialog)), uintptr(unsafe.Pointer(&dlg)))
	if err := hrErr("CoCreateInstance", uint32(hr)); err != nil {
		return nil, err
	}
	defer comCall(dlg, vtRelease)

	var opts uint32
	if err := hrErr("GetOptions", comCall(dlg, fdGetOptions, uintptr(unsafe.Pointer(&opts)))); err != nil {
		return nil, err
	}
	opts |= fosForceFileSystem | fosPathMustExist
	if folders {
		opts |= fosPickFolders
	} else {
		opts |= fosAllowMultiselect | fosFileMustExist
	}
	if err := hrErr("SetOptions", comCall(dlg, fdSetOptions, uintptr(opts))); err != nil {
		return nil, err
	}

	// Each use keeps its own last folder.
	guid := windows.GUID{Data1: 0x6A1E4C10, Data2: 0x3B7D, Data3: 0x4F21, Data4: [8]byte{0x9C, 0x55, 0x1D, 0x0E, 0x7A, 0x42, 0x10, byte(role)}}
	comCall(dlg, fdSetClientGuid, uintptr(unsafe.Pointer(&guid)))

	t, _ := windows.UTF16PtrFromString(title)
	comCall(dlg, fdSetTitle, uintptr(unsafe.Pointer(t)))

	if len(filters) > 0 && !folders {
		type spec struct{ name, pattern *uint16 }
		specs := make([]spec, len(filters))
		for i, f := range filters {
			specs[i].name, _ = windows.UTF16PtrFromString(f.name)
			specs[i].pattern, _ = windows.UTF16PtrFromString(f.pattern)
		}
		comCall(dlg, fdSetFileTypes, uintptr(len(specs)), uintptr(unsafe.Pointer(&specs[0])))
		runtime.KeepAlive(specs)
	}

	if startDir != "" {
		if p, err := windows.UTF16PtrFromString(startDir); err == nil {
			var item comObj
			r, _, _ := procSHCreateItemFromParsingName.Call(uintptr(unsafe.Pointer(p)), 0,
				uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&item)))
			if int32(r) >= 0 && item != nil {
				comCall(dlg, fdSetFolder, uintptr(item))
				comCall(item, vtRelease)
			}
		}
	}

	if err := hrErr("Show", comCall(dlg, fdShow, owner)); err != nil {
		if errors.Is(err, errDialogCancelled) {
			return nil, nil
		}
		return nil, err
	}

	if folders {
		var item comObj
		if err := hrErr("GetResult", comCall(dlg, fdGetResult, uintptr(unsafe.Pointer(&item)))); err != nil {
			return nil, err
		}
		defer comCall(item, vtRelease)
		p, err := itemPath(item)
		if err != nil {
			return nil, err
		}
		return []string{p}, nil
	}

	var arr comObj
	if err := hrErr("GetResults", comCall(dlg, fdGetResults, uintptr(unsafe.Pointer(&arr)))); err != nil {
		return nil, err
	}
	defer comCall(arr, vtRelease)
	var n uint32
	if err := hrErr("GetCount", comCall(arr, siaGetCount, uintptr(unsafe.Pointer(&n)))); err != nil {
		return nil, err
	}
	var out []string
	for i := uint32(0); i < n; i++ {
		var item comObj
		if err := hrErr("GetItemAt", comCall(arr, siaGetItemAt, uintptr(i), uintptr(unsafe.Pointer(&item)))); err != nil {
			return nil, err
		}
		p, err := itemPath(item)
		comCall(item, vtRelease)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func itemPath(item comObj) (string, error) {
	var s *uint16
	if err := hrErr("GetDisplayName", comCall(item, siGetDisplayName, sigdnFileSysPath, uintptr(unsafe.Pointer(&s)))); err != nil {
		return "", err
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(s)))
	return windows.UTF16PtrToString(s), nil
}
