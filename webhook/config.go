// Package webhook 实现 webhook 推送部署的配置加载与校验。
// 配置为 JSON 文件，按仓库名映射到密钥、来源平台限定、日志文件与推送后执行的命令列表；
// 加载时要求每个仓库的 secret 非空且 commands 非空，provider 非空时必须为受支持的平台名，
// logfile 缺省为 webhook.log，且必须为不含 .. 段的安全相对路径。
package webhook

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// defaultLogfile 是仓库未显式配置 logfile 时使用的日志文件名。
const defaultLogfile = "webhook.log"

// RepositoryConfig 描述单个仓库的 webhook 配置。
type RepositoryConfig struct {
	// Secret 是校验推送签名使用的密钥，加载时校验去空白后非空。
	Secret string `json:"secret"`
	// Provider 是限定的来源平台名（如 "github"），非空时请求来源必须与之匹配，
	// 空串表示自动识别平台；加载时校验必须为受支持的平台名。
	Provider string `json:"provider"`
	// Username 是 Azure DevOps Basic Auth 的用户名，仅该平台校验用户名时使用。
	Username string `json:"username"`
	// Logfile 是部署日志文件路径，缺省时填充 defaultLogfile；加载时校验为安全的相对路径。
	Logfile string `json:"logfile"`
	// Commands 是推送校验通过后依次执行的命令列表，加载时要求非空。
	Commands []string `json:"commands"`
}

// Config 是 webhook 配置文件的根结构。
type Config struct {
	// Repositories 以仓库名为键保存各仓库的配置。
	Repositories map[string]RepositoryConfig `json:"repositories"`
}

// LoadConfig 读取并校验 path 指向的 JSON 配置文件。
// path 是配置文件路径；读取或解析失败、仓库配置不合法时返回错误。
// 合法配置中 logfile 为空的仓库会被填充为 defaultLogfile 并写回结果。
func LoadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read webhook config: %w", err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse webhook config: %w", err)
	}
	for name, repo := range cfg.Repositories {
		// 密钥空白串视为未配置，避免用空密钥放行伪造签名。
		if strings.TrimSpace(repo.Secret) == "" {
			return Config{}, fmt.Errorf("repository %q: secret is required", name)
		}
		// 没有可执行命令的仓库配置无实际意义，直接拒绝。
		if len(repo.Commands) == 0 {
			return Config{}, fmt.Errorf("repository %q: commands is required", name)
		}
		// provider 非空时必须是受支持的平台名，避免拼写错误使平台限定被静默跳过。
		if _, ok := parseProvider(repo.Provider); !ok {
			return Config{}, fmt.Errorf("repository %q: unsupported provider %q", name, repo.Provider)
		}
		if repo.Logfile == "" {
			repo.Logfile = defaultLogfile
			cfg.Repositories[name] = repo
		}
		// 校验日志路径不允许逃逸出部署目录：拒绝空串、绝对路径、卷路径、
		// 目录本身以及任何包含 ".." 段的路径。
		if !validLogName(repo.Logfile) {
			return Config{}, fmt.Errorf("repository %q: invalid logfile %q", name, repo.Logfile)
		}
	}
	return cfg, nil
}

// validLogName 判断 logfile 是否为可安全使用的相对路径。
// name 是仓库配置中的日志路径，允许 "team/deploy.log" 这类子目录形式。
// 空串、绝对路径、Windows 卷路径（如 "C:\x.log"）、清洗后等于当前目录（如 "."）
// 以及按 "/" 与 "\" 拆分后任一段为 ".." 的路径均不合法，返回 false。
func validLogName(name string) bool {
	if name == "" {
		return false
	}
	if filepath.IsAbs(name) || filepath.VolumeName(name) != "" {
		return false
	}
	if filepath.Clean(name) == "." {
		return false
	}
	// 同时按正反斜杠拆分，防止在 Windows 上绕过 ".." 检查。
	for _, segment := range strings.FieldsFunc(name, func(r rune) bool {
		return r == '/' || r == '\\'
	}) {
		if segment == ".." {
			return false
		}
	}
	return true
}

// RepoNames 返回排序后的仓库键，供启动日志使用，不含 secret。
func (c Config) RepoNames() []string {
	names := make([]string, 0, len(c.Repositories))
	for name := range c.Repositories {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
