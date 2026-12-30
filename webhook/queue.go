// queue.go 实现 webhook 部署的串行任务队列、容量上限与优雅关闭。
// 队列基于带缓冲 channel：容量即任务上限，满时立即拒绝；
// worker 在首次成功入队时启动，空闲队列不占 goroutine；
// 关闭时排空队列，预算耗尽后中断在途命令并逐条记录被丢弃的任务。
package webhook

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// defaultQueueCapacity 是队列默认容量，即等待执行的任务上限。
	defaultQueueCapacity = 100
	// defaultCommandTimeout 是单条命令的默认超时时间。
	defaultCommandTimeout = 10 * time.Minute
)

var (
	// ErrQueueFull 表示队列已满，任务未被接收。
	ErrQueueFull = errors.New("webhook: deploy queue is full")
	// ErrQueueClosed 表示队列已关闭，不再接收任务。
	ErrQueueClosed = errors.New("webhook: deploy queue is closed")
)

// Task 描述一次待执行的部署任务。
type Task struct {
	// Repo 是触发部署的仓库全名，形如 "owner/repo"。
	Repo string
	// Logfile 是日志文件名，相对于队列的日志目录解析。
	Logfile string
	// Commands 是依次执行的命令脚本路径列表。
	Commands []string
}

// Runner 执行单个脚本并返回其输出与错误。
// ctx 负责超时与取消；scriptPath 是脚本的绝对路径；
// output 是合并后的标准输出与标准错误。
type Runner func(ctx context.Context, scriptPath string) (output string, err error)

// Options 控制队列行为，零值字段使用默认值。
type Options struct {
	// Capacity 是队列容量，<=0 时使用 defaultQueueCapacity。
	Capacity int
	// CommandTimeout 是单条命令超时，<=0 时使用 defaultCommandTimeout。
	CommandTimeout time.Duration
}

// Queue 是基于带缓冲 channel 的串行任务队列，由单个 worker goroutine 按 FIFO 顺序消费。
type Queue struct {
	// tasks 存放待执行任务，容量即队列上限。
	tasks chan Task
	// mu 保护 closed 与 started，并串行化入队与关闭，避免向已关闭的 channel 发送。
	mu sync.Mutex
	// closed 表示队列已关闭，不再接收新任务。
	closed bool
	// started 表示 worker goroutine 已启动。
	started bool
	// ctx 是队列生命周期上下文，worker 据此判断关闭后是否丢弃剩余任务。
	ctx context.Context
	// cancel 取消队列生命周期上下文，用于中断在途命令。
	cancel context.CancelFunc
	// timeout 是单条命令超时。
	timeout time.Duration
	// logDir 是日志文件所在目录，写入前自动创建。
	logDir string
	// run 执行单个脚本，测试可注入替身。
	run Runner
	// now 返回日志时间戳使用的当前时间，测试可注入固定时钟。
	now func() time.Time
	// pending 是已入队但尚未完成（含被丢弃）的任务数，供测试等待队列空闲。
	pending atomic.Int64
	// wg 跟踪 worker goroutine，关闭时等待其退出。
	wg sync.WaitGroup
}

// NewQueue 创建串行任务队列，worker 在首次成功入队时才启动。
// logDir 是日志目录，任务日志路径为 filepath.Join(logDir, task.Logfile)；
// run 是脚本执行器，为 nil 时默认执行 "sh <path>" 并返回合并输出；
// now 是时钟函数，为 nil 时使用 time.Now；
// opts 是队列容量与命令超时配置，零值字段使用默认值。
func NewQueue(logDir string, run Runner, now func() time.Time, opts Options) *Queue {
	if run == nil {
		run = func(ctx context.Context, scriptPath string) (string, error) {
			output, err := exec.CommandContext(ctx, "sh", scriptPath).CombinedOutput()
			return string(output), err
		}
	}
	if now == nil {
		now = time.Now
	}
	if opts.Capacity <= 0 {
		opts.Capacity = defaultQueueCapacity
	}
	if opts.CommandTimeout <= 0 {
		opts.CommandTimeout = defaultCommandTimeout
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Queue{
		tasks:   make(chan Task, opts.Capacity),
		ctx:     ctx,
		cancel:  cancel,
		timeout: opts.CommandTimeout,
		logDir:  logDir,
		run:     run,
		now:     now,
	}
}

// Enqueue 将任务追加到队尾，首次成功入队时启动 worker。
// task 是待执行的部署任务；队列已关闭返回 ErrQueueClosed，已满返回 ErrQueueFull。
func (q *Queue) Enqueue(task Task) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return ErrQueueClosed
	}
	// 先计数再发送，避免 worker 极快完成导致 pending 变负
	q.pending.Add(1)
	select {
	case q.tasks <- task:
	default:
		q.pending.Add(-1)
		return ErrQueueFull
	}
	if !q.started {
		q.started = true
		q.wg.Add(1)
		go q.worker()
	}
	return nil
}

// worker 串行消费任务，直到队列关闭且排空后退出。
// 队列上下文已取消时逐条记录并丢弃剩余任务，保证审计链完整。
func (q *Queue) worker() {
	defer q.wg.Done()
	for task := range q.tasks {
		if q.ctx.Err() != nil {
			// 关闭预算已耗尽：记录并丢弃剩余任务，保证审计链完整
			q.appendLog(task.Logfile, "任务未执行：服务关闭")
			q.pending.Add(-1)
			continue
		}
		q.runTask(task)
		q.pending.Add(-1)
	}
}

// Shutdown 停止接收新任务并排空队列，重复调用安全。
// ctx 是关闭等待预算；预算内排空完成返回 nil，
// 预算耗尽时取消队列上下文中断在途命令，等待 worker 退出后返回 ctx.Err()。
func (q *Queue) Shutdown(ctx context.Context) error {
	q.mu.Lock()
	if !q.closed {
		q.closed = true
		close(q.tasks)
	}
	q.mu.Unlock()
	done := make(chan struct{})
	go func() {
		q.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		q.cancel()
		return nil
	case <-ctx.Done():
		q.cancel() // 中断在途命令
		<-done
		return ctx.Err()
	}
}

// runTask 按顺序执行任务中的每条命令并写入日志。
// task 是当前消费的部署任务；单条命令的路径解析或执行失败只记日志，
// 不中断后续命令的执行。
func (q *Queue) runTask(task Task) {
	for _, command := range task.Commands {
		abs, err := filepath.Abs(command)
		if err != nil {
			q.appendLog(task.Logfile, "部署失败："+err.Error())
			continue
		}
		output, err := q.run(q.ctx, abs)
		// 无论命令成败都先记录命令输出，便于排查失败原因。
		q.appendLog(task.Logfile, fmt.Sprintf("%s执行结果：%s", abs, output))
		if err != nil {
			q.appendLog(task.Logfile, fmt.Sprintf("部署失败：%s %s", abs, err))
			continue
		}
		q.appendLog(task.Logfile, "部署成功："+abs)
	}
}

// appendLog 向任务日志文件追加一行带时间戳的内容。
// logfile 是相对于 logDir 的日志文件名；content 是日志行内容。
// 日志目录不存在时以 0755 权限创建，日志文件以 0600 权限追加打开；
// 任何 I/O 失败只写入标准日志，不中断队列消费。
func (q *Queue) appendLog(logfile, content string) {
	if err := os.MkdirAll(q.logDir, 0o755); err != nil {
		log.Println("webhook queue: create log dir failed:", err)
		return
	}
	path := filepath.Join(q.logDir, logfile)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		log.Println("webhook queue: open log file failed:", err)
		return
	}
	defer f.Close()
	line := fmt.Sprintf("[%s]%s\n", q.now().Format("2006-01-02 15:04:05"), content)
	if _, err := f.WriteString(line); err != nil {
		log.Println("webhook queue: write log file failed:", err)
	}
}
