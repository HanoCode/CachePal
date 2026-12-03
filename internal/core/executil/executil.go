// Package executil 统一解析并调用外部工具，避免依赖 PATH 查找。
//
// 威胁模型：CachePal 是桌面应用，以普通用户身份调用 ps / git / brew / reg /
// powershell 等外部程序。如果直接用 exec.Command("git", …)，Go 会按 PATH
// 查找并执行同名程序；在开发机上 PATH 常含用户可写目录（~/bin、nvm/pyenv
// shim 目录），同机其他账户或本地恶意脚本可以放一个同名程序抢先执行。
//
// 因此这里把「查找」收敛成两条规则：
//  1. 系统目录白名单：/usr/bin、/bin、/usr/sbin、/sbin（以及 macOS 的固定
//     前缀 /opt/homebrew/bin、/usr/local/*），按这些目录逐个探测，
//     **顺序固定**，不读 PATH；
//  2. 超时：所有工具调用都带上限，避免一个卡死的工具拖住整个应用。
//
// Windows 没有等价的「可信目录」约定（System32 与安装目录混合），这里交给
// 系统按标准搜索顺序解析，但调用方仍不得把用户可控内容拼进命令行。
package executil

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

// DefaultTimeout 是外部工具调用的默认上限。
const DefaultTimeout = 20 * time.Second

// waitDelay 防止输出管道被子进程的孙进程占住导致 Wait 永久阻塞。
const waitDelay = 5 * time.Second

var (
	lookupMu    sync.Mutex
	lookupCache = map[string]string{}
)

func isWindows() bool { return runtime.GOOS == "windows" }

// ProbeDirs 返回本平台用于查找外部工具的固定目录列表，不包含 PATH 中的
// 任何用户目录。顺序即优先级。
func ProbeDirs() []string {
	if isWindows() {
		return nil
	}
	return []string{
		"/usr/bin", "/bin", "/usr/sbin", "/sbin",
		// macOS：Homebrew / 手工安装的固定前缀。Linux 上没有这些目录，无害。
		"/opt/homebrew/bin", "/usr/local/bin", "/usr/local/sbin",
	}
}

// Lookup 在固定系统目录中查找可执行文件，返回绝对路径。
// 结果按工具名缓存：同一进程内路径固定，避免每次调用都重复探测。
func Lookup(name string) (string, error) {
	if name == "" {
		return "", errors.New("工具名为空")
	}
	if isWindows() {
		return name, nil
	}
	if filepath.IsAbs(name) {
		return name, nil
	}
	lookupMu.Lock()
	if p, ok := lookupCache[name]; ok {
		lookupMu.Unlock()
		return p, nil
	}
	lookupMu.Unlock()

	for _, dir := range ProbeDirs() {
		p := filepath.Join(dir, name)
		fi, err := os.Stat(p)
		if err != nil || fi.IsDir() || fi.Mode().Perm()&0o111 == 0 {
			continue
		}
		lookupMu.Lock()
		lookupCache[name] = p
		lookupMu.Unlock()
		return p, nil
	}
	return "", fmt.Errorf("在系统目录中找不到 %s", name)
}

// Command 构造一个使用固定路径与超时的命令。name 必须是简单程序名；
// 参数原样传入，不经过 shell。
//
// 调用方必须关闭返回的 cancel：它在命令正常结束（Run/Wait 返回）后释放
// 计时器，提前 defer 也能安全地二次调用。
func Command(ctx context.Context, timeout time.Duration, name string, args ...string) (cmd *exec.Cmd, cancel context.CancelFunc, err error) {
	path, err := Lookup(name)
	if err != nil {
		return nil, func() {}, err
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	cctx, cancelFn := context.WithTimeout(ctx, timeout)
	cmd = exec.CommandContext(cctx, path, args...)
	cmd.WaitDelay = waitDelay
	// 包一层局部变量，避免与命名返回值 cancel 同名捕获自身。
	return cmd, func() { cancelFn() }, nil
}

// Run 执行工具并返回合并输出。找不到工具时返回明确错误，不 panic。
func Run(ctx context.Context, timeout time.Duration, name string, args ...string) ([]byte, error) {
	cmd, cancel, err := Command(ctx, timeout, name, args...)
	if err != nil {
		return nil, err
	}
	defer cancel()
	return cmd.CombinedOutput()
}
