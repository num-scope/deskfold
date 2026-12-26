package services

import (
	"os/exec"
	"syscall"
)

const Shell = "/bin/sh -c"
const psSelector = "-s"
const lsofPath = "lsof"

func serviceCommand(command string) *exec.Cmd {
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd
}
