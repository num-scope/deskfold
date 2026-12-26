package appstate

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func IsApplication(path string, info os.FileInfo) bool {
	return info.Mode().IsRegular() && strings.EqualFold(filepath.Ext(path), ".exe")
}

func openTerminal(dir string) error {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	// Console applications inherit NUL from the GUI unless attached via the shell.
	file, err := windows.UTF16PtrFromString(filepath.Join(system, "cmd.exe"))
	if err != nil {
		return err
	}
	folder, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	flags, _ := windows.UTF16PtrFromString("/D /K")
	return windows.ShellExecute(0, nil, file, flags, folder, windows.SW_SHOWNORMAL)
}
