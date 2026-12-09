//go:build windows

package supervisor

import (
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// newSysProcAttr 在 Windows 上不做进程组处理（Win32 没有 POSIX 进程组，
// 回收靠 taskkill /T 的整棵进程树）。
func newSysProcAttr() *syscall.SysProcAttr {
	return nil
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	out, err := exec.Command("tasklist", "/FI", "PID eq "+strconv.Itoa(pid), "/FO", "CSV", "/NH").Output()
	if err != nil {
		return false
	}
	return strings.Contains(string(out), strconv.Itoa(pid))
}

func cmdline(pid int) string { return "" }

// cmdLineMatches 在 Windows 上用 tasklist 的映像名做同样的身份核对。
func cmdLineMatches(pid int, want []string) bool {
	if len(want) == 0 || pid <= 0 {
		return false
	}
	out, err := exec.Command("tasklist", "/FI", "PID eq "+strconv.Itoa(pid), "/FO", "CSV", "/NH").Output()
	if err != nil {
		return false
	}
	name := strings.TrimSuffix(filepath.Base(want[0]), ".exe")
	return strings.Contains(strings.ToLower(string(out)), strings.ToLower(name))
}

// killTree / forceKillTree：Windows 上没有优雅的 TERM，直接结束整棵进程树。
func killTree(pid int) {
	_ = exec.Command("taskkill", "/PID", strconv.Itoa(pid), "/T", "/F").Run()
}

func forceKillTree(pid int) { killTree(pid) }

func waitGone(pid int, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if !processAlive(pid) {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return !processAlive(pid)
}
