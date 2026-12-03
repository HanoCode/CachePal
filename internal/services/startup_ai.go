package services

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/explain"
	"github.com/HanoCode/CachePal/internal/core/sysmaint/startup"
)

// StartupAIItemDTO is one item's analysis, flattened for the Wails binding.
// Status: ok (AI) | fallback (rule-based) .
type StartupAIItemDTO struct {
	Function      string `json:"function"`
	EnableEffect  string `json:"enableEffect"`
	DisableEffect string `json:"disableEffect"`
	BootImpact    string `json:"bootImpact"`
	Advice        string `json:"advice"`
	Source        string `json:"source"` // ai | rule
	Status        string `json:"status"` // ok | fallback
	Message       string `json:"message,omitempty"`
}

// StartupAIOverviewDTO is the page-level qualitative analysis.
type StartupAIOverviewDTO struct {
	Text    string `json:"text"`
	Source  string `json:"source"` // ai | rule
	Status  string `json:"status"` // ok | fallback
	Message string `json:"message,omitempty"`
}

// startupAIClient returns nil when AI explanation is off or unconfigured.
func (s *StartupService) startupAIClient() *explain.Client {
	if s == nil || s.Settings == nil {
		return nil
	}
	st := s.Settings.LoadSettings()
	if !st.AIExplain || strings.TrimSpace(st.AIModel) == "" {
		return nil
	}
	headers := make([]explain.Header, 0, len(st.AICustomHeaders))
	for _, h := range st.AICustomHeaders {
		headers = append(headers, explain.Header{Name: h.Name, Value: h.Value})
	}
	return &explain.Client{
		Provider:    st.AIProvider,
		Endpoint:    st.AIEndpoint,
		Model:       st.AIModel,
		APIKey:      st.AIAPIKey,
		Reasoning:   st.AIReasoning,
		Temperature: st.AITemperature,
		MaxTokens:   st.AIMaxTokens,
		Timeout:     time.Duration(st.AITimeoutMs) * time.Millisecond,
		Headers:     headers,
	}
}

// heavyStartupNames are daemons known to do real work at login. Presence is a
// qualitative hint only — never a measured cost.
var heavyStartupNames = []string{
	"mysql", "mariadb", "redis", "postgres", "mongodb", "docker",
	"nginx", "apache", "tomcat", "jenkins", "elasticsearch", "kafka",
	"virtualbox", "vmware", "gradle",
}

func isHeavyStartup(label, program string) bool {
	name := strings.ToLower(filepath.Base(program))
	if name == "." || name == "/" {
		name = strings.ToLower(label)
	}
	for _, heavy := range heavyStartupNames {
		if strings.Contains(name, heavy) || strings.Contains(strings.ToLower(label), heavy) {
			return true
		}
	}
	return false
}

func startupMeta(it startup.Item) explain.StartupItemMeta {
	return explain.StartupItemMeta{
		Name:      it.Label,
		Kind:      it.Kind,
		Source:    string(it.Source),
		AppSystem: it.AppleSystem,
		CanToggle: it.CanToggle,
		RunAtLoad: it.RunAtLoad,
		Loaded:    it.Loaded,
		Disabled:  it.Disabled,
		Heavy:     isHeavyStartup(it.Label, it.Program),
	}
}

// ExplainItem analyses one startup item by label. It never sends paths,
// arguments or file contents to the model. Unconfigured/failed → rule fallback.
func (s *StartupService) ExplainItem(label string) StartupAIItemDTO {
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintStartup") {
		return StartupAIItemDTO{Status: "fallback", Message: "启动项管理未启用"}
	}
	items, err := startup.Scan()
	if err != nil {
		return StartupAIItemDTO{Status: "fallback", Message: "无法获取启动项清单"}
	}
	var target *startup.Item
	for i := range items {
		if items[i].Label == label {
			target = &items[i]
			break
		}
	}
	if target == nil {
		return StartupAIItemDTO{Status: "fallback", Message: "启动项不在清单中"}
	}
	meta := startupMeta(*target)
	if client := s.startupAIClient(); client != nil {
		if e, ok := client.StartupItem(context.Background(), meta); ok {
			return StartupAIItemDTO{
				Function: e.Function, EnableEffect: e.EnableEffect,
				DisableEffect: e.DisableEffect, BootImpact: e.BootImpact,
				Advice: e.Advice, Source: "ai", Status: "ok",
			}
		}
	}
	e := ruleStartupExplanation(meta)
	return StartupAIItemDTO{
		Function: e.Function, EnableEffect: e.EnableEffect,
		DisableEffect: e.DisableEffect, BootImpact: e.BootImpact,
		Advice: e.Advice, Source: "rule", Status: "fallback",
		Message: "AI 未启用、配置不可用或返回不合规则，已显示基于元数据的判断",
	}
}

// ExplainOverview analyses the whole startup list using aggregate counts only.
func (s *StartupService) ExplainOverview() StartupAIOverviewDTO {
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintStartup") {
		return StartupAIOverviewDTO{Status: "fallback", Message: "启动项管理未启用"}
	}
	items, err := startup.Scan()
	if err != nil {
		return StartupAIOverviewDTO{Status: "fallback", Message: "无法获取启动项清单"}
	}
	var ctx explain.StartupOverviewContext
	heavy := make([]string, 0, 4)
	for _, it := range items {
		ctx.Total++
		disabled := it.Disabled || it.Unknown
		if !disabled {
			ctx.Enabled++
		}
		if it.Source == startup.SourceUser {
			ctx.UserLevel++
		} else {
			ctx.SystemLevel++
		}
		if it.CanToggle {
			ctx.Toggleable++
		}
		if isHeavyStartup(it.Label, it.Program) && !disabled {
			ctx.HeavyCount++
			if len(heavy) < 6 {
				heavy = append(heavy, it.Label)
			}
		}
	}
	ctx.HeavyNames = strings.Join(heavy, "、")
	if client := s.startupAIClient(); client != nil {
		if text, ok := client.StartupOverview(context.Background(), ctx); ok {
			return StartupAIOverviewDTO{Text: text, Source: "ai", Status: "ok"}
		}
	}
	return StartupAIOverviewDTO{
		Text: ruleStartupOverview(ctx), Source: "rule", Status: "fallback",
		Message: "AI 未启用、配置不可用或返回不合规则，已显示基于清单的判断",
	}
}

func ruleStartupExplanation(m explain.StartupItemMeta) explain.StartupExplanation {
	k := m.Kind
	if k == "" {
		k = "启动项"
	}
	role := "登录时自动运行的一项" + k
	enable := "登录时会自动启动，可能占用少量内存与后台资源。"
	disable := "关闭后不再随登录自动运行；程序文件保留，需要时可手动打开。"
	boot := "影响较小，无法从元数据判断"
	advice := "建议保留：当前没有证据表明它拖慢启动。"
	if m.AppSystem || m.Source == "system" || !m.CanToggle {
		role = "系统组件，登录时的基础服务。"
		advice = "建议保留：系统组件受保护，关闭可能影响系统功能。"
	} else if m.Heavy {
		role = "登录时启动的后台服务（" + k + "）。"
		enable = "登录时启动，可能常驻内存并占用 CPU、端口等资源。"
		disable = "关闭后不会随登录启动；相关程序和数据保留，需要时手动启动即可。"
		boot = "可能拖慢登录：这类后台服务在启动阶段初始化较慢。"
		advice = "建议按使用频率决定：不常用时可以考虑禁用。"
	} else if strings.Contains(strings.ToLower(m.Name), "helper") || strings.Contains(strings.ToLower(m.Name), "update") {
		advice = "建议复核：确认它对应的应用仍需开机自启，否则可以考虑禁用。"
	}
	if m.Disabled {
		enable = "当前已禁用；开启后会在登录时运行。"
		disable = "当前已禁用；保持禁用不会改变现有状态。"
	}
	return explain.StartupExplanation{
		Function: role, EnableEffect: enable, DisableEffect: disable,
		BootImpact: boot, Advice: advice, Source: "rule",
	}
}

func ruleStartupOverview(m explain.StartupOverviewContext) string {
	var b strings.Builder
	b.WriteString("当前共 ")
	b.WriteString(strconv.Itoa(m.Total))
	b.WriteString(" 个启动项，其中 ")
	b.WriteString(strconv.Itoa(m.Enabled))
	b.WriteString(" 个已启用（用户级 ")
	b.WriteString(strconv.Itoa(m.UserLevel))
	b.WriteString("、系统级 ")
	b.WriteString(strconv.Itoa(m.SystemLevel))
	b.WriteString("）。")
	if m.HeavyCount > 0 {
		b.WriteString("其中 ")
		b.WriteString(strconv.Itoa(m.HeavyCount))
		b.WriteString(" 个属于数据库、容器等较重后台服务（")
		b.WriteString(m.HeavyNames)
		b.WriteString("），这类服务更可能在登录阶段占用资源。")
	}
	b.WriteString("系统级项受保护；用户级项可按需禁用。")
	if m.HeavyCount > 0 {
		b.WriteString("总体建议：先复核不常用的后台服务，保留日常工作依赖的项。")
	} else {
		b.WriteString("总体建议：维持现状，无需调整。")
	}
	b.WriteString("macOS 不提供单个启动项的实测耗时，以上为定性判断。")
	return b.String()
}
