package uninstall

import (
	"strings"

	"github.com/HanoCode/CachePal/internal/core/appcatalog"
)

// 应用简介。
//
// 展示优先级（见 DescribeApp）：平台自带描述（Info.plist）→ 人工中文库 →
// 上游软件信息库（生成时已统一译为简体中文）。
// 中文库与软件信息库都在 internal/core/appcatalog，随上游数据一起生成，
// 本文件只做适配与来源标注。
//
// LookupDescription 仍保持「人工库 → plist」的旧语义，供扫描阶段快速取值；
// 最终展示以 DescribeApp 为准。

// LookupDescription 返回应用简介：内置中文库优先，其次平台自带描述。
// bundleID 与 name 均做小写归一化；name 同时尝试去掉 .app 后缀。
func LookupDescription(bundleID, name, plistDescription string) string {
	if desc := appcatalog.CuratedDescription(bundleID, name); desc != "" {
		return desc
	}
	return strings.TrimSpace(plistDescription)
}

// ResolveDescription 返回最终展示用简介（只取文本，不区分来源）。
// 完整信息（来源 + 命中的上游记录）请用 DescribeApp。
func ResolveDescription(app App) string {
	desc, _, _ := DescribeApp(app)
	return desc
}

// PlatformMatch 返回本机应用在上游软件信息库中的匹配结果（可能为 nil）。
// 供 services 层标注简介来源、展示上游主页等，不参与任何删除判定。
func PlatformMatch(app App) *appcatalog.Match {
	m := appcatalog.Lookup(appcatalogPlatform(), appcatalog.Query{
		BundleID:    app.BundleID,
		AppName:     app.Name,
		Publisher:   app.Publisher,
		RegistryKey: app.RegistryKey,
	})
	return m
}

// appcatalogPlatform 返回匹配链路所需的平台标识。
func appcatalogPlatform() string {
	return runtimeGOOS()
}

// 简介来源标识（随 DTO 下发，字段 DescriptionSource）。
const (
	// SourcePlist 表示描述来自应用自带的 Info.plist。
	SourcePlist = "plist"
	// SourceCurated 表示描述来自人工维护的中文库。
	SourceCurated = "curated"
	// SourceUpstream 表示描述来自上游软件信息库（生成时已译为中文）。
	SourceUpstream = "upstream"
	// SourceEmpty 表示没有任何可用描述。
	SourceEmpty = "empty"
)

// DescribeApp 返回应用的展示简介、来源标识与命中的上游记录 ID。
// services 层直接使用本函数，避免在两层各写一套来源判定。
func DescribeApp(app App) (desc, source, match string) {
	m := PlatformMatch(app)
	if m != nil {
		match = m.ID
	}
	// 1. 平台自带描述（Info.plist）。
	if d := strings.TrimSpace(app.PlistDescription); d != "" {
		return d, SourcePlist, match
	}
	// 2. 人工维护的中文库。
	if d := appcatalog.CuratedDescription(app.BundleID, app.Name); d != "" {
		return d, SourceCurated, match
	}
	// 3. 上游软件信息库（生成阶段已译为中文）。
	if m != nil && m.Desc != "" {
		return m.Desc, SourceUpstream, match
	}
	// 4. 高置信度匹配时，再按上游标识查一次人工库。
	if m != nil && m.Confidence.Rank() >= appcatalog.ConfidenceHigh.Rank() {
		for _, key := range []string{m.ID, m.Name} {
			if d := appcatalog.CuratedDescription(key, ""); d != "" {
				return d, SourceCurated, match
			}
		}
	}
	return "", SourceEmpty, match
}
