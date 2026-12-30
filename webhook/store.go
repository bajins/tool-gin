// store.go 提供 webhook 配置的原子快照容器。
// 配置热更新时，后台任务调用 Reload 重新加载文件，请求处理方通过 Get 读取当前快照；
// 快照以 atomic.Pointer 原子替换，读取无需加锁，加载失败时保留上一份配置继续服务。
package webhook

import "sync/atomic"

// Store 保存当前生效的 webhook 配置快照，可并发安全地重载与读取。
type Store struct {
	// current 指向当前生效的配置快照，nil 表示尚未成功加载过配置。
	current atomic.Pointer[Config]
}

// NewStore 创建空的配置快照容器，在首次 Reload 成功前 Get 返回 ok=false。
func NewStore() *Store {
	return &Store{}
}

// Reload 从 path 指向的 JSON 文件加载并校验配置，成功后原子替换当前快照。
// path 是配置文件路径；加载或校验失败时返回错误，当前快照保持不变。
func (s *Store) Reload(path string) error {
	cfg, err := LoadConfig(path)
	if err != nil {
		return err
	}
	s.current.Store(&cfg)
	return nil
}

// Get 返回当前生效的配置快照。
// 从未成功加载过配置时返回零值 Config 与 false。
func (s *Store) Get() (Config, bool) {
	cfg := s.current.Load()
	if cfg == nil {
		return Config{}, false
	}
	return *cfg, true
}
