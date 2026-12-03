// Package aimodels 只读盘点本机已下载的本地模型。
//
// 覆盖 Ollama、LM Studio、Hugging Face Hub、llama.cpp 与 oMLX 的常见目录布局。
// 本包只测量大小与位置，不加载模型、不执行运行时命令、不删除任何文件；模型
// 权重属于 measure_only，清理仍由规则引擎与 clean 管线决定。
package aimodels

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// 运行时标识。展示名由前端映射，避免把品牌名写进 DTO。
const (
	RuntimeOllama   = "ollama"
	RuntimeLMStudio = "lmstudio"
	RuntimeHF       = "huggingface"
	RuntimeLlamaCPP = "llamacpp"
	RuntimeOMLX     = "omlx"
)

// Model 是一个本地模型（或一个模型目录）的只读盘点结果。
type Model struct {
	Runtime   string `json:"runtime"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	SizeBytes int64  `json:"sizeBytes"`
	FileCount int    `json:"fileCount"`
	// Modified 是该模型目录/文件最近的修改时间（RFC3339），未知时为空。
	Modified string `json:"modified,omitempty"`
}

// Discover 扫描 home 下的本地模型目录，按大小降序返回。
// 单个运行时读取失败不影响其它运行时；不存在的目录静默跳过。
func Discover(home string) []Model {
	if home == "" {
		return []Model{}
	}
	var out []Model
	out = append(out, discoverOllama(home)...)
	out = append(out, discoverLMStudio(home)...)
	out = append(out, discoverHF(home)...)
	out = append(out, discoverLlamaCPP(home)...)
	out = append(out, discoverOMLX(home)...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].SizeBytes > out[j].SizeBytes })
	return out
}

// discoverOllama 解析 manifests 下的模型清单，名称取 <model>:<tag>，
// 大小按 manifest 引用的 blob 去重求和。blob 缺失时大小为 0，不猜测。
func discoverOllama(home string) []Model {
	root := filepath.Join(home, ".ollama", "models")
	manifests := filepath.Join(root, "manifests")
	blobs := filepath.Join(root, "blobs")
	var out []Model
	_ = filepath.WalkDir(manifests, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(manifests, p)
		if err != nil {
			return nil
		}
		parts := strings.Split(rel, string(filepath.Separator))
		if len(parts) < 2 {
			return nil
		}
		name := parts[len(parts)-2] + ":" + parts[len(parts)-1]
		if len(parts) >= 3 && parts[0] == "registry.ollama.ai" && parts[1] == "library" {
			name = parts[2] + ":" + parts[len(parts)-1]
		}
		size, files := ollamaManifestSize(p, blobs)
		m := Model{
			Runtime:   RuntimeOllama,
			Name:      name,
			Path:      p,
			SizeBytes: size,
			FileCount: files,
		}
		if fi, err := os.Stat(p); err == nil {
			m.Modified = fi.ModTime().Format(time.RFC3339)
		}
		out = append(out, m)
		return nil
	})
	return out
}

// ollamaManifestSize 汇总 manifest layers 引用到的 blob 大小，按 digest 去重。
func ollamaManifestSize(manifest, blobs string) (int64, int) {
	data, err := os.ReadFile(manifest)
	if err != nil {
		return 0, 0
	}
	var doc struct {
		Config struct {
			Digest string `json:"digest"`
		} `json:"config"`
		Layers []struct {
			Digest string `json:"digest"`
		} `json:"layers"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return 0, 0
	}
	seen := map[string]bool{}
	var size int64
	var files int
	add := func(digest string) {
		if digest == "" || seen[digest] {
			return
		}
		seen[digest] = true
		name := strings.ReplaceAll(digest, ":", "-")
		if fi, err := os.Stat(filepath.Join(blobs, name)); err == nil && fi.Mode().IsRegular() {
			size += fi.Size()
			files++
		}
	}
	add(doc.Config.Digest)
	for _, l := range doc.Layers {
		add(l.Digest)
	}
	return size, files
}

// discoverLMStudio 把 ~/.lmstudio/models/<publisher>/<repo> 视为一个模型。
func discoverLMStudio(home string) []Model {
	root := filepath.Join(home, ".lmstudio", "models")
	return discoverTwoLevelDirs(root, RuntimeLMStudio)
}

// discoverHF 把 ~/.cache/huggingface/hub/models--<org>--<name> 视为一个模型。
func discoverHF(home string) []Model {
	root := filepath.Join(home, ".cache", "huggingface", "hub")
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []Model
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "models--") {
			continue
		}
		name := strings.TrimPrefix(e.Name(), "models--")
		name = strings.ReplaceAll(name, "--", "/")
		p := filepath.Join(root, e.Name())
		size, files := measure(p)
		m := Model{Runtime: RuntimeHF, Name: name, Path: p, SizeBytes: size, FileCount: files}
		if fi, err := e.Info(); err == nil {
			m.Modified = fi.ModTime().Format(time.RFC3339)
		}
		out = append(out, m)
	}
	return out
}

// discoverLlamaCPP 把缓存目录里的 .gguf 文件各视为一个模型。
func discoverLlamaCPP(home string) []Model {
	roots := []string{
		filepath.Join(home, "Library", "Caches", "llama.cpp"),
		filepath.Join(home, ".cache", "llama.cpp"),
	}
	var out []Model
	for _, root := range roots {
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(strings.ToLower(p), ".gguf") {
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				return nil
			}
			out = append(out, Model{
				Runtime:   RuntimeLlamaCPP,
				Name:      filepath.Base(p),
				Path:      p,
				SizeBytes: fi.Size(),
				FileCount: 1,
				Modified:  fi.ModTime().Format(time.RFC3339),
			})
			return nil
		})
	}
	return out
}

// discoverOMLX 把 ~/.omlx/models/<name> 视为一个模型。
func discoverOMLX(home string) []Model {
	root := filepath.Join(home, ".omlx", "models")
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []Model
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		p := filepath.Join(root, e.Name())
		size, files := measure(p)
		m := Model{Runtime: RuntimeOMLX, Name: e.Name(), Path: p, SizeBytes: size, FileCount: files}
		if fi, err := e.Info(); err == nil {
			m.Modified = fi.ModTime().Format(time.RFC3339)
		}
		out = append(out, m)
	}
	return out
}

// discoverTwoLevelDirs 把 root 下第二层的目录各视为一个模型。
// 没有第二层目录时退回第一层，兼容平铺布局。
func discoverTwoLevelDirs(root, runtime string) []Model {
	first, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []Model
	for _, a := range first {
		if !a.IsDir() {
			continue
		}
		second, err := os.ReadDir(filepath.Join(root, a.Name()))
		if err != nil {
			continue
		}
		found := false
		for _, b := range second {
			if !b.IsDir() {
				continue
			}
			found = true
			p := filepath.Join(root, a.Name(), b.Name())
			size, files := measure(p)
			m := Model{Runtime: runtime, Name: a.Name() + "/" + b.Name(), Path: p, SizeBytes: size, FileCount: files}
			if fi, err := b.Info(); err == nil {
				m.Modified = fi.ModTime().Format(time.RFC3339)
			}
			out = append(out, m)
		}
		if !found {
			p := filepath.Join(root, a.Name())
			size, files := measure(p)
			m := Model{Runtime: runtime, Name: a.Name(), Path: p, SizeBytes: size, FileCount: files}
			if fi, err := a.Info(); err == nil {
				m.Modified = fi.ModTime().Format(time.RFC3339)
			}
			out = append(out, m)
		}
	}
	return out
}

// measure 统计路径大小与文件数；内部软链不跟随、不统计。
func measure(root string) (int64, int) {
	st, err := os.Lstat(root)
	if err != nil {
		return 0, 0
	}
	if !st.IsDir() {
		if st.Mode()&os.ModeSymlink != 0 {
			return 0, 0
		}
		return st.Size(), 1
	}
	var size int64
	var files int
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return filepath.SkipDir
		}
		if d.IsDir() {
			return nil
		}
		files++
		if info, err := d.Info(); err == nil {
			size += info.Size()
		}
		return nil
	})
	return size, files
}
