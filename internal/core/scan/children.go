package scan

import (
	"context"
	"os"
	"path/filepath"

	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/safety"
)

// Child 是规则路径下的一层直接子项（文件或文件夹），供明细页按需列出。
type Child struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	IsDir     bool   `json:"isDir"`
	SizeBytes int64  `json:"sizeBytes"`
	ItemCount int    `json:"itemCount"`
	// Identity 是列出时的快照，清理前由执行器复检（TOCTOU 防护）。
	Identity identity.FileIdentity `json:"-"`
}

// ListChildren 只读地列出 root 的直接子项并测量大小。
// 被安全策略拒绝的子项不出现在结果中；符号链接只计为一项且不跟随。
// 该函数不修改文件系统。
func ListChildren(ctx context.Context, policy *safety.Policy, root string) ([]Child, error) {
	return listChildren(ctx, policy, root, true)
}

// ListChildrenForMeasure 列出仅供查看的子项：保留路径级检查（受保护目录、
// deny glob、符号链接），但跳过文件级判定（受保护文件名/扩展名）。
// measure_only 项本就不提供勾选，模型权重文件应可见以便用户了解占用来源。
func ListChildrenForMeasure(ctx context.Context, policy *safety.Policy, root string) ([]Child, error) {
	return listChildren(ctx, policy, root, false)
}

func listChildren(ctx context.Context, policy *safety.Policy, root string, enforceFileRules bool) ([]Child, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	out := make([]Child, 0, len(entries))
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		p := filepath.Join(root, e.Name())
		fi, err := e.Info()
		if err != nil {
			continue
		}
		if policy != nil {
			if err := policy.CheckInfo(p, fi); err != nil {
				continue
			}
			if enforceFileRules {
				if verdict, _ := policy.Judge(p, fi.ModTime()); verdict == safety.VerdictDenied {
					continue
				}
			}
		}
		size, count := measurePath(p)
		out = append(out, Child{
			Path:      p,
			Name:      e.Name(),
			IsDir:     e.Type().IsDir(),
			SizeBytes: size,
			ItemCount: count,
			Identity:  identity.FromInfo(fi),
		})
	}
	return out, nil
}
