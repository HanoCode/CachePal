package diskanalysis

import "sync"

// SessionLimit 是内存会话表保留的扫描结果数；超出按最近使用淘汰。
const SessionLimit = 8

// Session 是扫描结果的内存会话表。前端永不持有完整结果，余量分页与
// 删除路径校验都以这里的数据为准（对齐 mangodisk 的 scan session 模式：
// UI 不提供权威数据，操作以后端快照解析）。
type Session struct {
	mu    sync.Mutex
	order []string // 最近使用在前
	items map[string]*Result
}

// NewSession 创建空会话表。
func NewSession() *Session {
	return &Session{items: map[string]*Result{}}
}

// Put 存入一次结果并按其 ScanID 索引（要求已赋值）。
func (s *Session) Put(res *Result) {
	if res == nil || res.ScanID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, found := s.items[res.ScanID]; !found {
		s.order = append([]string{res.ScanID}, s.order...)
	}
	s.items[res.ScanID] = res
	for len(s.order) > SessionLimit {
		victim := s.order[len(s.order)-1]
		s.order = s.order[:len(s.order)-1]
		delete(s.items, victim)
	}
}

// Get 取出一次结果并提升其最近使用位次。
func (s *Session) Get(scanID string) (*Result, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, found := s.items[scanID]
	if !found {
		return nil, false
	}
	for i, id := range s.order {
		if id == scanID && i > 0 {
			s.order = append([]string{scanID}, append(s.order[:i:i], s.order[i+1:]...)...)
			break
		}
	}
	return res, true
}

// Remainder 返回 scanID 结果中可见条目之后的余量分页。offset 从 0 起，
// limit <= 0 时用默认页大小；返回页内条目与余量总数。
func (s *Session) Remainder(scanID string, offset, limit int) ([]EntryInfo, int, bool) {
	res, ok := s.Get(scanID)
	if !ok {
		return nil, 0, false
	}
	if limit <= 0 || limit > VisibleEntryLimit {
		limit = RemainderPageSize
	}
	rest := res.Entries[VisibleEntryLimit:]
	if offset < 0 {
		offset = 0
	}
	if offset >= len(rest) {
		return []EntryInfo{}, len(rest), true
	}
	end := offset + limit
	if end > len(rest) {
		end = len(rest)
	}
	page := make([]EntryInfo, end-offset)
	copy(page, rest[offset:end])
	return page, len(rest), true
}
