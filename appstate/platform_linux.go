package appstate

import (
	"errors"
	"os"
	"os/exec"
)

// IsApplication 检查普通文件的执行权限和 ELF 文件头，避免将带执行权限的脚本当成应用
func IsApplication(path string, info os.FileInfo) bool {
	if !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var signature [4]byte
	_, err = f.ReadAt(signature[:], 0)
	return err == nil && string(signature[:]) == "\x7fELF"
}

// openTerminal 依次查找可用的系统终端，将指定目录作为终端进程的工作目录
func openTerminal(dir string) error {
	for _, name := range []string{"xdg-terminal-exec", "x-terminal-emulator", "gnome-terminal", "konsole", "xfce4-terminal", "kitty", "foot", "alacritty", "xterm"} {
		if path, err := exec.LookPath(name); err == nil {
			cmd := exec.Command(path)
			cmd.Dir = dir
			return launch(cmd)
		}
	}
	return errors.New("未找到可用的终端应用")
}
