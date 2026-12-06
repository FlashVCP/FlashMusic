//go:build windows

package app

import "syscall"

var (
	modKernel32                = syscall.NewLazyDLL("kernel32.dll")
	procSetThreadExecutionState = modKernel32.NewProc("SetThreadExecutionState")
)

const (
	esContinuous     uintptr = 0x80000000
	esSystemRequired uintptr = 0x00000001
)

// setNodeKeepAwake 在当前 OS 线程启用或释放防系统睡眠锁（允许显示器正常熄屏省电）。
// 调用方必须在同一常驻 goroutine 内配合 runtime.LockOSThread 使用。
func setNodeKeepAwake(enable bool) {
	flags := esContinuous
	if enable {
		flags |= esSystemRequired
	}
	_, _, _ = procSetThreadExecutionState.Call(flags)
}
