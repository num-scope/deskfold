package services

import (
	"os/exec"
	"syscall"
)

const Shell = "/bin/zsh -lc"
const psSelector = "-g"
const lsofPath = "/usr/sbin/lsof"

func serviceCommand(command string) *exec.Cmd {
	cmd := exec.Command("/bin/zsh", "-lc", command)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}
