//go:build !windows

package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func testLog(t *testing.T) func(format string, args ...any) {
	return func(format string, args ...any) {
		t.Helper()
		t.Logf(format, args...)
	}
}

func waitCond(t *testing.T, d time.Duration, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("等待超时：%s", msg)
}

// TestStartStopLeavesNoChildren 验证「关 = 彻底关闭」：停止后主进程与其
// 子孙进程全部退出，状态文件与 pid 文件被清理。
func TestStartStopLeavesNoChildren(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "app_state.json")
	pidPath := filepath.Join(dir, "app.pid")
	sup := New(Options{
		Companions: []Companion{{
			Name:    "fake",
			Command: []string{"/bin/sh", "-c", "sleep 60 & echo $!; wait"},
			LogPath: filepath.Join(dir, "fake.log"),
		}},
		StatePath: statePath,
		PIDPath:   pidPath,
		Log:       testLog(t),
	})
	sup.StartAll()
	var childPID int
	waitCond(t, 5*time.Second, func() bool {
		data, err := os.ReadFile(statePath)
		if err != nil {
			return false
		}
		var st stateFile
		if json.Unmarshal(data, &st) != nil || len(st.Children) == 0 {
			return false
		}
		childPID = st.Children[0].PID
		return childPID > 0 && processAlive(childPID)
	}, "状态文件应记录正在运行的子进程 pid")
	var sleeps []int
	waitCond(t, 5*time.Second, func() bool {
		sleeps = descendants(childPID)
		return len(sleeps) > 0
	}, "sh 应已拉起 sleep 子孙进程")

	sup.StopAll()

	waitCond(t, 5*time.Second, func() bool { return !processAlive(childPID) }, "主进程应已退出")
	for _, p := range sleeps {
		pid := p
		waitCond(t, 5*time.Second, func() bool { return !processAlive(pid) },
			fmt.Sprintf("子孙进程 %d 应被回收（可能出现孤儿进程）", pid))
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatal("干净退出后状态文件应被删除")
	}
	if _, err := os.Stat(pidPath); !os.IsNotExist(err) {
		t.Fatal("干净退出后 pid 文件应被删除")
	}
}

// TestRestartBackoffAndSuspend 验证崩溃循环会被时间窗上限截停：
// 30 分钟窗口内最多自动重启 max_restarts 次，然后暂停而不是无限重启。
func TestRestartBackoffAndSuspend(t *testing.T) {
	dir := t.TempDir()
	sup := New(Options{
		Companions: []Companion{{
			Name:    "crash",
			Command: []string{"/bin/sh", "-c", "exit 3"},
			LogPath: filepath.Join(dir, "crash.log"),
		}},
		StatePath: filepath.Join(dir, "app_state.json"),
		Log:       testLog(t),
		Policy: Policy{
			Window:      time.Minute,
			MaxRestarts: 2,
			MinBackoff:  time.Millisecond,
			MaxBackoff:  5 * time.Millisecond,
		},
		Interval: 20 * time.Millisecond,
	})
	sup.StartAll()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go sup.Run(ctx)

	waitCond(t, 10*time.Second, func() bool {
		for _, st := range sup.Status() {
			if st.Name == "crash" && st.Suspended {
				return true
			}
		}
		return false
	}, "连续失败后应触发自动重启暂停")
	var st Status
	for _, s := range sup.Status() {
		if s.Name == "crash" {
			st = s
		}
	}
	if st.Restarts != 2 {
		t.Fatalf("窗口内自动重启次数 = %d，期望 2", st.Restarts)
	}
	sup.StopAll()
}

// TestCleanupStaleKillsOnlyMatching 验证残留清理只结束命令行匹配的进程，
// 绝不会误杀被复用了 PID 的其他进程。
func TestCleanupStaleKillsOnlyMatching(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "app_state.json")

	spawn := func(t *testing.T) *exec.Cmd {
		t.Helper()
		// 保留尾随命令，避免 shell 直接把自身 exec 成 sleep，导致 ps 看到的
		// 是 sleep 而不是测试预期的 sh -c。
		cmd := exec.Command("/bin/sh", "-c", "sleep 60; :")
		cmd.SysProcAttr = newSysProcAttr()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		go func() { _ = cmd.Wait() }()
		return cmd
	}
	child := spawn(t)
	other := spawn(t)

	st := stateFile{
		SupervisorPID: os.Getpid() + 1000000, // 一定不在运行
		Children: []stateChild{
			{Name: "fake", PID: child.Process.Pid, Command: []string{"/bin/sh", "-c", "sleep 60; :"}},
			{Name: "other", PID: other.Process.Pid, Command: []string{"node", "definitely-not-this-process.js"}},
		},
	}
	data, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, data, 0o600); err != nil {
		t.Fatal(err)
	}

	killed, err := CleanupStale(statePath, "", testLog(t))
	if err != nil {
		t.Fatal(err)
	}
	if killed != 1 {
		t.Fatalf("清理数量 = %d，期望 1（只结束命令行匹配的残留）", killed)
	}
	waitCond(t, 3*time.Second, func() bool { return !processAlive(child.Process.Pid) }, "匹配的残留进程应被结束")
	if !processAlive(other.Process.Pid) {
		t.Fatal("命令行不匹配的进程被误杀")
	}
	_ = other.Process.Kill()

	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatal("清理完成后状态文件应被删除")
	}
}

// TestCleanupStaleDetectsRunningSupervisor 验证「已在运行」的识别：
// 此时不能重复启动，也不能动那些进程。
func TestCleanupStaleDetectsRunningSupervisor(t *testing.T) {
	// 用真实存活的外部进程模拟「上一轮监督器还活着」（不能拿测试自己，
	// CleanupStale 明确把自己排除在外）。
	helper := exec.Command("/bin/sh", "-c", "sleep 60")
	if err := helper.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = helper.Wait() }()
	defer func() { _ = helper.Process.Kill() }()

	old := cmdlineFn
	cmdlineFn = func(pid int) string {
		if pid == helper.Process.Pid {
			return "/Users/me/groupsentinel-test/qunshao/qunshao app -c config.yaml"
		}
		return ""
	}
	defer func() { cmdlineFn = old }()

	dir := t.TempDir()
	statePath := filepath.Join(dir, "app_state.json")
	data, err := json.Marshal(stateFile{SupervisorPID: helper.Process.Pid})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := CleanupStale(statePath, "", testLog(t)); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("应识别出已有实例在运行，got err=%v", err)
	}
	if _, err := os.Stat(statePath); err != nil {
		t.Fatal("识别到运行实例时不应删除状态文件")
	}
}
