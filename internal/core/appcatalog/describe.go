package appcatalog

import (
	"strings"
)

// 简介回退链：
//  1. 人工维护的中文库（curated.go）：少量高频应用的精校文案；
//  2. 上游软件信息库的简介：生成时已统一译为简体中文（见 scripts/appcatalog），
//     因此这里拿到的 Desc 绝大多数是中文；
//  3. 平台自带描述（macOS Info.plist）。
//
// 关于 appCatalogEnglishDesc 开关：数据译成中文后，「显示上游英文描述」已无
// 实际意义，该设置保留仅为兼容旧配置文件，不再影响展示。极少数生成时因
// 翻译额度不足而未能翻译的条目仍是英文，它们会照常展示（不会因为某个开关
// 而消失），由 UI 的来源标注区分。

// CuratedDescription 返回人工整理的中文简介。
// key 依次尝试 bundle ID、应用名、应用名去 .app 后缀，均做小写归一化。
func CuratedDescription(bundleID, name string) string {
	for _, key := range []string{bundleID, name, strings.TrimSuffix(name, ".app")} {
		key = strings.ToLower(strings.TrimSpace(key))
		if key == "" {
			continue
		}
		if desc, ok := curatedDescriptions[key]; ok {
			return desc
		}
	}
	return ""
}

// DescribeOptions 控制简介回退链。
type DescribeOptions struct {
	// English 已废弃：数据在生成时即译成中文，此字段不再影响结果，
	// 保留是为了不破坏既有调用点与配置兼容。
	English bool
	// Platform 决定用哪套匹配链路（darwin / windows）。
	Platform string
	// Fallback 是平台自带的描述（macOS 的 NSHumanReadableDescription），可为空。
	Fallback string
	// Publisher / RegistryKey 仅 Windows 使用，用于提高匹配准确率。
	Publisher   string
	RegistryKey string
}

// Describe 返回最终展示用简介，并返回匹配来源以便 UI 标注可信度。
//
// 顺序：人工中文库 → 上游软件信息库简介（已是中文）→ 平台自带描述。
// 全部未命中返回空字符串，由前端显示「暂无简介」。
func Describe(bundleID, name string, opt DescribeOptions) (string, *Match) {
	platform := opt.Platform
	if platform == "" {
		platform = "darwin"
	}
	m := Lookup(platform, Query{BundleID: bundleID, AppName: name, Publisher: opt.Publisher, RegistryKey: opt.RegistryKey})
	// 人工库优先：只按「本机看到的标识」查（bundle ID / 应用名）。
	keys := []string{bundleID, name, strings.TrimSuffix(name, ".app")}
	for _, key := range keys {
		if desc := CuratedDescription(key, ""); desc != "" {
			return desc, m
		}
	}
	// 其次用上游简介（生成时已统一译为中文）。
	if m != nil && m.Desc != "" {
		return m.Desc, m
	}
	// 人工库再按上游标识补一次：仅在高置信度匹配时采用，避免张冠李戴。
	if m != nil && m.Confidence.Rank() >= ConfidenceHigh.Rank() {
		for _, key := range []string{m.ID, m.Name} {
			if desc := CuratedDescription(key, ""); desc != "" {
				return desc, m
			}
		}
	}
	if fb := strings.TrimSpace(opt.Fallback); fb != "" {
		return fb, m
	}
	return "", m
}
