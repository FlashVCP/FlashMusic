package nodeagent

import (
	"os/exec"
	"testing"
)

func TestJobObjectLifecycle(t *testing.T) {
	job, err := CreateJobObject()
	if err != nil {
		t.Fatalf("CreateJobObject failed: %v", err)
	}
	defer job.Close()

	// 验证绑定一个真实进程（例如 powershell / ping 等）
	cmd := exec.Command("cmd.exe", "/c", "timeout /t 1 /nobreak")
	cmd.SysProcAttr = defaultSysProcAttr()
	if err := cmd.Start(); err != nil {
		t.Skipf("cannot start dummy process on host: %v", err)
	}
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}()

	if err := job.AssignProcess(cmd); err != nil {
		t.Fatalf("AssignProcess failed: %v", err)
	}
}
