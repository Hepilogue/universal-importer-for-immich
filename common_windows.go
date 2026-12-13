//go:build windows

package main

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

const appTitle = "Universal Importer for Immich"

func logsDir() string { return filepath.Join(localDir(), "logs") }

// systemLang is the language of the Windows interface: "fr" or "en".
func systemLang() string {
	langs, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	if err != nil {
		return "fr"
	}
	if len(langs) > 0 && strings.HasPrefix(strings.ToLower(langs[0]), "fr") {
		return "fr"
	}
	return "en"
}

func openPath(p string) {
	if p == "" {
		return
	}
	verb, _ := windows.UTF16PtrFromString("open")
	target, _ := windows.UTF16PtrFromString(p)
	_ = windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL)
}

// showInFolder opens Explorer on the folder of p, with p selected.
func showInFolder(p string) {
	verb, _ := windows.UTF16PtrFromString("open")
	exe, _ := windows.UTF16PtrFromString("explorer.exe")
	args, _ := windows.UTF16PtrFromString("/select,\"" + p + "\"")
	_ = windows.ShellExecute(0, verb, exe, args, nil, windows.SW_SHOWNORMAL)
}
