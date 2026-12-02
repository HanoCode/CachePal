// Package skills 扫描各 AI 工具的技能目录，产出「清单 + 问题标记」供技能页展示。
//
// 设计要点（与 temp/skills-manager、cleanzo 的技能管理一致，裁剪到清理器定位）：
//   - 只做清单与证据：识别技能目录、解析 SKILL.md 元数据、标记失效软链 / 缺
//     SKILL.md / 重复副本，不做安装、升级、分发。
//   - 软链是关系，不是垃圾：~/.claude/skills 里大量软链指向 ~/.agents/skills。
//     清单必须区分「实体目录」与「软链」，移除时软链只移软链本身。
//   - 无可读调用记录的工具显示「无数据」，绝不显示「没用过」。
//   - 目录来自设置 skillDirs；删除经 services 层复用 policy → clean → trash
//     → undo 流水线，本包只产数据，不执行删除。
package skills

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/HanoCode/CachePal/internal/core/identity"
)

// 问题标记。UI 据此着色与提示，语义与 cleanzo 技能管理对齐。
const (
	// IssueBrokenLink 软链目标不存在。
	IssueBrokenLink = "broken_link"
	// IssueNoMeta 目录存在但找不到 SKILL.md / skill.md。
	IssueNoMeta = "no_meta"
	// IssueDuplicate 同名同名（内容哈希一致）的实体副本出现在多个工具目录。
	IssueDuplicate = "duplicate"
	// IssueDiverged 同名副本内容不一致（分叉），不提供合并。
	IssueDiverged = "diverged"
)

// Info 是一个技能条目。同一目录里的实体与其上的软链是两条记录。
type Info struct {
	// Dir 所属技能根目录的展开绝对路径（如 /Users/x/.claude/skills）。
	Dir string `json:"dir"`
	// Name 技能名：优先 SKILL.md frontmatter 的 name，否则目录名。
	Name string `json:"name"`
	// DirName 实际目录/软链名（可能与 name 不同，如带版本后缀）。
	DirName string `json:"dirName"`
	// Description SKILL.md 的 description；缺失为空。
	Description string `json:"description,omitempty"`
	// Path 条目绝对路径（实体目录或软链本身）。
	Path string `json:"path"`
	// Link 标记该条目是软链。
	Link bool `json:"link"`
	// LinkTarget 软链指向（原样，未展开）；非软链为空。
	LinkTarget string `json:"linkTarget,omitempty"`
	// LinkValid 软链目标是否存在；非软链恒为 true。
	LinkValid bool `json:"linkValid"`
	// SizeBytes 实体目录大小（不含软链目标）；软链条目为 0。
	SizeBytes int64 `json:"sizeBytes"`
	// FileCount 实体目录内的文件数；软链条目为 0。
	FileCount int `json:"fileCount"`
	// Hash 内容哈希（只统计文本与代码文件，阈值内）；超限或读取失败为空。
	Hash string `json:"hash,omitempty"`
	// Issues 问题标记（broken_link / no_meta / duplicate / diverged）。
	Issues []string `json:"issues,omitempty"`
	// Modified 最后修改时间（RFC3339）。实体目录取目录自身 mtime 与内部文件 mtime 的最大值。
	Modified string `json:"modified,omitempty"`
	// InstalledAt 条目创建时间（ctime，近似安装时间），RFC3339。
	InstalledAt string `json:"installedAt,omitempty"`
}

// Summary 是一次技能清单扫描的结果。
type Summary struct {
	// Dirs 实际扫描的目录（存在的）。
	Dirs []string `json:"dirs"`
	// Skills 全部条目（含软链与问题条目）。
	Skills []Info `json:"skills"`
	// TotalBytes 实体目录的总大小（软链不计入，避免重复统计）。
	TotalBytes int64 `json:"totalBytes"`
	// ScannedAt 扫描时间。
	ScannedAt time.Time `json:"scannedAt"`
}

// maxHashBytes 限制参与哈希的总量，超过则放弃哈希（不判重复）。
const maxHashBytes = 64 << 20 // 64MB，与 cleanzo 的限制一致

// Scanner 扫描技能目录。Dirs 为空时使用内置默认。
type Scanner struct {
	// Dirs 是要扫描的技能根目录（支持 ~ 前缀）。
	Dirs []string
	// Home 用于展开 ~；为空时按 os.UserHomeDir 解析。
	Home string
}

// expandHome 展开 ~ 前缀。home 为空且路径以 ~ 开头时返回空串（调用方跳过）。
func expandHome(p, home string) string {
	if !strings.HasPrefix(p, "~") {
		return p
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, p[1:])
}

// Scan 遍历每个技能根目录的直接子项，识别技能并汇总。
// 目录不存在是常态，静默跳过；读取失败逐项跳过，不中断整体。
func (s Scanner) Scan() (*Summary, error) {
	home := s.Home
	if home == "" {
		home, _ = os.UserHomeDir()
	}

	sum := &Summary{ScannedAt: time.Now()}
	seen := map[string]bool{} // 已加入清单的绝对路径，防止重复目录重叠

	for _, dir := range s.Dirs {
		root := expandHome(dir, home)
		if root == "" {
			continue
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			continue // 目录不存在：常态
		}
		sum.Dirs = append(sum.Dirs, root)

		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, ".") {
				continue // 隐藏条目（.DS_Store、.system 等）不算技能
			}
			full := filepath.Join(root, name)
			if seen[full] {
				continue
			}
			seen[full] = true

			info := s.readEntry(root, full, name)
			if info == nil {
				continue
			}
			if !info.Link {
				sum.TotalBytes += info.SizeBytes
			}
			sum.Skills = append(sum.Skills, *info)
		}
	}

	// 重复判定在收集完成后按索引进行：直接取 &sum.Skills[i]，
	// 避免「先取指针再 append」导致指针指向旧的 backing array。
	byName := map[string][]*Info{}
	for i := range sum.Skills {
		key := sum.Skills[i].Name
		if key == "" {
			key = sum.Skills[i].DirName
		}
		byName[key] = append(byName[key], &sum.Skills[i])
	}

	markDuplicates(byName)
	sort.Slice(sum.Skills, func(i, j int) bool {
		if sum.Skills[i].Name != sum.Skills[j].Name {
			return sum.Skills[i].Name < sum.Skills[j].Name
		}
		return sum.Skills[i].Dir < sum.Skills[j].Dir
	})
	return sum, nil
}

// readEntry 检查一个直接子项是否构成技能条目，并填充元数据。
// 散落的普通文件不是技能（技能必须是目录或指向目录的软链）。
func (s Scanner) readEntry(root, full, name string) *Info {
	// 用 Lstat 判类型：软链按软链本身处理，绝不跟随。
	fi, err := os.Lstat(full)
	if err != nil {
		return nil
	}

	info := &Info{
		Dir:     root,
		DirName: name,
		Path:    full,
	}

	if fi.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(full)
		if err != nil {
			return nil
		}
		info.Link = true
		info.LinkTarget = target
		// 软链有效性按 Lstat 目标判定，不要求目标是技能目录。
		if _, err := os.Stat(full); err != nil {
			info.LinkValid = false
			info.Issues = append(info.Issues, IssueBrokenLink)
		} else {
			info.LinkValid = true
		}
		// 软链条目的大小是链接自身；元数据从目标读，方便 UI 展示。
		if meta, ok := readSkillMeta(full); ok {
			info.Name = meta.name
			info.Description = meta.desc
		}
		if info.Name == "" {
			info.Name = name
		}
		return info
	}

	if !fi.IsDir() {
		return nil // 散落文件不是技能
	}

	info.LinkValid = true
	// os.ReadDir 返回的 DirEntry 已带 mtime；Lstat 的 FileInfo 本身就是它。
	info.InstalledAt = fi.ModTime().UTC().Format(time.RFC3339)
	s.measure(full, info)
	if meta, ok := readSkillMeta(full); ok {
		info.Name = meta.name
		info.Description = meta.desc
	} else {
		info.Issues = append(info.Issues, IssueNoMeta)
	}
	if info.Name == "" {
		info.Name = name
	}
	if h, err := hashDir(full); err == nil {
		info.Hash = h
	}
	return info
}

// measure 统计目录大小、文件数与最新修改时间。跳过内部软链（不跟随、不统计目标）。
func (s Scanner) measure(root string, info *Info) {
	var latest time.Time
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // 逐项容错
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil // 内部软链不跟随不统计
		}
		if d.IsDir() {
			return nil
		}
		info.FileCount++
		if st, err := d.Info(); err == nil {
			info.SizeBytes += st.Size()
			if st.ModTime().After(latest) {
				latest = st.ModTime()
			}
		}
		return nil
	})
	if !latest.IsZero() {
		info.Modified = latest.UTC().Format(time.RFC3339)
	}
}

type skillMeta struct {
	name string
	desc string
}

// readSkillMeta 读取目录下 SKILL.md / skill.md 的 frontmatter name 与 description。
// 没有或解析失败返回 ok=false（调用方标 no_meta）。
func readSkillMeta(dir string) (skillMeta, bool) {
	for _, cand := range []string{"SKILL.md", "skill.md"} {
		data, err := os.ReadFile(filepath.Join(dir, cand))
		if err != nil {
			continue
		}
		m, ok := parseFrontmatter(string(data))
		if ok {
			return m, true
		}
		// 找到文件但没解析出 frontmatter：仍算找到了元数据文件（只是没有 name/desc）。
		return skillMeta{}, true
	}
	return skillMeta{}, false
}

// parseFrontmatter 提取 --- 包围的 YAML 的 name / description 两个键。
// 只做行级解析，不引 YAML 依赖。
func parseFrontmatter(content string) (skillMeta, bool) {
	trimmed := strings.TrimSpace(content)
	if !strings.HasPrefix(trimmed, "---") {
		return skillMeta{}, false
	}
	rest := trimmed[3:]
	end := strings.Index(rest, "---")
	if end < 0 {
		return skillMeta{}, false
	}
	var m skillMeta
	found := false
	for _, line := range strings.Split(rest[:end], "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "name:") {
			m.name = strings.TrimSpace(strings.TrimPrefix(line, "name:"))
			m.name = strings.Trim(m.name, `"'`)
			found = true
		} else if strings.HasPrefix(line, "description:") {
			m.desc = strings.TrimSpace(strings.TrimPrefix(line, "description:"))
			m.desc = strings.Trim(m.desc, `"'`)
			found = true
		}
	}
	return m, found
}

var skillHashes = struct {
	sync.Mutex
	entries map[string]struct{ fingerprint, hash string }
}{entries: map[string]struct{ fingerprint, hash string }{}}

// hashDir 计算目录内容哈希：对每个文件按相对路径排序后增量 SHA-256，
// 包含路径名与内容。跳过软链与超过总量限制的情况（返回错误，不判重复）。
func hashDir(root string) (string, error) {
	var total int64
	var files []string
	metadata := sha256.New()
	identities := map[string]identity.FileIdentity{}
	complete := true
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			complete = false
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		total += func() int64 {
			if st, err := d.Info(); err == nil {
				id := identity.FromInfo(st)
				identities[p] = id
				fmt.Fprintf(metadata, "%q:%+v;", p, id)
				return st.Size()
			}
			complete = false
			return 0
		}()
		files = append(files, p)
		return nil
	})
	if err != nil {
		return "", err
	}
	if total > maxHashBytes {
		return "", fmt.Errorf("directory too large to hash (%d bytes)", total)
	}
	sort.Strings(files)
	fingerprint := fmt.Sprintf("%x", metadata.Sum(nil))
	skillHashes.Lock()
	cached, ok := skillHashes.entries[root]
	skillHashes.Unlock()
	if complete && ok && cached.fingerprint == fingerprint {
		return cached.hash, nil
	}

	h := sha256.New()
	for _, p := range files {
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return "", err
		}
		io.WriteString(h, rel)
		f, err := os.Open(p)
		if err != nil {
			return "", err
		}
		if _, err := io.Copy(h, f); err != nil {
			f.Close()
			return "", err
		}
		f.Close()
		if live := identity.Capture(p); live != identities[p] {
			complete = false
		}
	}
	hash := fmt.Sprintf("%x", h.Sum(nil))
	if complete {
		skillHashes.Lock()
		if len(skillHashes.entries) >= 256 {
			clear(skillHashes.entries)
		}
		skillHashes.entries[root] = struct{ fingerprint, hash string }{fingerprint, hash}
		skillHashes.Unlock()
	}
	return hash, nil
}

// markDuplicates 给同名（name 相同）的实体目录标记 duplicate / diverged。
// 软链不参与重复判定（它们本来就是同一份内容的引用）。
// 同名超过一个实体副本时：哈希一致标 duplicate；不一致标 diverged（两者都标）。
func markDuplicates(byName map[string][]*Info) {
	for _, group := range byName {
		// 只统计实体目录
		var real []*Info
		for _, si := range group {
			if !si.Link {
				real = append(real, si)
			}
		}
		if len(real) < 2 {
			continue
		}
		// 有任何一份缺哈希（太大或读取失败）时保守处理：全部标 duplicate，
		// 不再给 diverged 结论，避免误报分叉。
		allHashed := true
		for _, si := range real {
			if si.Hash == "" {
				allHashed = false
			}
		}
		same := allHashed
		if allHashed {
			first := real[0].Hash
			for _, si := range real[1:] {
				if si.Hash != first {
					same = false
				}
			}
		}
		for _, si := range real {
			if same {
				si.Issues = append(si.Issues, IssueDuplicate)
			} else {
				si.Issues = append(si.Issues, IssueDiverged)
			}
		}
	}
}
