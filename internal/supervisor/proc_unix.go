//go:build !windows

package supervisor

import (
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// newSysProcAttr 让每个伴随进程成为独立进程组的组长：
// 停止时对整组发信号，孙进程（shell 拉起的子进程等）一并结束。
func newSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true}
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

// cmdlineFn 读取进程命令行；测试里可替换。
var cmdlineFn = func(pid int) string {
	out, err := exec.Command("/bin/ps", "-p", strconv.Itoa(pid), "-o", "command=").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func cmdline(pid int) string { return cmdlineFn(pid) }

// cmdLineMatches 用「可执行文件名 + 第一个参数」核对 PID 的身份，
// 把「PID 恰好被复用」的误杀/误判概率压到最低。
func cmdLineMatches(pid int, want []string) bool {
	if len(want) == 0 || pid <= 0 {
		return false
	}
	line := cmdline(pid)
	if line == "" {
		return false
	}
	if !strings.Contains(line, filepath.Base(want[0])) {
		return false
	}
	if len(want) > 1 && !strings.Contains(line, want[1]) {
		return false
	}
	return true
}

// descendants 返回 pid 的所有子孙进程号（兜底回收脱离进程组的进程）。
func descendants(pid int) []int {
	out, err := exec.Command("/bin/ps", "-axo", "pid=,ppid=").Output()
	if err != nil {
		return nil
	}
	childOf := map[int][]int{}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		p, _ := strconv.Atoi(f[0])
		pp, _ := strconv.Atoi(f[1])
		if p > 0 && pp > 0 {
			childOf[pp] = append(childOf[pp], p)
		}
	}
	var res []int
	var walk func(int)
	walk = func(p int) {
		for _, c := range childOf[p] {
			res = append(res, c)
			walk(c)
		}
	}
	walk(pid)
	return res
}

// killTree 先礼后兵：SIGTERM 整个进程组并补刀所有子孙。
func killTree(pid int) {
	_ = syscall.Kill(-pid, syscall.SIGTERM) // Setpgid 后 pgid == pid
	_ = syscall.Kill(pid, syscall.SIGTERM)
	for _, d := range descendants(pid) {
		_ = syscall.Kill(d, syscall.SIGTERM)
	}
}

// forceKillTree 是超时后的 SIGKILL 版本。
func forceKillTree(pid int) {
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	_ = syscall.Kill(pid, syscall.SIGKILL)
	for _, d := range descendants(pid) {
		_ = syscall.Kill(d, syscall.SIGKILL)
	}
}

// waitGone 等待 pid 真正消失（非本进程子进程用）。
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
