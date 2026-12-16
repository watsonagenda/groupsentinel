// Package supervisor 把整条链路（协议端、模型代理等伴随进程）与群哨本体
// 装进一个监督器：打开 = 全链按序拉起并在断链时自动补起，关闭 = 全部退出，
// 不留孤儿进程。
//
// 长期运行与资源占用的设计点：
//   - 巡检是单协程定时器（缺省 10 秒一跳），只做进程存活、本机 TCP 端口和
//     协议端连接状态检查，自身开销可以忽略；
//   - 子进程一律放进独立进程组：停止时先对整组发 SIGTERM，超时后 SIGKILL，
//     并按父子关系兜底回收逃出进程组的子孙进程；
//   - 自动重启有指数退避与时间窗上限（缺省 30 分钟最多 5 次），避免崩溃循环
//     变成「狂重启、疯狂占用资源」；超限后暂停并在日志里写明需要人工处理；
//   - 子进程 PID 写入状态文件：监督器被强杀后，下次启动先核对命令行再清理
//     上一轮残留，既不留下孤儿，也不会误杀被复用了 PID 的其他进程；
//   - 子进程日志在每次拉起时按大小滚动（保留一份 .1），磁盘占用有上限。
package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Health 是伴随进程健康判定的方式。
type Health string

const (
	HealthProcess Health = "process" // 进程活着即健康
	HealthTCP     Health = "tcp"     // 进程活着且本机端口可连
	HealthOneBot  Health = "onebot"  // 进程活着且协议端已连上群哨
)

// 巡检与回收的固定参数：刻意压得很轻，适合长期常驻。
const (
	tickInterval      = 10 * time.Second
	tcpBootGrace      = 60 * time.Second
	tcpFailTicks      = 3
	onebotBootGrace   = 180 * time.Second
	onebotFailTicks   = 2
	healthyResetAfter = 5 * time.Minute
	suspendResetAfter = 30 * time.Minute
	stopGrace         = 6 * time.Second
	logRotateBytes    = 8 << 20
)

// ErrAlreadyRunning 表示状态文件里记录的监督器仍然活着：
// 不要重复启动，也不要动那些进程。
var ErrAlreadyRunning = errors.New("已有群哨 app 实例在运行")

// ProcessAlive 报告指定进程当前是否存活，按平台选择安全的检测方式。
func ProcessAlive(pid int) bool { return processAlive(pid) }

// Companion 描述一个由监督器代管的伴随进程。
type Companion struct {
	Name    string   // 展示名，也是日志文件名
	Command []string // 命令与参数；[0] 走 LookPath
	Dir     string   // 工作目录（协议端对 cwd 敏感）
	LogPath string   // stdout/stderr 去这里；空则丢弃
	Port    int      // >0 时做本机 TCP 探测
	Health  Health   // process / tcp / onebot；缺省按 Port 推断
}

// Policy 约束自动重启，防止崩溃循环把整台机器拖垮。
type Policy struct {
	Window      time.Duration // 统计窗口
	MaxRestarts int           // 窗口内最多自动重启次数
	MinBackoff  time.Duration // 退避起点
	MaxBackoff  time.Duration // 退避上限
}

// Options 是监督器的装配依赖。
type Options struct {
	Companions        []Companion
	Policy            Policy
	Interval          time.Duration // 巡检周期；缺省 10 秒
	StatePath         string        // 子进程状态文件（JSON）
	PIDPath           string        // 监督器自身 pid（供 .app 退出时发 SIGTERM）
	Log               func(format string, args ...any)
	ProtocolConnected func() bool
}

// Status 是对外展示的伴随进程状态。
type Status struct {
	Name      string `json:"name"`
	Up        bool   `json:"up"`
	PID       int    `json:"pid,omitempty"`
	Restarts  int    `json:"restarts"`
	Suspended bool   `json:"suspended,omitempty"`
	LastExit  string `json:"last_exit,omitempty"`
	Health    string `json:"health,omitempty"`
}

// stateFile 记录当前代管的子进程：监督器被强杀后，下次启动据此
// 核对命令行并清理上一轮的残留。
type stateFile struct {
	SupervisorPID int          `json:"supervisor_pid"`
	UpdatedAt     time.Time    `json:"updated_at"`
	Children      []stateChild `json:"children"`
}

type stateChild struct {
	Name      string    `json:"name"`
	PID       int       `json:"pid"`
	StartedAt time.Time `json:"started_at"`
	Command   []string  `json:"command"`
}

type comp struct {
	cfg Companion

	mu        sync.Mutex
	cmd       *exec.Cmd
	pid       int
	startedAt time.Time
	dead      bool
	lastExit  string

	everStarted bool
	attempted   time.Time   // 最近一次拉起（含失败）
	attemptLog  []time.Time // 自动重启时间戳（不含首次启动）
	backoff     time.Duration
	suspended   bool
	failTicks   int
}

// Supervisor 管理一组伴随进程的生命周期。
type Supervisor struct {
	o     Options
	comps []*comp

	mu       sync.Mutex // 保护 stopping
	stopping bool
}

// New 组装监督器；参数为零值时套用保守的默认策略。
func New(o Options) *Supervisor {
	if o.Log == nil {
		o.Log = log.Printf
	}
	if o.Interval <= 0 {
		o.Interval = tickInterval
	}
	if o.Policy.Window <= 0 {
		o.Policy.Window = 30 * time.Minute
	}
	if o.Policy.MaxRestarts <= 0 {
		o.Policy.MaxRestarts = 5
	}
	if o.Policy.MinBackoff <= 0 {
		o.Policy.MinBackoff = 2 * time.Second
	}
	if o.Policy.MaxBackoff < o.Policy.MinBackoff {
		o.Policy.MaxBackoff = 120 * time.Second
	}
	cs := make([]*comp, 0, len(o.Companions))
	for _, c := range o.Companions {
		if c.Health == "" {
			if c.Port > 0 {
				c.Health = HealthTCP
			} else {
				c.Health = HealthProcess
			}
		}
		cs = append(cs, &comp{cfg: c})
	}
	return &Supervisor{o: o, comps: cs}
}

// StartAll 按配置顺序拉起全部伴随进程。
func (s *Supervisor) StartAll() {
	for _, c := range s.comps {
		if err := s.start(c); err != nil {
			s.o.Log("[app] 伴随进程 %s 启动失败：%v", c.cfg.Name, err)
		}
	}
	s.writePID()
}

// BeginShutdown 阻止巡检再发起任何自动重启（退出流程的第一步）。
func (s *Supervisor) BeginShutdown() {
	s.mu.Lock()
	s.stopping = true
	s.mu.Unlock()
}

func (s *Supervisor) isStopping() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopping
}

func (s *Supervisor) start(c *comp) error {
	if len(c.cfg.Command) == 0 {
		c.mu.Lock()
		c.suspended = true
		c.mu.Unlock()
		return errors.New("command 为空")
	}
	bin, err := exec.LookPath(c.cfg.Command[0])
	if err != nil {
		c.mu.Lock()
		c.suspended = true
		c.mu.Unlock()
		return fmt.Errorf("找不到可执行文件 %q（自动重启已暂停，请检查 app.companions 配置）", c.cfg.Command[0])
	}
	out, err := openRotated(c.cfg.LogPath)
	if err != nil {
		return fmt.Errorf("打开日志 %s：%w", c.cfg.LogPath, err)
	}
	cmd := exec.Command(bin, c.cfg.Command[1:]...)
	cmd.Dir = c.cfg.Dir
	cmd.Stdout = out
	cmd.Stderr = out
	cmd.SysProcAttr = newSysProcAttr()

	// 持 s.mu 完成「检查未退出 → 拉起 → 登记」：与 StopAll 的
	// BeginShutdown 互斥，保证退出开始后不会又冒出新进程。
	now := time.Now()
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		_ = out.Close()
		return errors.New("正在退出，不再拉起伴随进程")
	}
	c.mu.Lock()
	c.attempted = now
	if c.everStarted {
		c.attemptLog = append(c.attemptLog, now)
	}
	c.everStarted = true
	c.mu.Unlock()
	if err := cmd.Start(); err != nil {
		s.mu.Unlock()
		_ = out.Close()
		return err
	}
	c.mu.Lock()
	c.cmd = cmd
	c.pid = cmd.Process.Pid
	c.startedAt = now
	c.dead = false
	c.lastExit = ""
	c.failTicks = 0
	c.mu.Unlock()
	s.mu.Unlock()

	s.o.Log("[app] 已启动 %s（pid %d）：%s", c.cfg.Name, c.pid, strings.Join(c.cfg.Command, " "))
	s.writeState()
	go s.wait(c, cmd, out)
	return nil
}

// wait 负责回收子进程（避免僵尸进程），并标记退出。
func (s *Supervisor) wait(c *comp, cmd *exec.Cmd, out *os.File) {
	err := cmd.Wait()
	_ = out.Close()
	c.mu.Lock()
	if c.cmd != cmd {
		c.mu.Unlock()
		return
	}
	c.dead = true
	exitNote := "exit 0"
	if err != nil {
		exitNote = err.Error()
	}
	silent := c.lastExit != "" // 主动停止时 lastExit 已被 stop 写好
	if c.lastExit == "" {
		c.lastExit = exitNote
	}
	c.mu.Unlock()
	if !silent && !s.isStopping() {
		s.o.Log("[app] %s 意外退出：%s", c.cfg.Name, exitNote)
	}
	s.writeState()
}

// Run 是巡检循环：每跳看一眼每个伴随进程，断链按策略重启。
func (s *Supervisor) Run(ctx context.Context) {
	s.o.Log("[app] 健康巡检已开启：每 %s 检查一次；自动重启上限 %d 次/%d 分钟",
		s.o.Interval, s.o.Policy.MaxRestarts, int(s.o.Policy.Window.Minutes()))
	t := time.NewTicker(s.o.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			if s.isStopping() {
				continue
			}
			for _, c := range s.comps {
				s.tickComp(c, now)
			}
		}
	}
}

func (s *Supervisor) tickComp(c *comp, now time.Time) {
	c.mu.Lock()
	alive := c.cmd != nil && !c.dead
	if !alive {
		if c.suspended {
			c.mu.Unlock()
			return
		}
		// 不在运行：按退避与时间窗策略决定是否拉起。
		c.attemptLog = pruneBefore(c.attemptLog, now, s.o.Policy.Window)
		if len(c.attemptLog) >= s.o.Policy.MaxRestarts {
			c.suspended = true
			c.mu.Unlock()
			s.o.Log("[app] %s 在 %d 分钟内已自动重启 %d 次仍失败，暂停自动重启；请查看日志 %s",
				c.cfg.Name, int(s.o.Policy.Window.Minutes()), len(c.attemptLog), c.cfg.LogPath)
			return
		}
		wait := c.backoff
		if wait < s.o.Policy.MinBackoff {
			wait = s.o.Policy.MinBackoff
		}
		if now.Sub(c.attempted) < wait {
			c.mu.Unlock()
			return
		}
		next := wait * 2
		if next > s.o.Policy.MaxBackoff {
			next = s.o.Policy.MaxBackoff
		}
		c.backoff = next
		c.mu.Unlock()
		if s.isStopping() {
			return
		}
		if err := s.start(c); err != nil {
			s.o.Log("[app] %s 重启失败：%v", c.cfg.Name, err)
		}
		return
	}

	// 存活中：长跑健康就清零退避；长时间存活后解除暂停（防止一次误判把
	// 自动修复永久关死）。
	if now.Sub(c.startedAt) >= healthyResetAfter {
		c.backoff = 0
	}
	if c.suspended && now.Sub(c.startedAt) >= suspendResetAfter {
		c.suspended = false
		c.attemptLog = nil
		s.o.Log("[app] %s 已连续存活 %d 分钟，解除自动重启暂停", c.cfg.Name, int(suspendResetAfter.Minutes()))
	}

	healthy := s.probe(c)
	if healthy {
		c.failTicks = 0
		c.mu.Unlock()
		return
	}
	limit, grace := 1, time.Duration(0)
	switch c.cfg.Health {
	case HealthTCP:
		limit, grace = tcpFailTicks, tcpBootGrace
	case HealthOneBot:
		limit, grace = onebotFailTicks, onebotBootGrace
	}
	if now.Sub(c.startedAt) < grace {
		c.mu.Unlock()
		return // 刚启动：登录/监听需要时间，宽限内不处置
	}
	c.failTicks++
	if c.failTicks < limit {
		a, b := c.failTicks, limit
		c.mu.Unlock()
		s.o.Log("[app] %s 健康检查未通过（%d/%d）", c.cfg.Name, a, b)
		return
	}
	c.failTicks = 0
	c.mu.Unlock()
	s.o.Log("[app] %s 判定断链（%s），重启以修复链路", c.cfg.Name, c.cfg.Health)
	s.stop(c, "健康检查失败")
}

// probe 按健康类型探测（由巡检在持有 c.mu 时调用；只读 cfg 与协议端状态）。
func (s *Supervisor) probe(c *comp) bool {
	switch c.cfg.Health {
	case HealthTCP:
		if c.cfg.Port <= 0 {
			return true
		}
		conn, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(c.cfg.Port), 300*time.Millisecond)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	case HealthOneBot:
		if s.o.ProtocolConnected == nil {
			return true
		}
		return s.o.ProtocolConnected()
	default:
		return true
	}
}

// stop 同步停止一个伴随进程：TERM 整组 → 等 wait 回收 → 超时 KILL。
func (s *Supervisor) stop(c *comp, reason string) {
	c.mu.Lock()
	pid := c.pid
	running := c.cmd != nil && !c.dead
	if !running {
		c.mu.Unlock()
		return
	}
	c.lastExit = reason
	c.mu.Unlock()
	s.o.Log("[app] 正在停止 %s（pid %d）：%s", c.cfg.Name, pid, reason)
	killTree(pid)
	if waitCompDead(c, stopGrace) {
		return
	}
	s.o.Log("[app] %s 未在 %s 内退出，强制结束", c.cfg.Name, stopGrace)
	forceKillTree(pid)
	if !waitCompDead(c, 3*time.Second) {
		s.o.Log("[app] 警告：%s（pid %d）强杀后仍未退出", c.cfg.Name, pid)
	}
}

func waitCompDead(c *comp, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		dead := c.dead
		c.mu.Unlock()
		if dead {
			return true
		}
		time.Sleep(150 * time.Millisecond)
	}
	return false
}

// StopAll 逆序停止全部伴随进程，并清理状态文件（退出流程的最后一步）。
// 两轮清扫：第一轮与正被巡检拉起的进程可能擦肩，第二轮兜住。
func (s *Supervisor) StopAll() {
	s.BeginShutdown()
	for pass := 0; pass < 2; pass++ {
		for i := len(s.comps) - 1; i >= 0; i-- {
			s.stop(s.comps[i], "退出")
		}
	}
	if s.o.StatePath != "" {
		_ = os.Remove(s.o.StatePath)
	}
	if s.o.PIDPath != "" {
		_ = os.Remove(s.o.PIDPath)
	}
	s.o.Log("[app] 全部伴随进程已退出，本次不留下后台进程")
}

// StopByHealth 逆序停止某种健康类型的伴随进程（退出时先停消息来源，
// 让判定收尾还能用上模型代理）。
func (s *Supervisor) StopByHealth(h Health) {
	for i := len(s.comps) - 1; i >= 0; i-- {
		if s.comps[i].cfg.Health == h {
			s.stop(s.comps[i], "退出")
		}
	}
}

// Status 返回即时状态（管理面板与测试用）。
func (s *Supervisor) Status() []Status {
	now := time.Now()
	out := make([]Status, 0, len(s.comps))
	for _, c := range s.comps {
		c.mu.Lock()
		st := Status{
			Name:      c.cfg.Name,
			Up:        c.cmd != nil && !c.dead,
			PID:       c.pid,
			Restarts:  len(pruneBefore(append([]time.Time(nil), c.attemptLog...), now, s.o.Policy.Window)),
			Suspended: c.suspended,
			LastExit:  c.lastExit,
			Health:    string(c.cfg.Health),
		}
		if !st.Up {
			st.PID = 0
		}
		c.mu.Unlock()
		out = append(out, st)
	}
	return out
}

func (s *Supervisor) writeState() {
	if s.o.StatePath == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping {
		return // 退出流程中不再回写，避免 StopAll 删掉文件后又被重建
	}
	st := stateFile{SupervisorPID: os.Getpid(), UpdatedAt: time.Now()}
	for _, c := range s.comps {
		c.mu.Lock()
		if c.cmd != nil && !c.dead && c.pid > 0 {
			st.Children = append(st.Children, stateChild{
				Name: c.cfg.Name, PID: c.pid, StartedAt: c.startedAt, Command: c.cfg.Command,
			})
		}
		c.mu.Unlock()
	}
	if err := writeJSONAtomic(s.o.StatePath, st); err != nil {
		s.o.Log("[app] 写状态文件失败：%v", err)
	}
}

func (s *Supervisor) writePID() {
	if s.o.PIDPath == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.o.PIDPath), 0o755); err != nil {
		return
	}
	_ = os.WriteFile(s.o.PIDPath, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600)
}

// CleanupStale 清理上一次异常结束时遗留的子进程。
// 若状态文件里记录的监督器仍活着（同一「qunshao app」命令行），返回
// ErrAlreadyRunning，不做任何清理。
func CleanupStale(statePath, pidPath string, logf func(format string, args ...any)) (int, error) {
	if logf == nil {
		logf = log.Printf
	}
	removeAux := func() {
		if pidPath != "" {
			_ = os.Remove(pidPath)
		}
	}
	data, err := os.ReadFile(statePath)
	if err != nil {
		if !os.IsNotExist(err) {
			logf("[app] 读取状态文件失败：%v", err)
		}
		removeAux()
		return 0, nil
	}
	var st stateFile
	if err := json.Unmarshal(data, &st); err != nil {
		_ = os.Remove(statePath)
		removeAux()
		return 0, nil
	}
	if st.SupervisorPID > 0 && st.SupervisorPID != os.Getpid() &&
		processAlive(st.SupervisorPID) && cmdLineMatches(st.SupervisorPID, []string{"qunshao", "app"}) {
		return 0, ErrAlreadyRunning
	}
	killed := 0
	for _, ch := range st.Children {
		if ch.PID <= 0 || !processAlive(ch.PID) {
			continue
		}
		if !cmdLineMatches(ch.PID, ch.Command) {
			logf("[app] 状态文件里的 pid %d 现在不是 %s（pid 已被复用），跳过清理", ch.PID, ch.Name)
			continue
		}
		logf("[app] 清理上一轮残留进程 %s（pid %d）", ch.Name, ch.PID)
		killTree(ch.PID)
		if !waitGone(ch.PID, 3*time.Second) {
			forceKillTree(ch.PID)
			waitGone(ch.PID, 2*time.Second)
		}
		killed++
	}
	_ = os.Remove(statePath)
	removeAux()
	return killed, nil
}

func pruneBefore(ts []time.Time, now time.Time, window time.Duration) []time.Time {
	out := ts[:0]
	for _, t := range ts {
		if now.Sub(t) < window {
			out = append(out, t)
		}
	}
	return out
}

// openRotated 打开（必要时先滚动）子进程日志，磁盘占用有上限。
func openRotated(path string) (*os.File, error) {
	if path == "" {
		return os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if fi, err := os.Stat(path); err == nil && fi.Size() > logRotateBytes {
		_ = os.Rename(path, path+".1")
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
}

func writeJSONAtomic(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
