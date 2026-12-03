// Package sessions 发现本机 AI 会话，并把每个会话拥有的文件组织成
// quarantine.Session，供隔离区与聚合视图使用。
//
// 只读：本包从不修改、移动或删除会话文件。
//
// 「删除一个会话」只覆盖该会话独占的数据（见 quarantine.Artifact 的 Role）：
// 对话记录、同名附属目录、session-env、file-history、todos。跨会话共享的
// 存储（Codex 的 state_*.sqlite / session_index.jsonl、全局 embeddings 库、
// 用户原始附件）不移动，只记入 IndexRefs 并在清单中标明。
package sessions

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/HanoCode/CachePal/internal/core/aicost"
	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/quarantine"
)

// Info 是发现阶段的会话描述，在 quarantine.Session 之上补充聚合需要的时间与大小。
type Info struct {
	quarantine.Session
	TotalBytes int64     `json:"totalBytes"`
	FileCount  int       `json:"fileCount"`
	ModTime    time.Time `json:"modTime"`
	// AccessTime 是对话记录文件的 atime；卷以 noatime 挂载时可能早于 ModTime，
	// LastUsed 取两者较晚者。
	AccessTime time.Time `json:"accessTime"`
	LastUsed   time.Time `json:"lastUsed"`
	// Tokens 是该会话转录里可读到的 token 用量；读不到时为 0。
	// 价格不在这里折算——单价属于用户设置，由服务层按模型价目表计算。
	Tokens aicost.Tokens `json:"tokens"`
	// TokensByModel 是按模型拆分的用量，键为转录里记录的模型 id。
	TokensByModel map[string]aicost.Tokens `json:"tokensByModel,omitempty"`
	// TokensByDay 是按本地日期拆分的用量，供时间窗与预算展示。
	TokensByDay map[string]aicost.Tokens `json:"tokensByDay,omitempty"`
	// TokensByModelDay 是「模型 → 日期 → 用量」，供按时间窗拆分到模型。
	TokensByModelDay map[string]map[string]aicost.Tokens `json:"tokensByModelDay,omitempty"`
}

// Discover 返回 home 下全部 CLI 会话，按 LastUsed 倒序。
// 单个会话解析失败只跳过该会话。
//
// 文件型 agent（Claude Code / Codex / WorkBuddy / Qoder / WorkBuddy AI /
// CodeBuddy）按会话文件发现；共享数据库型（ZCode / OpenCode）与压缩型（DSH）
// 的会话不是独占文件，不能进入按文件移动的隔离区，故不在此发现。
func Discover(home string) []Info {
	return DiscoverCtx(context.Background(), home)
}

// DiscoverCtx 是 Discover 的 context 版本：ctx 取消后立即停止发现后续
// 会话（已解析的结果保留），供服务层在取消时中断长扫描。
func DiscoverCtx(ctx context.Context, home string) []Info {
	var out []Info
	out = append(out, discoverClaudeCtx(ctx, home)...)
	out = append(out, discoverCodexCtx(ctx, home)...)
	for _, a := range []struct{ agent, env, dir string }{
		{"workbuddy", "WORKBUDDY_CONFIG_DIR", ".workbuddy"},
		{"qoder", "QODER_CONFIG_DIR", ".qoder"},
		{"workbuddy-ai", "", ".workbuddy-ai"},
		{"codebuddy", "CODEBUDDY_CONFIG_DIR", ".codebuddy"},
	} {
		if ctx.Err() != nil {
			break
		}
		out = append(out, discoverCLICtx(ctx, configHome(home, a.env, a.dir), a.agent)...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastUsed.After(out[j].LastUsed) })
	return out
}

// configHome 遵循各 CLI 的配置目录环境变量，相对路径按 home 解析。
// 注入非真实 home（测试 / 多用户目录）时忽略环境变量，避免扫到宿主目录。
func configHome(home, env, dir string) string {
	realHome, _ := os.UserHomeDir()
	if home == realHome && env != "" {
		if v := strings.TrimSpace(os.Getenv(env)); v != "" {
			if filepath.IsAbs(v) {
				return v
			}
			return filepath.Join(home, v)
		}
	}
	return filepath.Join(home, dir)
}

var uuidRe = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

func discoverClaude(home string) []Info { return discoverClaudeCtx(context.Background(), home) }

func discoverClaudeCtx(ctx context.Context, home string) []Info {
	root := filepath.Join(home, ".claude")
	transcripts, _ := filepath.Glob(filepath.Join(root, "projects", "*", "*.jsonl"))
	var out []Info
	for _, t := range transcripts {
		if ctx.Err() != nil {
			return out
		}
		id := strings.TrimSuffix(filepath.Base(t), ".jsonl")
		if !uuidRe.MatchString(id) {
			continue
		}
		s := quarantine.Session{ID: id, Agent: "claude", Project: filepath.Base(filepath.Dir(t))}
		s.Artifacts = append(s.Artifacts, quarantine.Artifact{Path: t, Role: "transcript"})
		for _, side := range []string{
			filepath.Join(filepath.Dir(t), id), // 子代理记录、custom-title 等
			filepath.Join(root, "session-env", id),
			filepath.Join(root, "file-history", id),
		} {
			if _, err := os.Lstat(side); err == nil {
				s.Artifacts = append(s.Artifacts, quarantine.Artifact{Path: side, Role: "sidecar"})
			}
		}
		todos, _ := filepath.Glob(filepath.Join(root, "todos", id+"-*.json"))
		for _, td := range todos {
			s.Artifacts = append(s.Artifacts, quarantine.Artifact{Path: td, Role: "sidecar"})
		}
		stats := scanTranscript(t)
		s.MessageCount, s.AttachmentRefs = stats.messages, stats.attachments
		if stats.cwd != "" {
			s.Project = stats.cwd
		}
		in := finish(s, t)
		in.Tokens, in.TokensByModel, in.TokensByDay = stats.tokens, stats.tokensByModel, stats.tokensByDay
		in.TokensByModelDay = stats.tokensByModelDay
		out = append(out, in)
	}
	return out
}

func discoverCodex(home string) []Info { return discoverCodexCtx(context.Background(), home) }

func discoverCodexCtx(ctx context.Context, home string) []Info {
	root := filepath.Join(home, ".codex")
	var out []Info
	refs := existing(filepath.Join(root, "session_index.jsonl"))
	if dbs, _ := filepath.Glob(filepath.Join(root, "state_*.sqlite")); len(dbs) > 0 {
		refs = append(refs, dbs...)
	}
	_ = filepath.WalkDir(filepath.Join(root, "sessions"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".jsonl") {
			return nil
		}
		if ctx.Err() != nil {
			return filepath.SkipAll
		}
		id := uuidRe.FindString(filepath.Base(p))
		if id == "" {
			return nil
		}
		s := quarantine.Session{ID: id, Agent: "codex", IndexRefs: refs}
		s.Artifacts = []quarantine.Artifact{{Path: p, Role: "transcript"}}
		stats := scanTranscript(p)
		s.MessageCount, s.AttachmentRefs, s.Project = stats.messages, stats.attachments, stats.cwd
		in := finish(s, p)
		in.Tokens, in.TokensByModel, in.TokensByDay = stats.tokens, stats.tokensByModel, stats.tokensByDay
		in.TokensByModelDay = stats.tokensByModelDay
		out = append(out, in)
		return nil
	})
	return out
}

// discoverCLI 发现 WorkBuddy / Qoder / WorkBuddy AI / CodeBuddy 这类
// 「配置目录/projects/<项目>/<会话 id>.jsonl」布局的会话。
//
// 子代理记录位于同名 <id>/ 目录下，归入父会话作为 sidecar，不再单独计数；
// file-history/<id> 与 <id>.meta.json 同样按 id 归属。只读头部取标题与项目，
// 消息数不做全文扫描（这几个 agent 的会话目录可达数十 GB）。
func discoverCLI(base, agent string) []Info { return discoverCLICtx(context.Background(), base, agent) }

func discoverCLICtx(ctx context.Context, base, agent string) []Info {
	root := filepath.Join(base, "projects")
	byID := map[string]quarantine.Session{}
	var order []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".jsonl") {
			return nil
		}
		if ctx.Err() != nil {
			return filepath.SkipAll
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		parts := strings.Split(rel, string(filepath.Separator))
		if len(parts) != 2 {
			return nil // 子代理 / 工作流文件由父会话的 sidecar 覆盖
		}
		id := strings.TrimSuffix(parts[1], ".jsonl")
		if !uuidRe.MatchString(id) {
			return nil
		}
		if _, ok := byID[id]; ok {
			return nil
		}
		// 消息数未统计：-1 是显示层约定；不做全文扫描，避免数十 GB 首屏卡顿。
		s := quarantine.Session{ID: id, Agent: agent, Project: parts[0], MessageCount: -1}
		s.Artifacts = append(s.Artifacts, quarantine.Artifact{Path: p, Role: "transcript"})
		for _, side := range []string{
			filepath.Join(filepath.Dir(p), id),              // tool-results / subagents
			filepath.Join(filepath.Dir(p), id+".meta.json"), // WorkBuddy cwd
			filepath.Join(base, "file-history", id),         // 文件编辑历史
		} {
			if _, err := os.Lstat(side); err == nil {
				s.Artifacts = append(s.Artifacts, quarantine.Artifact{Path: side, Role: "sidecar"})
			}
		}
		s.Title, s.Project = peekCLIHead(p, s.Project)
		byID[id] = s
		order = append(order, id)
		return nil
	})
	out := make([]Info, 0, len(order))
	for _, id := range order {
		out = append(out, finishLight(byID[id], artifactPath(byID[id])))
	}
	return out
}

// finishLight 为文件型 agent 提供首屏友好 sizes：只 stat 顶层路径，
// 不递归遍历 tool-results / subagents（确认清单阶段会精确 measure）。
func finishLight(s quarantine.Session, transcript string) Info {
	in := Info{Session: s}
	for _, a := range s.Artifacts {
		if fi, err := os.Lstat(a.Path); err == nil {
			if fi.Mode().IsRegular() {
				in.TotalBytes += fi.Size()
				in.FileCount++
			}
		}
	}
	if fi, err := os.Lstat(transcript); err == nil {
		in.ModTime = fi.ModTime()
		in.AccessTime = accessTimeFromInfo(fi)
	}
	in.LastUsed = in.ModTime
	if in.AccessTime.After(in.LastUsed) {
		in.LastUsed = in.AccessTime
	}
	in.Session.LastActive = in.LastUsed
	return in
}

func artifactPath(s quarantine.Session) string {
	for _, a := range s.Artifacts {
		if a.Role == "transcript" {
			return a.Path
		}
	}
	return ""
}

// peekCLIHead 只读会话记录头部，提取标题与 cwd；命中即停，不做全文解析。
func peekCLIHead(path, fallbackProject string) (title, project string) {
	project = fallbackProject
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	buf := make([]byte, 16<<10)
	n, _ := f.Read(buf)
	head := buf[:n]
	for _, re := range []struct {
		pattern *regexp.Regexp
		set     func(string)
	}{
		{regexp.MustCompile(`"customTitle":"([^"]{1,120})"`), func(v string) { title = v }},
		{regexp.MustCompile(`"aiTitle":"([^"]{1,120})"`), func(v string) {
			if title == "" {
				title = v
			}
		}},
		{regexp.MustCompile(`"title":"([^"]{1,120})"`), func(v string) {
			if title == "" {
				title = v
			}
		}},
		{regexp.MustCompile(`"cwd":"([^"]+)"`), func(v string) { project = v }},
		{regexp.MustCompile(`"directories":\["([^"]+)"`), func(v string) {
			if project == fallbackProject {
				project = v
			}
		}},
	} {
		if m := re.pattern.FindSubmatch(head); len(m) == 2 {
			re.set(string(m[1]))
		}
	}
	return
}

func finish(s quarantine.Session, transcript string) Info {
	in := Info{Session: s}
	for _, a := range s.Artifacts {
		_ = filepath.WalkDir(a.Path, func(_ string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if fi, err := d.Info(); err == nil && fi.Mode().IsRegular() {
				in.TotalBytes += fi.Size()
				in.FileCount++
			}
			return nil
		})
	}
	if fi, err := os.Lstat(transcript); err == nil {
		in.ModTime = fi.ModTime()
		in.AccessTime = accessTimeFromInfo(fi)
	}
	in.LastUsed = in.ModTime
	if in.AccessTime.After(in.LastUsed) {
		in.LastUsed = in.AccessTime
	}
	in.Session.LastActive = in.LastUsed
	return in
}

type transcriptStats struct {
	messages    int
	attachments int
	cwd         string
	// tokens 是本文件可读到的 token 用量合计；tokensByModel 按模型拆分。
	// 读不到 usage 的转录保持零值，不伪造。
	tokens        aicost.Tokens
	tokensByModel map[string]aicost.Tokens
	// tokensByDay 按本地日期（YYYY-MM-DD）分桶，供「预算/时间窗」展示。
	// 行里没有可解析时间戳时归入空键，只计入全量，不猜测日期。
	tokensByDay map[string]aicost.Tokens
	// tokensByModelDay 是「模型 → 日期 → 用量」，用于按时间窗拆分到模型。
	tokensByModelDay map[string]map[string]aicost.Tokens
}

var transcriptCache = struct {
	sync.Mutex
	entries map[string]struct {
		id    identity.FileIdentity
		stats transcriptStats
	}
}{entries: map[string]struct {
	id    identity.FileIdentity
	stats transcriptStats
}{}}

// scanTranscript 逐行统计消息条数与附件引用数，并读取可用的 token 用量。
//
// 只解析最外层 type / cwd / usage，不把消息内容读入内存。附件引用按内容块中
// image / document 类型计数（启发式，仅用于清单展示，不参与任何删除判定）。
//
// token 用量读取遵循两条硬规则：
//   - Claude Code 的 assistant 行可能因流式写入重复出现同一条 message.id，
//     以最后一次出现的 usage 为准，不重复累加；
//   - Codex 的 token_count 是累计值（total_token_usage），每个模型只取该文件
//     里最大的累计值，不把中间快照相加。
//
// 读不到 usage 的转录保持零值；本函数绝不猜测或补齐。
func scanTranscript(path string) transcriptStats {
	var st transcriptStats
	f, err := os.Open(path)
	if err != nil {
		return st
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return st
	}
	id := identity.FromInfo(info)
	transcriptCache.Lock()
	cached, found := transcriptCache.entries[path]
	transcriptCache.Unlock()
	if found && cached.id == id {
		return cached.stats
	}
	// 去重与累计只在本次扫描内存在，不进入缓存，避免长期占用内存。
	claudeUsage := map[string]claudeUsageEntry{}
	codexPrev := map[string]aicost.Tokens{}
	codexModel := "codex"
	lineNo := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		line := sc.Bytes()
		lineNo++
		var head struct {
			Type      string `json:"type"`
			Cwd       string `json:"cwd"`
			Timestamp string `json:"timestamp"`
			Payload   struct {
				Type      string `json:"type"`
				Role      string `json:"role"`
				Cwd       string `json:"cwd"`
				Model     string `json:"model"`
				ModelName string `json:"model_name"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &head) != nil {
			continue
		}
		day := dayOf(head.Timestamp)
		switch {
		case head.Type == "user" || head.Type == "assistant":
			st.messages++
		case head.Type == "response_item" && head.Payload.Type == "message":
			st.messages++
		case head.Type == "turn_context" || head.Type == "session_meta":
			if m := firstNonEmpty(head.Payload.Model, head.Payload.ModelName); m != "" {
				codexModel = m
			}
		}
		if st.cwd == "" {
			if head.Cwd != "" {
				st.cwd = head.Cwd
			} else if head.Payload.Cwd != "" {
				st.cwd = head.Payload.Cwd
			}
		}
		st.attachments += bytes.Count(line, []byte(`"type":"image"`)) + bytes.Count(line, []byte(`"type":"document"`)) +
			bytes.Count(line, []byte(`"type":"input_image"`))

		// Claude Code：assistant 行的 message.usage。同一 message.id 只保留
		// 最后一次（流式写入会重复），没有 id 的行用行号兜底，各自计一次。
		if bytes.Contains(line, []byte(`"usage"`)) {
			var cc struct {
				Message struct {
					ID    string `json:"id"`
					Model string `json:"model"`
					Usage *struct {
						Input      int64 `json:"input_tokens"`
						Output     int64 `json:"output_tokens"`
						CacheRead  int64 `json:"cache_read_input_tokens"`
						CacheWrite int64 `json:"cache_creation_input_tokens"`
					} `json:"usage"`
				} `json:"message"`
				RequestID string `json:"requestId"`
			}
			if json.Unmarshal(line, &cc) == nil && cc.Message.Usage != nil {
				u := cc.Message.Usage
				key := firstNonEmpty(cc.Message.ID, cc.RequestID, "line-"+strconv.Itoa(lineNo))
				claudeUsage[key] = claudeUsageEntry{
					model: cc.Message.Model,
					day:   day,
					tokens: aicost.Tokens{
						Input:      u.Input,
						Output:     u.Output,
						CacheRead:  u.CacheRead,
						CacheWrite: u.CacheWrite,
					},
				}
			}
		}

		// Codex：token_count 事件携带累计用量。相邻两次累计值之差即为该事件
		// 产生的用量，按事件时间归入当天；累计值回退（压缩/新会话）时按整段计。
		if bytes.Contains(line, []byte(`"token_count"`)) {
			var cx struct {
				Payload struct {
					Type string `json:"type"`
					Info *struct {
						Total *struct {
							Input      int64 `json:"input_tokens"`
							Cached     int64 `json:"cached_input_tokens"`
							CacheWrite int64 `json:"cache_write_input_tokens"`
							Output     int64 `json:"output_tokens"`
						} `json:"total_token_usage"`
					} `json:"info"`
				} `json:"payload"`
			}
			if json.Unmarshal(line, &cx) == nil && cx.Payload.Type == "token_count" &&
				cx.Payload.Info != nil && cx.Payload.Info.Total != nil {
				t := cx.Payload.Info.Total
				// Codex 的 input_tokens 含缓存读写，扣掉避免重复计价。
				input := t.Input - t.Cached - t.CacheWrite
				if input < 0 {
					input = 0
				}
				candidate := aicost.Tokens{
					Input:      input,
					Output:     t.Output,
					CacheRead:  t.Cached,
					CacheWrite: t.CacheWrite,
				}
				prev := codexPrev[codexModel]
				delta := aicost.Tokens{
					Input:      maxInt64(0, candidate.Input-prev.Input),
					Output:     maxInt64(0, candidate.Output-prev.Output),
					CacheRead:  maxInt64(0, candidate.CacheRead-prev.CacheRead),
					CacheWrite: maxInt64(0, candidate.CacheWrite-prev.CacheWrite),
				}
				codexPrev[codexModel] = candidate
				if delta.Total() > 0 {
					addModelTokens(&st, codexModel, delta, day)
				}
			}
		}
	}
	if sc.Err() == nil {
		// 汇总 Claude 去重后的 usage。
		for _, e := range claudeUsage {
			if e.tokens.Total() == 0 {
				continue
			}
			model := e.model
			if model == "" {
				model = "unknown"
			}
			addModelTokens(&st, model, e.tokens, e.day)
		}
		after, err := f.Stat()
		if err == nil && identity.FromInfo(after) == id {
			transcriptCache.Lock()
			if len(transcriptCache.entries) >= 4096 {
				clear(transcriptCache.entries)
			}
			transcriptCache.entries[path] = struct {
				id    identity.FileIdentity
				stats transcriptStats
			}{id, st}
			transcriptCache.Unlock()
		}
	}
	return st
}

type claudeUsageEntry struct {
	model  string
	day    string
	tokens aicost.Tokens
}

// addModelTokens 把一次用量累加到按模型、按日期与总计上。day 为空时只进合计。
func addModelTokens(st *transcriptStats, model string, t aicost.Tokens, day string) {
	if st.tokensByModel == nil {
		st.tokensByModel = map[string]aicost.Tokens{}
	}
	cur := st.tokensByModel[model]
	cur.Add(t)
	st.tokensByModel[model] = cur
	if day != "" {
		if st.tokensByDay == nil {
			st.tokensByDay = map[string]aicost.Tokens{}
		}
		d := st.tokensByDay[day]
		d.Add(t)
		st.tokensByDay[day] = d
		if st.tokensByModelDay == nil {
			st.tokensByModelDay = map[string]map[string]aicost.Tokens{}
		}
		if st.tokensByModelDay[model] == nil {
			st.tokensByModelDay[model] = map[string]aicost.Tokens{}
		}
		md := st.tokensByModelDay[model][day]
		md.Add(t)
		st.tokensByModelDay[model][day] = md
	}
	st.tokens.Add(t)
}

// dayOf 把转录行的时间戳换算成本地日期；解析失败返回空串（不猜测）。
func dayOf(ts string) string {
	if len(ts) < 10 {
		return ""
	}
	if t, err := time.Parse(time.RFC3339, ts); err == nil {
		return t.Local().Format("2006-01-02")
	}
	// 兼容不带时区的 ISO 时间（YYYY-MM-DDTHH:MM:SS）。
	if t, err := time.Parse("2006-01-02T15:04:05", ts); err == nil {
		return t.Format("2006-01-02")
	}
	return ts[:10]
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func existing(paths ...string) []string {
	var out []string
	for _, p := range paths {
		if _, err := os.Lstat(p); err == nil {
			out = append(out, p)
		}
	}
	return out
}
