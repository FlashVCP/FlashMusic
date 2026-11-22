//go:build !windows

package nodeagent

import (
	"os/exec"
	"syscall"
)

type JobObject struct{}

func CreateJobObject() (*JobObject, error) {
	return &JobObject{}, nil
}

func (j *JobObject) AssignProcess(cmd *exec.Cmd) error {
	return nil
}

func (j *JobObject) Close() error {
	return nil
}

func defaultSysProcAttr() *syscall.SysProcAttr {
	return nil
}
