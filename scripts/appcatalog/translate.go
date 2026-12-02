package main

// translate 是软件信息库的「英文简介 -> 简体中文」翻译器。
//
// 单独成文件是为了翻译可独立重跑：17k+ 条需要较长时间，中途中断后只需
// 再次运行即可从缓存续上。结果写入 zh-cache.json，它同时是人工校对的入口
// （改一条、重跑生成器即可生效，不需要重新请求网络）。
//
// 端点策略：
//   - 主端点：DeepL（POST /v2/translate）。质量最好且支持批量提交（一次最多
//     50 条），能大幅减少请求数；Free 版按月计费字符，需留意额度。
//   - 备用端点：LibreTranslate（POST /translate），需 API key，限免约 20 条/分钟。
//   - 最后兜底：Google 免密接口（实测约 5k 条后被限流，可用 -google=false 关闭）。
//   - 端点被限流时进入指数冷却，自动切到下一个端点。
//   - 失败的条目不写入缓存，下次运行会重试，不会浪费额度。

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var httpClient = &http.Client{Timeout: 30 * time.Second}

// rateLimitError 表示被限流，调用方应退避并切换端点。
type rateLimitError struct{ msg string }

func (e *rateLimitError) Error() string { return e.msg }

// baiduConfig 是百度翻译（标准版 v2）端点配置。
//
// 接口：GET https://fanyi-api.baidu.com/api/trans/vip/translate
// 鉴权：sign = md5(appid + q + salt + 密钥)，全小写十六进制。
// 批量：把多行文本用 \n 拼成一个 q，返回的 trans_result 按行一一对应；
// 实测单请求 100 行可正常返回，因此用它大幅减少请求次数（百度 QPS 限制很严，
// 约 1 次/秒，超出返回 54003「访问频率受限」）。
type baiduConfig struct {
	AppID string
	Key   string
	// From / To 是语言方向，默认 en -> zh。
	From string
	To   string
}

// baiduBatchSize 是百度批量翻译每批行数。实测 100 行可正常返回。
const baiduBatchSize = 100

// 常见错误码。
const (
	baiduRateLimit  = "54003" // 访问频率受限
	baiduQuota      = "54004" // 账户余额不足
	baiduAuthFailed = "52003" // 未授权用户（appid/密钥不匹配）
)

// translateBatch 批量翻译一批文本。
// 若返回行数与输入不一致，视为失败，避免译文与原文错位。
func (c baiduConfig) translateBatch(texts []string) ([]string, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	q := strings.Join(texts, "\n")
	// salt 只需每请求唯一；秒级时间戳即可，纳秒串长度过大时部分网关会误判。
	salt := strconv.FormatInt(time.Now().Unix(), 10)
	sum := md5.Sum([]byte(c.AppID + q + salt + c.Key))
	sign := hex.EncodeToString(sum[:])

	vals := url.Values{}
	vals.Set("q", q)
	vals.Set("from", c.From)
	vals.Set("to", c.To)
	vals.Set("appid", c.AppID)
	vals.Set("salt", salt)
	vals.Set("sign", sign)
	endpoint := c.endpoint() + "?" + vals.Encode()

	res, err := httpClient.Get(endpoint)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))

	var out struct {
		ErrorCode string `json:"error_code"`
		ErrorMsg  string `json:"error_msg"`
		Trans     []struct {
			Src string `json:"src"`
			Dst string `json:"dst"`
		} `json:"trans_result"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("解析失败: %w", err)
	}
	if out.ErrorCode != "" {
		if debugTranslate {
			fmt.Fprintf(os.Stderr, "  [debug] 百度错误 %s: http=%d qlen=%d lines=%d\n",
				out.ErrorCode, res.StatusCode, len(q), len(texts))
		}
		switch out.ErrorCode {
		case baiduRateLimit:
			return nil, &rateLimitError{"百度翻译频率受限: " + out.ErrorMsg}
		case baiduQuota:
			return nil, &rateLimitError{"百度翻译额度不足: " + out.ErrorMsg}
		case baiduAuthFailed:
			return nil, fmt.Errorf("百度翻译鉴权失败（appid 或密钥不正确）: %s", out.ErrorMsg)
		default:
			return nil, fmt.Errorf("百度翻译返回 %s: %s", out.ErrorCode, out.ErrorMsg)
		}
	}
	if len(out.Trans) != len(texts) {
		return nil, fmt.Errorf("百度返回行数不匹配（%d != %d）", len(out.Trans), len(texts))
	}
	result := make([]string, len(texts))
	for i, tr := range out.Trans {
		result[i] = strings.TrimSpace(tr.Dst)
	}
	return result, nil
}

// debugTranslate 打开后会打印百度错误细节，便于排查参数问题。
var debugTranslate = os.Getenv("CACHEPAL_TRANSLATE_DEBUG") != ""

// baiduEndpoint 是接口地址；单独抽出便于测试替换。
var baiduEndpoint = "https://fanyi-api.baidu.com/api/trans/vip/translate"

func (c baiduConfig) endpoint() string { return baiduEndpoint }

// deeplConfig 是 DeepL 端点配置。
type deeplConfig struct {
	URL    string
	APIKey string
	Target string
}

// deeplBatchSize 是 DeepL 单次请求允许的最大文本条数（官方上限 50）。
const deeplBatchSize = 50

// translateDeepL 批量翻译一批文本。
// DeepL 按数组顺序返回，条数不一致即视为失败，避免错位配对。
func (c deeplConfig) translateBatch(texts []string) ([]string, error) {
	body := map[string]any{
		"text":        texts,
		"target_lang": c.Target,
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, c.URL, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "DeepL-Auth-Key "+c.APIKey)
	req.Header.Set("Content-Type", "application/json")
	res, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))

	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusTooManyRequests:
		return nil, &rateLimitError{"DeepL 限流 (429)"}
	case http.StatusForbidden, http.StatusUnauthorized:
		return nil, fmt.Errorf("DeepL 鉴权失败：%s", snippet(raw))
	case http.StatusBadRequest:
		// 额度耗尽时 DeepL 返回 456（Quota Exceeded）。
		return nil, &rateLimitError{"DeepL 返回 400：" + snippet(raw)}
	}
	if res.StatusCode == 456 {
		return nil, &rateLimitError{"DeepL 额度已用尽"}
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("DeepL 返回 %d: %s", res.StatusCode, snippet(raw))
	}

	var out struct {
		Translations []struct {
			Text string `json:"text"`
		} `json:"translations"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("解析失败: %w", err)
	}
	if len(out.Translations) != len(texts) {
		return nil, fmt.Errorf("返回条数不匹配（%d != %d）", len(out.Translations), len(texts))
	}
	result := make([]string, len(texts))
	for i, tr := range out.Translations {
		result[i] = strings.TrimSpace(tr.Text)
	}
	return result, nil
}

// liteConfig 是 LibreTranslate 端点配置。
type liteConfig struct {
	URL    string
	APIKey string
	// Target 目标语言代码：官方站用 zh-Hans；自建旧版本可能只认 zh。
	Target string
}

// translateLibre 调用 LibreTranslate 的 POST /translate。
func (c liteConfig) translate(text string) (string, error) {
	reqBody := map[string]any{
		"q":      text,
		"source": "en",
		"target": c.Target,
		"format": "text",
	}
	if c.APIKey != "" {
		reqBody["api_key"] = c.APIKey
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequest(http.MethodPost, c.URL, bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	res, err := httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))

	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusTooManyRequests:
		return "", &rateLimitError{"LibreTranslate 限流 (429)"}
	case http.StatusForbidden:
		// 额度耗尽时官方站返回 400/403 并带 error 文本。
		return "", &rateLimitError{"LibreTranslate 额度或权限受限: " + snippet(body)}
	default:
		// 兼容自建实例只接受 "zh" 的情况：遇到不支持的语言代码自动降级重试。
		if strings.Contains(string(body), "not supported") && c.Target == "zh-Hans" {
			alt := c
			alt.Target = "zh"
			return alt.translate(text)
		}
		return "", fmt.Errorf("LibreTranslate 返回 %d: %s", res.StatusCode, snippet(body))
	}

	var out struct {
		TranslatedText string `json:"translatedText"`
		Error          string `json:"error"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("解析失败: %w", err)
	}
	if out.Error != "" {
		return "", fmt.Errorf("LibreTranslate: %s", out.Error)
	}
	zh := strings.TrimSpace(out.TranslatedText)
	if zh == "" {
		return "", fmt.Errorf("译文为空")
	}
	return zh, nil
}

// translateGoogle 走 Google 免密端点（备用）。
func translateGoogle(text string) (string, error) {
	u := "https://translate.googleapis.com/translate_a/single?client=gtx&sl=en&tl=zh-CN&dt=t&q=" + url.QueryEscape(text)
	res, err := httpClient.Get(u)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusTooManyRequests {
		return "", &rateLimitError{"Google 限流 (429)"}
	}
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Google 返回 %s", res.Status)
	}
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	txt := strings.TrimSpace(string(body))
	// 限流时返回的是 HTML 验证页，而不是 JSON。
	if strings.HasPrefix(txt, "<") {
		return "", &rateLimitError{"Google 返回验证页（限流）"}
	}
	var payload []json.RawMessage
	if err := json.Unmarshal([]byte(txt), &payload); err != nil {
		return "", fmt.Errorf("解析失败: %w", err)
	}
	if len(payload) == 0 {
		return "", fmt.Errorf("结果为空")
	}
	var segments [][]json.RawMessage
	if err := json.Unmarshal(payload[0], &segments); err != nil {
		return "", err
	}
	var b strings.Builder
	for _, seg := range segments {
		if len(seg) == 0 {
			continue
		}
		var piece string
		if json.Unmarshal(seg[0], &piece) == nil {
			b.WriteString(piece)
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "", fmt.Errorf("结果为空")
	}
	return out, nil
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// translator 组合批量端点（DeepL）与逐条端点（LibreTranslate / Google）。
//
// 批量端点优先：DeepL 一次可提交 50 条，请求数与配额消耗都更低；
// 批量失败时退回逐条端点，保证长任务能尽量跑完。
type translator struct {
	// batch 是批量端点（按顺序尝试）：DeepL / 百度，效率最高。
	batch      []func([]string) ([]string, error)
	batchNames []string
	// single 是逐条端点（批量端点全部失败时兜底）。
	single      []func(string) (string, error)
	singleNames []string
	mu          sync.Mutex
	// batchCooling / singleCooling 记录被限流端点的解禁时间。
	batchCooling  []time.Time
	singleCooling []time.Time
	preferred     int
}

func newTranslator(opts translateOpts) *translator {
	t := &translator{}
	if opts.DeepL.URL != "" && opts.DeepL.APIKey != "" {
		cfg := opts.DeepL
		t.batch = append(t.batch, cfg.translateBatch)
		t.batchNames = append(t.batchNames, "DeepL")
	}
	if opts.Baidu.AppID != "" && opts.Baidu.Key != "" {
		cfg := opts.Baidu
		if cfg.From == "" {
			cfg.From = "en"
		}
		if cfg.To == "" {
			cfg.To = "zh"
		}
		// 多套一层取值，避免闭包捕获到后续修改的副本。
		t.batch = append(t.batch, func(texts []string) ([]string, error) {
			return cfg.translateBatch(texts)
		})
		t.batchNames = append(t.batchNames, "百度")
	}
	if opts.Libre.URL != "" {
		t.single = append(t.single, opts.Libre.translate)
		t.singleNames = append(t.singleNames, "LibreTranslate")
	}
	if opts.UseGoogle {
		t.single = append(t.single, translateGoogle)
		t.singleNames = append(t.singleNames, "Google")
	}
	t.batchCooling = make([]time.Time, len(t.batch))
	t.singleCooling = make([]time.Time, len(t.single))
	return t
}

// Names 返回实际启用的端点名（用于日志）。
func (t *translator) Names() []string {
	out := append([]string{}, t.batchNames...)
	return append(out, t.singleNames...)
}

// TranslateBatch 翻译一批文本；返回与输入等长的结果，失败返回 error。
//
// 策略：批量端点最多尝试 len(batch) 轮；被限流的端点短暂冷却并顺延到下一次调用，
// 不在单次调用里长时间等待——否则长任务会卡死在等待上（实测过）。
// 全部批量端点都不可用时退回逐条端点。
func (t *translator) TranslateBatch(texts []string) ([]string, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	if len(t.batch) == 0 {
		return t.translateIndividually(texts)
	}

	var lastErr error
	tried := 0
	for tried < len(t.batch) {
		idx := -1
		t.mu.Lock()
		for i := range t.batch {
			if !time.Now().Before(t.batchCooling[i]) {
				idx = i
				break
			}
		}
		t.mu.Unlock()
		if idx < 0 {
			break // 全部冷却中，交给逐条端点
		}
		tried++

		out, err := t.batch[idx](texts)
		if err == nil {
			return out, nil
		}
		lastErr = err
		if _, ok := err.(*rateLimitError); ok {
			// 冷却后顺延：本批先走逐条端点，下一批再试该批量端点。
			t.mu.Lock()
			t.batchCooling[idx] = time.Now().Add(batchCoolDown)
			t.mu.Unlock()
			fmt.Fprintf(os.Stderr, "  %s 暂不可用（%v），本批改用备用端点\n", t.batchNames[idx], err)
			continue
		}
		// 非限流错误：可能是个别文本的问题，拆成单条重试。
		if len(texts) > 1 {
			return t.translateIndividually(texts)
		}
		return nil, err
	}
	if out, err := t.translateIndividually(texts); err == nil {
		return out, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("所有翻译端点均在冷却中")
	}
	return nil, lastErr
}

// batchCoolDown 是批量端点被限流后的冷却时长。
const batchCoolDown = 15 * time.Second

// translateIndividually 逐条走单条端点。
func (t *translator) translateIndividually(texts []string) ([]string, error) {
	out := make([]string, len(texts))
	var lastErr error
	for i, text := range texts {
		zh, err := t.translateOne(text)
		if err != nil {
			lastErr = err
			continue
		}
		out[i] = zh
	}
	if lastErr != nil && countEmpty(out) == len(out) {
		return nil, lastErr
	}
	return out, nil
}

// translateOne 依次尝试单条端点；被限流的端点进入冷却。
func (t *translator) translateOne(text string) (string, error) {
	var lastErr error
	for attempt := 0; attempt < len(t.single)*2; attempt++ {
		if len(t.single) == 0 {
			break
		}
		idx := (t.preferred + attempt) % len(t.single)
		t.mu.Lock()
		cooling := time.Now().Before(t.singleCooling[idx])
		t.mu.Unlock()
		if cooling {
			continue
		}
		zh, err := t.single[idx](text)
		if err == nil {
			t.mu.Lock()
			t.preferred = idx
			t.mu.Unlock()
			return zh, nil
		}
		lastErr = err
		if _, ok := err.(*rateLimitError); ok {
			t.mu.Lock()
			wait := 90 * time.Second
			if t.singleCooling[idx].After(time.Now()) {
				wait = 15 * time.Minute
			}
			t.singleCooling[idx] = time.Now().Add(wait)
			t.mu.Unlock()
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("所有翻译端点均在冷却中")
	}
	return "", lastErr
}

func countEmpty(ss []string) int {
	n := 0
	for _, s := range ss {
		if s == "" {
			n++
		}
	}
	return n
}

// loadZHCache 读取「英文原文 -> 中文」缓存。
func loadZHCache(path string) map[string]string {
	cache := map[string]string{}
	if path == "" {
		return cache
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return cache
	}
	_ = json.Unmarshal(b, &cache)
	return cache
}

// saveZHCache 原子写入缓存（先临时文件再改名）。
func saveZHCache(path string, cache map[string]string) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(cache, "", "\t")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// translateAll 把待翻译条目译成中文并写入缓存，返回缓存表与失败数。
// 已缓存的条目不会重复请求；每批落盘一次，中断不丢进度。
func translateAll(texts []string, cachePath string, opts translateOpts) (map[string]string, int) {
	cache := loadZHCache(cachePath)

	var queue []string
	seen := map[string]bool{}
	for _, t := range texts {
		t = strings.TrimSpace(t)
		if t == "" || cache[t] != "" || seen[t] {
			continue
		}
		seen[t] = true
		queue = append(queue, t)
	}
	sort.Strings(queue)

	total := len(queue)
	if total == 0 {
		fmt.Fprintf(os.Stderr, "翻译：全部命中缓存（%d 条）\n", len(cache))
		return cache, 0
	}

	tr := newTranslator(opts)
	names := tr.Names()
	if len(names) == 0 {
		fmt.Fprintf(os.Stderr, "翻译：没有可用的端点（未配置 DeepL key 且关闭了备用端点）\n")
		return cache, total
	}

	// 批量大小：有 DeepL 时按 50 条一批，否则逐条。
	batchSize := opts.BatchSize
	if batchSize < 1 {
		batchSize = 1
	}
	fmt.Fprintf(os.Stderr, "翻译：待翻译 %d 条（缓存 %d 条），端点 %v，批大小 %d\n",
		total, len(cache), names, batchSize)

	var done, failed int64
	var mu sync.Mutex
	start := time.Now()
	stopProgress := make(chan struct{})

	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stopProgress:
				return
			case <-ticker.C:
				d := atomic.LoadInt64(&done)
				f := atomic.LoadInt64(&failed)
				rate := float64(d) / time.Since(start).Seconds()
				eta := "未知"
				if rate > 0.01 {
					secs := (float64(total) - float64(d)) / rate
					eta = (time.Duration(secs) * time.Second).Round(time.Second).String()
				}
				fmt.Fprintf(os.Stderr, "  进度 %d/%d（失败 %d，%.1f 条/秒，剩余约 %s）\n", d, total, f, rate, eta)
			}
		}
	}()

	// 分批顺序处理：便于在额度耗尽时立即停止，不浪费配额。
	for i := 0; i < total; i += batchSize {
		// 批间限速：百度等端点对请求频率敏感，留出间隔比事后重试更省事。
		if i > 0 && opts.BatchInterval > 0 {
			time.Sleep(opts.BatchInterval)
		}
		end := i + batchSize
		if end > total {
			end = total
		}
		batch := queue[i:end]
		results, err := tr.TranslateBatch(batch)

		mu.Lock()
		for j, text := range batch {
			if results != nil && j < len(results) && results[j] != "" {
				cache[text] = results[j]
				atomic.AddInt64(&done, 1)
			} else {
				atomic.AddInt64(&failed, 1)
			}
		}
		mu.Unlock()

		// 每批都落盘：长任务中断时已完成的不会丢。
		snapshot := make(map[string]string, len(cache))
		mu.Lock()
		for k, v := range cache {
			snapshot[k] = v
		}
		mu.Unlock()
		_ = saveZHCache(cachePath, snapshot)

		if err != nil {
			// 端点整体不可用（额度耗尽/鉴权失败）时停止，不再空转。
			fmt.Fprintf(os.Stderr, "\n翻译中止：%v\n", err)
			break
		}
	}
	close(stopProgress)

	if err := saveZHCache(cachePath, cache); err != nil {
		fmt.Fprintf(os.Stderr, "写入中文缓存失败: %v\n", err)
	}
	f := int(atomic.LoadInt64(&failed))
	if f > 0 {
		fmt.Fprintf(os.Stderr, "翻译：%d 条未完成（未写入缓存，重跑会重试）\n", f)
	}
	return cache, f
}

// translateOpts 汇总翻译相关参数。
type translateOpts struct {
	Baidu baiduConfig
	// BatchInterval 是两批之间的间隔，用于避开端点频率限制。
	BatchInterval time.Duration
	DeepL         deeplConfig
	Libre         liteConfig
	UseGoogle     bool
	BatchSize     int
}
