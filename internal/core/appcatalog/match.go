package appcatalog

import (
	"strings"
	"sync"
	"unicode"
)

// 匹配链路：把「本机扫描到的应用」对应到上游记录。
//
// 实测结论（详见 todo.md 决策记录）：
//   - macOS 上 bundle ID 与 cask token 几乎从不相等（AlDente 的 bundle ID 是
//     com.apphousekitchen.aldente-pro，token 是 aldente），所以 bundle ID
//     不能作为主键，只能辅助确认；
//   - cask token 做「子串」匹配会误命中（短 token 如 git / duck 命中大量
//     无关应用），因此禁止纯子串匹配；
//   - winget 的 PackageName 与 Windows 注册表 DisplayName 高度一致，
//     PackageIdentifier 与 Uninstall 子键名精确相等，优先级更高。
//
// 因此匹配分级、逐级降级，并把置信度随结果返回，供 UI 展示与后续判定参考。

// MatchConfidence 是本机应用与上游记录匹配的可靠程度。
// 只用于展示与排序，不参与删除判定。
type MatchConfidence string

const (
	// ConfidenceExact：注册表标识 / 包标识精确相等（winget ID == PSChildName）。
	ConfidenceExact MatchConfidence = "exact"
	// ConfidenceHigh：归一化后的名称完全相等，或 bundle ID 出现在 cask 声明的 app 名中。
	ConfidenceHigh MatchConfidence = "high"
	// ConfidenceMedium：发布商 + 名称归一化相等，或名称包含关系唯一命中。
	ConfidenceMedium MatchConfidence = "medium"
	// ConfidenceNone：没有匹配。
	ConfidenceNone MatchConfidence = ""
)

// rank 用于比较置信度高低。
// Rank 返回置信度的可比高低（越大越可信），供调用方做分级判断。
func (c MatchConfidence) Rank() int {
	switch c {
	case ConfidenceExact:
		return 3
	case ConfidenceHigh:
		return 2
	case ConfidenceMedium:
		return 1
	}
	return 0
}

// Match 是一次匹配结果。
type Match struct {
	Kind       Kind            `json:"kind"`
	ID         string          `json:"id"`   // cask token 或 winget PackageIdentifier
	Name       string          `json:"name"` // 上游展示名
	Desc       string          `json:"desc,omitempty"`
	Homepage   string          `json:"homepage,omitempty"`
	Confidence MatchConfidence `json:"confidence"`
	// Zap 是该记录声明的残留路径（只有 cask 有）。
	Zap []string `json:"zap,omitempty"`
}

// Query 是一次匹配查询的输入。字段都可为空，按优先级逐级尝试。
type Query struct {
	// BundleID 是 macOS 的 CFBundleIdentifier。
	BundleID string
	// AppName 是 .app 文件名（不含后缀）或 Windows 的 DisplayName。
	AppName string
	// Publisher 是 Windows 注册表 Publisher（可选）。
	Publisher string
	// RegistryKey 是 Windows 注册表 Uninstall 子键名（即 PSChildName）。
	RegistryKey string
}

// minContainsLen 是允许「名称包含」匹配的最短归一化名称长度。
// 低于此长度的名称（如 "git"、"go"）做包含匹配会大面积误命中。
const minContainsLen = 6

// nameTokens 把名称切成分词（按分隔符、大小写切换与字母/数字边界），
// 用于「包含」匹配。实测反例：ClashX 是 FlClashX 的子串，Cursor 是
// CursorSense 的子串，纯子串匹配会把它们当成同一个应用。
func nameTokens(s string) []string {
	var out []string
	var cur []rune
	var prev rune
	flush := func() {
		if len(cur) > 0 {
			out = append(out, string(cur))
			cur = cur[:0]
		}
	}
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush()
			prev = 0
			continue
		}
		if len(cur) > 0 {
			// 小写->大写 或 字母<->数字 都视为词边界（FlClashX -> fl|clash|x）。
			if (unicode.IsUpper(r) && unicode.IsLower(prev)) ||
				(unicode.IsDigit(r) != unicode.IsDigit(prev)) {
				flush()
			}
		}
		cur = append(cur, unicode.ToLower(r))
		prev = r
	}
	flush()
	return out
}

// tokensContain 判断 needle 的分词序列是否完整、连续地出现在 haystack 中。
// 必须是连续子序列而非任意子集，避免 "code studio" 命中 "visual studio code"。
func tokensContain(haystack, needle []string) bool {
	if len(needle) == 0 || len(needle) > len(haystack) {
		return false
	}
	for i := 0; i+len(needle) <= len(haystack); i++ {
		ok := true
		for j := range needle {
			if haystack[i+j] != needle[j] {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// tokenForm 是分词后拼接的形式，用于要求「整词边界」一致的比较。
func tokenForm(s string) string { return strings.Join(nameTokens(s), " ") }

// normalizeName 把名称归一化为可比较形式：小写、只保留字母数字（含中文）。
// 例如 "Visual Studio Code" 与 "visualstudio.code" 都归一化为 "visualstudiocode"。
func normalizeName(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// index 是内置库的运行时索引。构建一次，之后只读，可并发查询。
type index struct {
	// wingetByID：PackageIdentifier 小写 -> winget 记录（与注册表子键名精确比对）。
	wingetByID map[string]*Winget
	// wingetByName：归一化 PackageName -> winget 记录（可能有多个，取第一个稳定顺序）。
	wingetByName map[string]*Winget
	// wingetByPubName：「发布商首段 + 名称」归一化 -> winget 记录，兜住
	// 上游 PackageName 与注册表 DisplayName 不一致的情况。
	wingetByPubName map[string]*Winget
	// caskByApp：归一化后的 .app 名称 -> cask 记录。
	caskByApp map[string]*Cask
	// caskByToken：小写 token -> cask 记录（bundle ID 精确相等时使用）。
	caskByToken map[string]*Cask
}

var (
	cacheMu sync.RWMutex
	cached  *index
	// sourceOf 记录当前索引来自哪里（"builtin" / "remote" / "test"）。
	// 用于判断是否需要用内置数据重新装载：仅凭 cached != nil 无法区分
	// 「已装载内置库」与「被测试塞入了别的目录」。
	sourceOf string
)

// SetCatalog 用给定目录重建索引。传 nil 或空目录会清空索引
// （之后所有查询都返回未命中，即回退到旧行为）。
func SetCatalog(c *Catalog) {
	SetCatalogSource(c, "")
}

// SetCatalogSource 与 SetCatalog 相同，但记录数据来源，供 BuiltinCatalog
// 判断是否需要重新装载内置数据。
func SetCatalogSource(c *Catalog, source string) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	cached = buildIndex(c)
	sourceOf = source
}

// currentSource 返回当前索引的来源标识。
func currentSource() string {
	cacheMu.RLock()
	defer cacheMu.RUnlock()
	return sourceOf
}

// buildIndex 把目录转换成查询索引；后写入的记录不覆盖先写入的，
// 保证结果与输入顺序一致（生成器已排序，故结果稳定）。
func buildIndex(c *Catalog) *index {
	idx := &index{
		wingetByID:      map[string]*Winget{},
		wingetByName:    map[string]*Winget{},
		wingetByPubName: map[string]*Winget{},
		caskByApp:       map[string]*Cask{},
		caskByToken:     map[string]*Cask{},
	}
	if c == nil {
		return idx
	}
	for i := range c.Winget {
		w := &c.Winget[i]
		id := strings.ToLower(w.ID)
		if _, ok := idx.wingetByID[id]; !ok {
			idx.wingetByID[id] = w
		}
		if key := normalizeName(w.Name); key != "" {
			if _, ok := idx.wingetByName[key]; !ok {
				idx.wingetByName[key] = w
			}
		}
		if w.Publisher != "" {
			// wingetByPubName 的键是「发布商标识首段 + 包名」，其中发布商标识
			// 取 PackageIdentifier 的首段（如 "Microsoft"），发布商字段的
			// 首词作为备用（如 "Mozilla" -> "Mozilla.Firefox"）。
			keys := []string{strings.SplitN(w.ID, ".", 2)[0]}
			if fields := strings.Fields(w.Publisher); len(fields) > 0 {
				keys = append(keys, fields[0])
			}
			for _, prefix := range keys {
				if key := normalizeName(prefix + " " + w.Name); key != "" {
					if _, ok := idx.wingetByPubName[key]; !ok {
						idx.wingetByPubName[key] = w
					}
				}
			}
		}
	}
	for i := range c.Casks {
		ck := &c.Casks[i]
		if tok := strings.ToLower(ck.Token); tok != "" {
			if _, ok := idx.caskByToken[tok]; !ok {
				idx.caskByToken[tok] = ck
			}
		}
		for _, app := range ck.Apps {
			if key := normalizeName(app); key != "" {
				if _, ok := idx.caskByApp[key]; !ok {
					idx.caskByApp[key] = ck
				}
			}
		}
	}
	return idx
}

// Lookup 在给定平台的索引里查找一条最可信的记录。
// 没有任何命中时返回 nil（调用方回退到原有行为）。
//
// platform 决定主键优先级：
//   - darwin：先 bundle ID，再 .app 名；
//   - windows：先注册表子键名（精确），再 DisplayName。
//
// 主平台未命中时会尝试另一套链路：例如用户通过第三方工具在 macOS 上
// 装了只在 winget 收录的软件，英文档仍可命中。两级命中都要求置信度
// 至少为 medium，绝不用弱匹配去猜。
func Lookup(platform string, q Query) *Match {
	cacheMu.RLock()
	idx := cached
	cacheMu.RUnlock()
	if idx == nil {
		return nil
	}
	if platform == "windows" {
		if m := idx.lookupWindows(q); m != nil {
			return m
		}
		return idx.lookupDarwin(q)
	}
	if m := idx.lookupDarwin(q); m != nil {
		return m
	}
	return idx.lookupWindows(q)
}

// lookupDarwin 按 macOS 的匹配顺序查找。
func (idx *index) lookupDarwin(q Query) *Match {
	// 第一级：bundle ID 与 cask token 精确相等（少见，但一旦相等即最可信）。
	if bid := strings.ToLower(strings.TrimSpace(q.BundleID)); bid != "" {
		if ck, ok := idx.caskByToken[bid]; ok {
			return caskMatch(ck, ConfidenceExact)
		}
	}
	// 第二级：.app 名称归一化完全相等。
	name := strings.TrimSuffix(strings.TrimSpace(q.AppName), ".app")
	if key := normalizeName(name); key != "" {
		if ck, ok := idx.caskByApp[key]; ok {
			return caskMatch(ck, ConfidenceHigh)
		}
		// 注意：这里刻意不做「名称包含」匹配。
		// 真实反例：ClashX 的分词是 [clash, x]，而 FlClashX 是 [fl, clash, x]，
		// 按词边界也构成包含关系；Cursor 同理会被 CursorSense 冒认。名称层面的
		// 模糊匹配无法可靠区分「同一应用的变体」与「名字相近的不同应用」，而
		// 用错数据的代价是展示另一款软件的简介与残留路径。宁可漏配，不可错配。
	}
	return nil
}

// lookupWindows 按 Windows 的匹配顺序查找。
func (idx *index) lookupWindows(q Query) *Match {
	display := strings.TrimSpace(q.AppName)
	// 第一级：注册表 Uninstall 子键名 == PackageIdentifier（精确）。
	registryKey := strings.TrimSpace(q.RegistryKey)
	if registryKey == "" {
		registryKey = strings.TrimSpace(q.BundleID)
	}
	if registryKey != "" {
		if w, ok := idx.wingetByID[strings.ToLower(registryKey)]; ok {
			return wingetMatch(w, ConfidenceExact)
		}
	}
	// 第二级：DisplayName 归一化完全相等，或「发布商前缀 + DisplayName」等于包名。
	// 后者对应上游 PackageName 带发布商前缀的情况（注册表 DisplayName 常不带）：
	// Chrome 的 DisplayName 是 "Google Chrome"，包名也是 "Google Chrome"；
	// VS Code 的 DisplayName 是 "Visual Studio Code"，包名是 "Microsoft Visual Studio Code"。
	key := normalizeName(display)
	if key != "" {
		if w, ok := idx.wingetByName[key]; ok {
			return wingetMatch(w, ConfidenceHigh)
		}
		// 注册表的 Publisher 可能是 "Microsoft Corporation"，也可能就是
		// PackageIdentifier 的首段；两种来源都试，不依赖单一字段的质量。
		for _, prefix := range publisherPrefixes(q) {
			// 先试「前缀 + 名称」索引（覆盖 DisplayName 与 PackageName 完全拼合的情况），
			// 再试「前缀 + PackageName」，后者能覆盖 PackageName 前缀与前缀不同的情况。
			if w, ok := idx.wingetByPubName[normalizeName(prefix+" "+display)]; ok {
				return wingetMatch(w, ConfidenceHigh)
			}
			if w, ok := idx.wingetByName[normalizeName(prefix+" "+display)]; ok {
				return wingetMatch(w, ConfidenceHigh)
			}
		}
		// 同样不做名称包含匹配，理由见 lookupDarwin。
	}
	return nil
}

// publisherPrefixes 返回可用于拼「发布商 + 名称」的候选前缀：
// 注册表 Publisher 的首词，以及注册表子键名的首段。
func publisherPrefixes(q Query) []string {
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s != "" && !seen[strings.ToLower(s)] {
			seen[strings.ToLower(s)] = true
			out = append(out, s)
		}
	}
	if fields := strings.Fields(q.Publisher); len(fields) > 0 {
		add(fields[0])
	}
	key := strings.TrimSpace(q.RegistryKey)
	if key == "" {
		key = strings.TrimSpace(q.BundleID)
	}
	if i := strings.Index(key, "."); i > 0 {
		add(key[:i])
	}
	return out
}

func caskMatch(ck *Cask, conf MatchConfidence) *Match {
	if ck == nil {
		return nil
	}
	return &Match{Kind: KindCask, ID: ck.Token, Name: ck.Name, Desc: ck.Desc, Confidence: conf, Zap: ck.Zap}
}

func wingetMatch(w *Winget, conf MatchConfidence) *Match {
	if w == nil {
		return nil
	}
	return &Match{Kind: KindWinget, ID: w.ID, Name: w.Name, Desc: w.ShortDesc, Homepage: w.Homepage, Confidence: conf}
}

// ZapPaths 返回一条匹配记录声明的残留路径。
// 只有 cask 记录带 zap；其余情况返回 nil。
func (m *Match) ZapPaths() []string {
	if m == nil {
		return nil
	}
	return m.Zap
}
