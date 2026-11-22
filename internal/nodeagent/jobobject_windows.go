//go:build windows

package nodeagent

import (
	"fmt"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// JobObject 封装 Windows Job Object 句柄，提供“宿主退出时自动回收所有子进程”的核心机制
type JobObject struct {
	handle windows.Handle
}

func CreateJobObject() (*JobObject, error) {
	hJob, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("CreateJobObject failed: %w", err)
	}

	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
		},
	}

	_, err = windows.SetInformationJobObject(
		hJob,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	)
	if err != nil {
		windows.CloseHandle(hJob)
		return nil, fmt.Errorf("SetInformationJobObject failed: %w", err)
	}

	return &JobObject{handle: hJob}, nil
}

// AssignProcess 将已启动的子进程绑定到 Job Object
func (j *JobObject) AssignProcess(cmd *exec.Cmd) error {
	if j == nil || j.handle == 0 {
		return nil
	}
	if cmd == nil || cmd.Process == nil {
		return fmt.Errorf("cmd or process is nil")
	}

	hProcess, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE,
		false,
		uint32(cmd.Process.Pid),
	)
	if err != nil {
		return fmt.Errorf("OpenProcess failed: %w", err)
	}
	defer windows.CloseHandle(hProcess)

	err = windows.AssignProcessToJobObject(j.handle, hProcess)
	if err != nil {
		return fmt.Errorf("AssignProcessToJobObject failed: %w", err)
	}
	return nil
}

// Close 释放句柄（一旦宿主进程关闭，Windows 内核自动级联终止所有绑定的子进程）
func (j *JobObject) Close() error {
	if j == nil || j.handle == 0 {
		return nil
	}
	err := windows.CloseHandle(j.handle)
	j.handle = 0
	return err
}

// defaultSysProcAttr 设置 Windows 隐藏控制台窗口属性
func defaultSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{
		HideWindow: true,
	}
}
