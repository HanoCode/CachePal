//go:build windows

package optimization

import (
	"context"
	"errors"
	"fmt"

	"golang.org/x/sys/windows/registry"
)

// Scan 读取当前用户的注册表值，判断每项是否已处于优化状态。
// 键打不开时标为不可用；值缺失视为系统默认值，仍允许启用优化。
func Scan(ctx context.Context) ([]Item, error) {
	out := make([]Item, len(WindowsDefinitions))
	copy(out, WindowsDefinitions)
	for i := range out {
		spec, ok := winSettings[out[i].ID]
		if !ok {
			out[i].Available = false
			continue
		}
		cur, available := readWinValue(spec)
		out[i].Available = available
		if available {
			out[i].Optimized = cur == spec.optimized
		}
	}
	return out, nil
}

// Apply 只接受 winSettings 中声明的 ID，写入 optimized 或 def 两个固定值之一。
// 不接受任意注册表路径、值名或目标，避免前端越权写入。
func Apply(ctx context.Context, id string, target Target) error {
	spec, ok := winSettings[id]
	if !ok {
		return fmt.Errorf("unknown optimization %q", id)
	}
	var want winScalar
	switch target {
	case Optimized:
		want = spec.optimized
	case Default:
		want = spec.def
	default:
		return fmt.Errorf("unknown target %q", target)
	}
	if err := writeWinValue(spec, want); err != nil {
		return fmt.Errorf("写入 %s\\%s 失败: %w", spec.key, spec.value, err)
	}
	return nil
}

func readWinValue(spec winSpec) (winScalar, bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, spec.key, registry.QUERY_VALUE)
	if err != nil {
		return winScalar{}, false
	}
	defer k.Close()
	switch spec.kind {
	case winDWord:
		v, _, err := k.GetIntegerValue(spec.value)
		if err != nil {
			return spec.def, true // 值缺失 = 系统默认
		}
		return winScalar{d: uint32(v)}, true
	case winString:
		v, _, err := k.GetStringValue(spec.value)
		if err != nil {
			return spec.def, true
		}
		return winScalar{s: v}, true
	}
	return winScalar{}, false
}

func writeWinValue(spec winSpec, v winScalar) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, spec.key, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	switch spec.kind {
	case winDWord:
		return k.SetDWordValue(spec.value, v.d)
	case winString:
		return k.SetStringValue(spec.value, v.s)
	}
	return errors.New("unsupported registry value kind")
}
