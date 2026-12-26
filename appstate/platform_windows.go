package appstate

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// IsApplication 检查目标是否为扩展名为 .exe 的普通文件，忽略扩展名大小写
func IsApplication(path string, info os.FileInfo) bool {
	return info.Mode().IsRegular() && strings.EqualFold(filepath.Ext(path), ".exe")
}

// openTerminal 通过 Windows Shell 在指定目录打开系统命令提示符，禁用自动运行命令并保持窗口打开
func openTerminal(dir string) error {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	// 由系统外壳启动控制台，避免命令提示符继承图形应用的空输入输出句柄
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
