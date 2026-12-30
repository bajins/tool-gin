// queue.go 实现 webhook 部署的串行任务队列与追加式文件日志。
// 队列加锁保护待执行任务，同一时刻仅有一个 worker goroutine 按 FIFO 顺序消费；
// 队列清空时 worker 退出，下一次入队再重新启动，不保留常驻 goroutine。
package webhook

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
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
// scriptPath 是脚本的绝对路径；output 是合并后的标准输出与标准错误。
type Runner func(scriptPath string) (output string, err error)

// Queue 是加锁保护的串行任务队列，由单个 worker goroutine 按 FIFO 顺序消费。
type Queue struct {
	// mu 保护 pending 与 running 字段。
	mu sync.Mutex
	// pending 是等待执行的任务列表，pending[0] 为下一个待消费任务。
	pending []Task
	// running 表示当前是否已有 worker goroutine 在消费任务。
	running bool
	// logDir 是日志文件所在目录，写入前自动创建。
	logDir string
	// run 执行单个脚本，测试可注入替身。
	run Runner
	// now 返回日志时间戳使用的当前时间，测试可注入固定时钟。
	now func() time.Time
}

// NewQueue 创建串行任务队列。
// logDir 是日志目录，任务日志路径为 filepath.Join(logDir, task.Logfile)；
// run 是脚本执行器，为 nil 时默认执行 "sh <path>" 并返回合并输出；
// now 是时钟函数，为 nil 时使用 time.Now。
func NewQueue(logDir string, run Runner, now func() time.Time) *Queue {
	if run == nil {
		run = func(scriptPath string) (string, error) {
			output, err := exec.Command("sh", scriptPath).CombinedOutput()
			return string(output), err
		}
	}
	if now == nil {
		now = time.Now
	}
	return &Queue{logDir: logDir, run: run, now: now}
}

// Enqueue 将任务追加到队尾，并在没有 worker 时启动一个 goroutine 串行消费。
// task 是待执行的部署任务。
func (q *Queue) Enqueue(task Task) {
	q.mu.Lock()
	q.pending = append(q.pending, task)
	// 已有 worker 在消费时会继续处理新入队的任务，无需再启动。
	if q.running {
		q.mu.Unlock()
		return
	}
	q.running = true
	q.mu.Unlock()
	go q.worker()
}

// worker 循环消费队列，直到队列清空时退出并将 running 复位。
func (q *Queue) worker() {
	for {
		q.mu.Lock()
		// 队列清空后结束本轮消费；下一次 Enqueue 会重新启动 worker。
		if len(q.pending) == 0 {
			q.running = false
			q.mu.Unlock()
			return
		}
		// 取出队首后立即解锁，避免耗时命令阻塞其他 goroutine 入队。
		task := q.pending[0]
		q.pending = q.pending[1:]
		q.mu.Unlock()
		q.runTask(task)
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
		output, err := q.run(abs)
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
