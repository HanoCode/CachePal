package mcp

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"
)

// planTTL 是 plan token 的有效期。够 agent 完成一次「计划 → 汇报 → 执行」，
// 又短到不会让昨天的判断在磁盘变化后仍被当成事实。
const planTTL = 15 * time.Minute

// sizeDriftTolerance 允许的计划/现状偏差。缓存天然在波动，1MB + 10% 之内
// 视为同一状态；超过则认定计划已过期，要求重新 plan。
const sizeDriftTolerance = 1 << 20

// planRecord 是一次 plan 的结果快照：只记录规则 id 与当时的体量，
// 用于在执行前做状态一致性校验。
type planRecord struct {
	items   map[string]planItem
	created time.Time
	expires time.Time
}

// stale 返回与计划时不一致的规则 id。判定只看「变大」：变小说明缓存被
// 系统自己回收了，按计划删剩余部分仍然安全；变大说明内容换了，需要重新计划。
func (r planRecord) stale(current map[string]int64) []string {
	var out []string
	for id, planned := range r.items {
		now, ok := current[id]
		if !ok {
			// 计划里的项在当前扫描中消失了：不是危险，但也不再是可执行计划。
			out = append(out, id)
			continue
		}
		if now > planned.SizeBytes+planned.SizeBytes/10+sizeDriftTolerance {
			out = append(out, id)
		}
	}
	return out
}

// allows reports whether the token authorizes this exact rule/path pair.
func (r planRecord) allows(ruleID, path string) bool {
	item, ok := r.items[ruleID]
	if !ok {
		return false
	}
	for _, p := range item.Paths {
		if p == path {
			return true
		}
	}
	return false
}

// planStore 保存本会话签发过的 token。进程退出即清空：token 不是持久凭证，
// 只是「这个 agent 确实先做过计划」的证明。
type planStore struct {
	mu sync.Mutex
	m  map[string]planRecord
}

func newPlanStore() *planStore {
	return &planStore{m: map[string]planRecord{}}
}

// issue 为一次计划签发 token，并顺带清理过期记录。
func (p *planStore) issue(items []planItem) (string, time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	for k, v := range p.m {
		if now.After(v.expires) {
			delete(p.m, k)
		}
	}
	rec := planRecord{items: make(map[string]planItem, len(items)), created: now, expires: now.Add(planTTL)}
	for _, it := range items {
		rec.items[it.RuleID] = it
	}
	token := newToken()
	p.m[token] = rec
	return token, planTTL
}

// lookup 取回未过期的计划。
func (p *planStore) lookup(token string) (planRecord, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	rec, ok := p.m[token]
	if !ok {
		return planRecord{}, false
	}
	if time.Now().After(rec.expires) {
		delete(p.m, token)
		return planRecord{}, false
	}
	return rec, true
}

// consume removes a token after a successful real execution. Dry-run leaves
// the token valid so the agent can correct arguments without re-planning.
func (p *planStore) consume(token string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.m, token)
}

func newToken() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand 失败在实践中不存在；退化成时间戳仍能保证唯一性。
		return fmt.Sprintf("plan_%d", time.Now().UnixNano())
	}
	return "plan_" + hex.EncodeToString(b[:])
}
