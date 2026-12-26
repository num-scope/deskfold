package services

import (
	"os/exec"
	"syscall"
)

// Shell 标明 Linux 实际用于运行服务命令的 shell 及参数
const Shell = "/bin/sh -c"
const psSelector = "-s"
const lsofPath = "lsof"

// serviceCommand 用系统 sh 解释前台命令并建立新会话，使启动进程同时成为会话和进程组的首进程
func serviceCommand(command string) *exec.Cmd {
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd
}
