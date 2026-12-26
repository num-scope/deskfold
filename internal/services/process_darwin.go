package services

import (
	"os/exec"
	"syscall"
)

// Shell 标明 macOS 实际用于运行服务命令的登录 shell 及参数
const Shell = "/bin/zsh -lc"
const psSelector = "-g"
const lsofPath = "/usr/sbin/lsof"

// serviceCommand 用登录模式的 zsh 解释前台命令，为服务建立独立进程组以便按组采样和停止
func serviceCommand(command string) *exec.Cmd {
	cmd := exec.Command("/bin/zsh", "-lc", command)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}
