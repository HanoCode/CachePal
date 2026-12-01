package sessions

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"text/tabwriter"
	"time"
)

// ViewSchemaVersion 是聚合视图 JSON 的结构版本。
const ViewSchemaVersion = 1

// ViewDisclaimer 随视图下发：聚合只是按元数据分组的认知辅助，不判断内容是否重复。
const ViewDisclaimer = "聚合视图按项目目录与会话 ID 前缀分组，是认知辅助，不等于内容去重或合并。删除仍针对单个会话。"

// AgeBuckets 是最近使用时间分布。
type AgeBuckets struct {
	Within7d  int   `json:"within7d"`
	D7To30    int   `json:"d7to30"`
	Over30d   int   `json:"over30d"`
	Bytes7d   int64 `json:"bytesWithin7d"`
	Bytes7_30 int64 `json:"bytes7to30"`
	BytesOver int64 `json:"bytesOver30d"`
}

// Group 是聚合视图中的一组。
type Group struct {
	Key          string     `json:"key"`
	Agent        string     `json:"agent"`
	Project      string     `json:"project"`
	IDPrefix     string     `json:"idPrefix"`
	SessionCount int        `json:"sessionCount"`
	FileCount    int        `json:"fileCount"`
	TotalBytes   int64      `json:"totalBytes"`
	Ages         AgeBuckets `json:"ages"`
	Newest       time.Time  `json:"newest"`
	Oldest       time.Time  `json:"oldest"`
	// SessionIDs 是组内会话。批量隔离时据此构造清单，但确认仍按会话逐个列出。
	SessionIDs []string `json:"sessionIds"`
}

// View 是聚合视图的 JSON 顶层结构。
type View struct {
	SchemaVersion int       `json:"schemaVersion"`
	GeneratedAt   time.Time `json:"generatedAt"`
	PrefixLen     int       `json:"prefixLen"`
	Disclaimer    string    `json:"disclaimer"`
	Boundary      string    `json:"boundary"`
	Groups        []Group   `json:"groups"`
}

// Aggregate 按 agent + 项目目录 + 会话 ID 前 prefixLen 个字符分组。
// prefixLen=0 表示只按项目分组。注意：Claude 会话 ID 为随机 UUIDv4，
// 前缀分组只是把大项目切成若干固定桶，不带任何语义。
func Aggregate(infos []Info, prefixLen int, now time.Time) View {
	v := View{SchemaVersion: ViewSchemaVersion, GeneratedAt: now, PrefixLen: prefixLen,
		Disclaimer: ViewDisclaimer, Boundary: quarantineBoundaryNotice()}
	byKey := map[string]*Group{}
	for _, in := range infos {
		prefix := ""
		if prefixLen > 0 && len(in.ID) >= prefixLen {
			prefix = in.ID[:prefixLen]
		}
		key := in.Agent + "|" + in.Project + "|" + prefix
		g := byKey[key]
		if g == nil {
			g = &Group{Key: key, Agent: in.Agent, Project: in.Project, IDPrefix: prefix}
			byKey[key] = g
		}
		g.SessionCount++
		g.FileCount += in.FileCount
		g.TotalBytes += in.TotalBytes
		g.SessionIDs = append(g.SessionIDs, in.ID)
		age := now.Sub(in.LastUsed)
		switch {
		case age <= 7*24*time.Hour:
			g.Ages.Within7d++
			g.Ages.Bytes7d += in.TotalBytes
		case age <= 30*24*time.Hour:
			g.Ages.D7To30++
			g.Ages.Bytes7_30 += in.TotalBytes
		default:
			g.Ages.Over30d++
			g.Ages.BytesOver += in.TotalBytes
		}
		if g.Newest.IsZero() || in.LastUsed.After(g.Newest) {
			g.Newest = in.LastUsed
		}
		if g.Oldest.IsZero() || in.LastUsed.Before(g.Oldest) {
			g.Oldest = in.LastUsed
		}
	}
	for _, g := range byKey {
		sort.Strings(g.SessionIDs)
		v.Groups = append(v.Groups, *g)
	}
	sort.Slice(v.Groups, func(i, j int) bool { return v.Groups[i].TotalBytes > v.Groups[j].TotalBytes })
	return v
}

// SelectForQuarantine 把用户选中的组展开为会话列表，交给 quarantine.BuildPlan。
// 它不跳过任何确认：返回的会话进入同一份结构化清单，用户在清单里逐个确认。
func SelectForQuarantine(v View, groupKeys []string, infos []Info) ([]Info, error) {
	want := map[string]bool{}
	for _, k := range groupKeys {
		want[k] = true
	}
	ids := map[string]bool{}
	found := 0
	for _, g := range v.Groups {
		if want[g.Key] {
			found++
			for _, id := range g.SessionIDs {
				ids[id] = true
			}
		}
	}
	if found != len(want) {
		return nil, fmt.Errorf("有 %d 个分组不在当前视图中，请刷新后重试", len(want)-found)
	}
	var out []Info
	for _, in := range infos {
		if ids[in.Agent+"|"+in.ID] || ids[in.ID] {
			out = append(out, in)
		}
	}
	return out, nil
}

// WriteJSON 输出带 schemaVersion 的 JSON。
func (v View) WriteJSON(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// WriteTable 输出终端表格。
func (v View) WriteTable(w io.Writer) error {
	fmt.Fprintln(w, v.Boundary)
	fmt.Fprintln(w, v.Disclaimer)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "Agent\t项目\t前缀\t会话\t文件\t大小\t≤7天\t7-30天\t>30天")
	for _, g := range v.Groups {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%d\t%s\t%d\t%d\t%d\n", g.Agent, g.Project, g.IDPrefix,
			g.SessionCount, g.FileCount, human(g.TotalBytes), g.Ages.Within7d, g.Ages.D7To30, g.Ages.Over30d)
	}
	return tw.Flush()
}

func human(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%dB", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f%c", float64(b)/float64(div), "KMGTPE"[exp])
}

func quarantineBoundaryNotice() string {
	return "会话数据只在本机内移动和保存，不会上传或离开本机，除非你显式导出。"
}
