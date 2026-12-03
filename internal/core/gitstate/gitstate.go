// Package gitstate 读取一个项目目录的 git 状态，用于回答一个具体问题：
// 「现在删掉这个项目的构建缓存，会不会让用户丢掉正在做的工作？」
//
// 它只读、只调用 git 的查询子命令，不执行任何会写仓库的操作
// （GIT_OPTIONAL_LOCKS=0 连 index 锁都不取）。git 不可用时返回
// State{Err: ...}，由上层决定是拒绝还是降级，而不是静默当作干净。
package gitstate

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/HanoCode/CachePal/internal/core/executil"
)

// commandTimeout 是单条 git 命令的上限。仓库损坏或网络文件系统上
// git 可能长时间不返回，这里必须兜底，否则一次清理会挂死。
const commandTimeout = 3 * time.Second

// activeWindowDays 之内有提交的项目视为「活跃」，缓存清理降级为需确认。
const activeWindowDays = 3

// State 是一个项目的 git 状态快照。
type State struct {
	// IsRepo 表示该目录位于一个 git 工作树内。
	IsRepo bool `json:"isRepo"`
	// Branch 是当前分支名（detached 时为 HEAD）。
	Branch string `json:"branch,omitempty"`
	// Dirty 表示有已跟踪文件被修改但未提交。
	Dirty bool `json:"dirty"`
	// DirtyFiles 是未提交的已跟踪文件数。
	DirtyFiles int `json:"dirtyFiles"`
	// Ahead 是领先上游的提交数；没有上游时为 0。
	Ahead int `json:"ahead"`
	// LastCommit 是最后一次提交时间（RFC3339），空表示未知。
	LastCommit string `json:"lastCommit,omitempty"`
	// IdleDays 是距最后一次提交的天数；-1 表示未知。
	IdleDays int `json:"idleDays"`
	// Err 非空表示无法判定（git 缺失、目录不可读、命令超时）。
	Err string `json:"error,omitempty"`
}

// Inspector 在一次清理流程内复用 git 查询结果：同一个项目的多个缓存目录
// 只需要跑一次 git，而不是每个缓存目录跑一遍。
type Inspector struct {
	mu    sync.Mutex
	cache map[string]State
}

// NewInspector 创建带缓存的检查器。
func NewInspector() *Inspector {
	return &Inspector{cache: map[string]State{}}
}

// Inspect 返回 dir 所在仓库的状态。dir 可以是项目根，也可以是项目内任意目录。
func (i *Inspector) Inspect(dir string) State {
	i.mu.Lock()
	defer i.mu.Unlock()
	if st, ok := i.cache[dir]; ok {
		return st
	}
	st := Inspect(dir)
	i.cache[dir] = st
	return st
}

// Inspect 一次性读取 dir 的 git 状态。需要批量查询时用 Inspector 复用结果。
func Inspect(dir string) State {
	top, err := runGit(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		// 找不到 git（系统目录里没有）时按「不可判定」处理，上层据此拒绝
		// 静默清理；错误文案不再声称读的是 PATH。
		var pathErr *exec.Error
		if errors.Is(err, exec.ErrNotFound) || errors.As(err, &pathErr) {
			return State{IdleDays: -1, Err: "git not found in system directories"}
		}
		// 不是仓库，或目录不存在：两者都归为「不是仓库」，但目录不存在要报错。
		if _, statErr := os.Stat(dir); statErr != nil {
			return State{IdleDays: -1, Err: "cannot read project directory"}
		}
		return State{IsRepo: false, IdleDays: -1}
	}
	root := strings.TrimSpace(top)
	if root == "" {
		return State{IsRepo: false, IdleDays: -1}
	}

	st := State{IsRepo: true, IdleDays: -1}
	if branch, err := runGit(root, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		st.Branch = strings.TrimSpace(branch)
	}
	// -uno：只看已跟踪文件。未跟踪文件里通常就有刚生成的构建产物，
	// 把它们算成「有未提交改动」会让每个项目都变成 dirty。
	if out, err := runGit(root, "status", "--porcelain=v1", "-uno"); err == nil {
		if n := countLines(out); n > 0 {
			st.Dirty = true
			st.DirtyFiles = n
		}
	}
	// 没有上游时 rev-list 会失败，这不是错误，只是「无从判断」。
	if out, err := runGit(root, "rev-list", "--count", "@{u}..HEAD"); err == nil {
		if n, convErr := strconv.Atoi(strings.TrimSpace(out)); convErr == nil {
			st.Ahead = n
		}
	}
	if out, err := runGit(root, "log", "-1", "--format=%cI"); err == nil {
		raw := strings.TrimSpace(out)
		st.LastCommit = raw
		if t, parseErr := time.Parse(time.RFC3339, raw); parseErr == nil {
			st.IdleDays = int(time.Since(t).Hours() / 24)
			if st.IdleDays < 0 {
				st.IdleDays = 0
			}
		}
	}
	return st
}

// IsActive 报告项目是否在活跃窗口内（近期有提交）。
func (s State) IsActive() bool {
	return s.IdleDays >= 0 && s.IdleDays < activeWindowDays
}

// NeedsReview 报告该状态是否需要在清理前让用户确认。
// 注意：它不判断「缓存能否删除」——缓存永远可再生；它判断的是
// 「用户是否可能正在依赖这份构建状态」。
func (s State) NeedsReview() bool {
	if s.Err != "" || !s.IsRepo {
		return true
	}
	return s.Dirty || s.Ahead > 0 || s.IsActive()
}

// reason 把状态翻译成一句人话，供 CLI / MCP / UI 直接展示。
func (s State) Reason() string {
	switch {
	case s.Err != "":
		return s.Err
	case !s.IsRepo:
		return "not a git repository"
	case s.Dirty:
		return plural(s.DirtyFiles, "tracked file modified but not committed", "tracked files modified but not committed")
	case s.Ahead > 0:
		return plural(s.Ahead, "unpushed commit", "unpushed commits")
	case s.IsActive():
		return "committed within the last " + strconv.Itoa(activeWindowDays) + " days"
	default:
		return "no uncommitted or unpushed work"
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// runGit 执行一条只读 git 命令。返回值已去掉首尾空白。
func runGit(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	full := append([]string{"-C", dir, "--no-pager"}, args...)
	// 固定系统目录解析 git：不读 PATH，避免用户可写目录里的同名程序被选中。
	cmd, cancelCmd, err := executil.Command(ctx, commandTimeout, "git", full...)
	if err != nil {
		return "", err
	}
	defer cancelCmd()
	// 不取 index 锁、不弹凭据、不读用户全局 hooks。
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func countLines(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	return len(strings.Split(s, "\n"))
}

// RepoRoot 返回 dir 所在仓库的根目录；不是仓库时返回空串。
// 供需要按仓库聚合（而不是按目录聚合）的调用方使用。
func RepoRoot(dir string) string {
	out, err := runGit(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return ""
	}
	return filepath.Clean(strings.TrimSpace(out))
}
