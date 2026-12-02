// Package appcatalog 维护 CachePal 的软件信息库：把上游的公开软件元数据
// （Homebrew Cask、Microsoft winget-pkgs）归一化成本地可匹配的索引，供
// 卸载页补齐应用简介、发现上游声明的残留路径。
//
// 设计边界（重要）：
//   - 本包只做「数据 + 匹配」，不产生任何风险语义。Risk 只存在于 core/rule。
//   - 上游声明的残留路径（cask 的 zap 块）只是候选来源，最终是否可删仍由
//     safety 在清理管线里逐层拦截；本包不提供删除、不 stat 文件系统。
//   - 匹配失败必须回退到「没有数据」的旧行为，绝不因为「匹配上了」放宽边界。
//   - 第三方数据不参与任何保护名单判定（Protected 仍然只看本地内置名单）。
//
// 数据来源与许可证：
//   - Homebrew/homebrew-cask（BSD-2-Clause），经敲定 JSON 归档获取；
//   - microsoft/winget-pkgs（MIT）。
//
// 两者均要求保留署名，见 Sources。
package appcatalog

// SchemaVersion 是内置库文件的格式版本。生成器与运行时都会校验；
// 不匹配时拒绝加载并回退到内置库，避免旧格式被误读。
const SchemaVersion = 1

// Kind 标识一条记录来自哪个上游。
type Kind string

const (
	KindCask   Kind = "cask"
	KindWinget Kind = "winget"
)

// Cask 是一条 Homebrew Cask 记录（已归一化为 CachePal 需要的字段）。
type Cask struct {
	// Token 是 cask 的稳定标识（如 "aldente"）。它不是 bundle ID。
	Token string `json:"t"`
	// Name 是 cask 展示名（如 "AlDente"）。
	Name string `json:"n"`
	// Apps 是该 cask 安装的 .app 名称，不含 .app 后缀。
	Apps []string `json:"a,omitempty"`
	// Desc 是上游英文简介。
	Desc string `json:"d,omitempty"`
	// Zap 是上游声明的残留路径（含 ~ 前缀），已清洗，见 cleanZap。
	Zap []string `json:"z,omitempty"`
}

// Winget 是一条 winget-pkgs 包记录（每个 PackageIdentifier 只保留最高版本）。
type Winget struct {
	// ID 是 PackageIdentifier（如 "Microsoft.VisualStudioCode"），
	// 也是 Windows 注册表 Uninstall 子键名，可与 PSChildName 精确比对。
	ID string `json:"i"`
	// Name 是 PackageName，通常与注册表 DisplayName 一致。
	Name string `json:"n"`
	// Publisher 是上游发布商。
	Publisher string `json:"p,omitempty"`
	// ShortDesc 是上游英文简短描述。
	ShortDesc string `json:"d,omitempty"`
	// Homepage 是项目主页。
	Homepage string `json:"h,omitempty"`
}

// Catalog 是内置库文件的根结构。
type Catalog struct {
	Version int      `json:"version"`
	BuiltAt string   `json:"builtAt"`
	Casks   []Cask   `json:"casks,omitempty"`
	Winget  []Winget `json:"winget,omitempty"`
}

// Source 描述一个数据来源及其许可，用于「关于」页与设置页署名。
type Source struct {
	ID        Kind   `json:"id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	License   string `json:"license"`
	Copyright string `json:"copyright"`
}

// Sources 是内置库的全部上游来源（署名义务：BSD-2-Clause / MIT）。
var Sources = []Source{
	{
		ID:        KindCask,
		Name:      "Homebrew Cask",
		URL:       "https://github.com/Homebrew/homebrew-cask",
		License:   "BSD-2-Clause",
		Copyright: "Copyright (c) Homebrew contributors",
	},
	{
		ID:        KindWinget,
		Name:      "winget-pkgs",
		URL:       "https://github.com/microsoft/winget-pkgs",
		License:   "MIT",
		Copyright: "Copyright (c) Microsoft Corporation",
	},
}
