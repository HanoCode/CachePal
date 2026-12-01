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
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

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
}

// Discover 返回 home 下 Claude Code 与 Codex 的全部会话，按 LastUsed 倒序。
// 单个会话解析失败只跳过该会话。
func Discover(home string) []Info {
	var out []Info
	out = append(out, discoverClaude(home)...)
	out = append(out, discoverCodex(home)...)
	sort.Slice(out, func(i, j int) bool { return out[i].LastUsed.After(out[j].LastUsed) })
	return out
}

var uuidRe = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

func discoverClaude(home string) []Info {
	root := filepath.Join(home, ".claude")
	transcripts, _ := filepath.Glob(filepath.Join(root, "projects", "*", "*.jsonl"))
	var out []Info
	for _, t := range transcripts {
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
		out = append(out, finish(s, t))
	}
	return out
}

func discoverCodex(home string) []Info {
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
		id := uuidRe.FindString(filepath.Base(p))
		if id == "" {
			return nil
		}
		s := quarantine.Session{ID: id, Agent: "codex", IndexRefs: refs}
		s.Artifacts = []quarantine.Artifact{{Path: p, Role: "transcript"}}
		stats := scanTranscript(p)
		s.MessageCount, s.AttachmentRefs, s.Project = stats.messages, stats.attachments, stats.cwd
		out = append(out, finish(s, p))
		return nil
	})
	return out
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
}

// scanTranscript 逐行统计消息条数与附件引用数，只解析最外层 type 与 cwd，
// 不把内容读入内存。附件引用按内容块中 image / document 类型计数（启发式，
// 仅用于清单展示，不参与任何删除判定）。
func scanTranscript(path string) transcriptStats {
	var st transcriptStats
	f, err := os.Open(path)
	if err != nil {
		return st
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		line := sc.Bytes()
		var head struct {
			Type    string `json:"type"`
			Cwd     string `json:"cwd"`
			Payload struct {
				Type string `json:"type"`
				Role string `json:"role"`
				Cwd  string `json:"cwd"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &head) != nil {
			continue
		}
		switch {
		case head.Type == "user" || head.Type == "assistant":
			st.messages++
		case head.Type == "response_item" && head.Payload.Type == "message":
			st.messages++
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
	}
	return st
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
