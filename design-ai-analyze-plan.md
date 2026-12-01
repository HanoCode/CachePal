# AI 分析功能设计方案

## 目标

让用户可以：
1. **在设置中配置 API Key**（OpenAI 兼容端点，如 OpenAI、Anthropic、Ollama 等）
2. **或直接调用本地已经安装的模型代理**（如已配置的 Ollama、本地代理）
3. **流式输出** AI 分析结果，提升响应速度感
4. **结果分析后重新建议**，在保持“AI只解释、不决策”约束的前提下

## 设计约束（继承自已有设计）

- **AI只解释、不决策**：AI 输出四要素（what/purpose/risk/keepImpact），不得包含“建议清理”“应该删除”等执行建议
- **元数据-only**：发送给 AI 仅是 `Meta` 结构体，不包含文件内容、路径片段或任何可执行信息
- **硬闸门**：`FourPart.Validate()` 检查 AI 输出是否包含执行建议措辞，命中则丢弃回退规则文案
- **结构化 prompt**：所有 AI 调用使用统一的 prompt 模板，包含四要素定义和风险模型约束

## 方案架构

### 1. 后端 Go 层改造

#### 1.1 设置结构体增强

**文件**: `internal/services/settings.go`

```go
// 在 Settings 结构体中添加
AIProvider       string `json:"aiProvider"`       // ollama | openai | anthropic | together | auto
AIEndpoint       string `json:"aiEndpoint"`       // API 端点 URL（如 https://api.openai.com/v1 或 http://127.0.0.1:11434）
AIModel          string `json:"aiModel"`          // 模型名称
AITemperature    float64 `json:"aiTemperature"`    // 采样温度，默认 0.7
AIApiKey         string `json:"aiApiKey"`         // 用户提供的 API Key（敏感字段，前端通过 bindings 注入）
AIMaxTokens      int     `json:"aiMaxTokens"`      // 最大输出token数
AITimeoutMs      int     `json:"aiTimeoutMs"`      // 超时时间
AIStream         bool    `json:"aiStream"`         // 是否启用流式输出
AIBatchSize      int     `json:"aiBatchSize"`      // 批处理大小
```

#### 1.2 AI 客户端增强

**文件**: `internal/core/explain/explain.go`

```go
// 扩展 Client 结构体，支持流式和非流式
type Client struct {
    Provider       string // ollama | openai | anthropic | together | auto
    Endpoint       string
    Model          string
    Temperature    float64
    Timeout        time.Duration
    Stream         bool   // 是否启用流式
    OnToken        func(token string) // 流式回调（可选）
}

// 新增：流式解释函数
func (c *Client) ExplainStream(ctx context.Context, m Meta) <-chan Explanation {
    // 返回 channel，每个 Token 或 完整 Explanation
    out := make(chan Explanation, 32)
    // 在 goroutine 中发送流式结果
    go func() {
        defer close(out)
        // 调用底层 HTTP 实现，解析 SSE 或 JSON
        // 对每个 chunk 尝试解析为完整 Explanation，解析成功则发出
        // 否则可能发送中间状态或等待结束
    }()
    return out
}
```

**关键实现**（在 `explain.go` 中添加）：

```go
func (c *Client) streamExplain(ctx context.Context, m Meta, out chan<- Explanation) {
    // 根据 Provider 选择不同的 API 调用方式
    switch c.Provider {
    case "ollama":
        c.streamOllama(ctx, m, out)
    case "openai", "anthropic", "together":
        c.streamOpenAICompatible(ctx, m, out)
    default:
        // fallback 到规则文案
    }
}

// Ollama 流式实现
func (c *Client) streamOllama(ctx context.Context, m Meta, out chan<- Explanation) {
    // Ollama 支持 SSE 流式输出
    // POST /api/chat 使用 {"model": "...", "stream": true, "messages": [...]}
    // 每个 chunk 包含 {"model": "...", "message": {"role": "assistant", "content": "..."}, "done": false}
    // 当 done: true 时结束
}

// OpenAI 兼容流式实现
func (c *Client) streamOpenAICompatible(ctx context.Context, m Meta, out chan<- Explanation) {
    // OpenAI 支持 SSE 流式输出
    // POST /v1/chat/completions 使用 {"model": "...", "stream": true, "messages": [...]}
    // 每个 chunk 是 data: {...} 格式，最后是 [DONE]
}
```

#### 1.3 AI 服务层增强

**文件**: `internal/services/ai_explain.go`

```go
// 修改 applyAIExplanations 支持流式
func applyAIExplanationsStream(s *SummaryDTO, st *Settings) <-chan *ExplanationResult {
    out := make(chan *ExplanationResult, 64)
    
    go func() {
        defer close(out)
        if s == nil || st == nil || !st.AIExplain {
            return
        }
        if st.AIModel == "" {
            // 无模型配置，发送规则备选
            for i := range s.Sources {
                for j := range s.Sources[i].Items {
                    out <- &ExplanationResult{
                        Item: &s.Sources[i].Items[j],
                        UseAI: false,
                        Explanation: FromRule(explain.Meta{...}),
                    }
                }
            }
            return
        }
        
        c := &explain.Client{
            Provider: st.AIProvider,
            Endpoint: st.AIEndpoint,
            Model:    st.AIModel,
            Temperature: st.AITemperature,
            Timeout:  time.Duration(st.AITimeoutMs) * time.Millisecond,
            Stream:   st.AIStream,
        }
        if c.Provider == "" {
            c.Provider = "ollama"
        }
        
        ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
        defer cancel()
        
        budget := st.AIBatchSize
        if budget <= 0 {
            budget = 20
        }
        
        done := 0
        for i := range s.Sources {
            for j := range s.Sources[i].Items {
                if done >= budget || ctx.Err() != nil {
                    return
                }
                item := &s.Sources[i].Items[j]
                m := explain.Meta{
                    Name:      item.Name,
                    Kind:      item.Kind,
                    Risk:      item.Risk,
                    SizeMB:    item.SizeBytes >> 20,
                    ItemCount: item.ItemCount,
                    Impact:    item.Impact,
                    AgeDays:   item.LastUsedDaysAgo,
                    RebuildCost: item.RebuildCost,
                    RebuildCostNote: item.RebuildCostNote,
                    RequiresNetwork: item.RequiresNetwork,
                    Shared:            item.Shared,
                    AffectsLoginState: item.AffectsLoginState,
                    PostCleanHint:     item.PostCleanHint,
                }
                
                if c.Stream {
                    // 流式模式
                    for explanation := range c.ExplainStream(ctx, m) {
                        item.Explanation = &explanation
                        done++
                        out <- &ExplanationResult{
                            Item:      item,
                            UseAI:     true,
                            Explanation: explanation,
                        }
                    }
                } else {
                    // 非流式模式（原有行为）
                    if e, ok := c.Explain(ctx, m); ok {
                        item.Explanation = &e
                        done++
                        out <- &ExplanationResult{
                            Item:      item,
                            UseAI:     true,
                            Explanation: e,
                        }
                    } else {
                        // AI 失败，回退规则
                        item.Explanation = &FromRule(m)
                        done++
                        out <- &ExplanationResult{
                            Item:      item,
                            UseAI:     false,
                            Explanation: FromRule(m),
                        }
                    }
                }
            }
        }
    }()
    
    return out
}

// 结果包装器
type ExplanationResult struct {
    Item      *explain.Item // 或对应的 CacheItem 类型
    UseAI     bool
    Explanation Explanation
}
```

### 2. 前端 TypeScript 改造

#### 2.1 Settings 类型增强

**文件**: `frontend/src/services/types.ts`

```typescript
export interface Settings {
    // ... existing fields ...
    
    // AI 设置
    aiExplain: boolean;
    aiProvider: "ollama" | "openai" | "anthropic" | "together" | "auto";
    aiEndpoint: string;        // API 端点
    aiModel: string;           // 模型名称
    aiApiKey: string;          // API Key（敏感字段）
    aiTemperature: number;     // 采样温度
    aiMaxTokens: number;       // 最大token
    aiTimeoutMs: number;       // 超时时间
    aiStream: boolean;         // 是否流式输出
    
    // ... existing fields ...
}
```

#### 2.2 API 服务增强

**文件**: `frontend/src/services/api.ts`

```typescript
// 在 api.ts 中添加流式 AI 分析方法
export async function* streamAIExplanations(
    scanId: string,
    onResult: (result: AIExplanationResult) => void,
    onProgress?: (progress: { current: number; total: number; itemName: string }) => void
): AsyncGenerator<AIExplanationResult> {
    // 调用后端 API endpoint
    // 使用 SSE 或 chunked 传输
    // 逐个 yield 结果给 UI
}

// AI 解释结果接口
export interface AIExplanationResult {
    item: CacheItem;
    useAI: boolean;
    explanation: Explanation;
    status: "pending" | "ok" | "fallback" | "error";
}
```

#### 2.3 UI 组件增强

**文件**: `frontend/src/views/SourceDetail.tsx`

```tsx
// 增强 ExplanationPanel 支持流式渲染
function useAIExplanation(item: CacheItem, scanId: string) {
    const [explanation, setExplanation] = useState<Explanation | null>(null);
    const [source, setSource] = useState<'rule' | 'ai'>('rule');
    const [loading, setLoading] = useState(false);
    
    useEffect(() => {
        if (!item.explanation || item.explanation.source === 'ai') return;
        
        // 触发流式分析
        setLoading(true);
        const generator = api.streamAIExplanations(scanId, (result) => {
            setExplanation(result.explanation);
            setSource(result.useAI ? 'ai' : 'rule');
            setLoading(false);
        });
        
        // 收集所有结果
        const results = [];
        for (const result of generator) {
            results.push(result);
        }
        
        if (results.length > 0) {
            setExplanation(results[results.length - 1].explanation);
            setSource(results[results.length - 1].useAI ? 'ai' : 'rule');
        }
        setLoading(false);
    }, [item.id, scanId]);
    
    // ... 原有渲染逻辑
    return (
      <ExplanationPanel
        explanation={explanation}
        source={source}
        isLoading={loading}
      />
    );
}
```

### 3. 用户设置流程

```
┌─────────────────────────────────────────────────────┐
│         AI 分析设置页面                               │
├─────────────────────┬───────────────────────┤
│ 供应商              │ 端点地址              │
│ ▢ Ollama (本地)     │ http://127.0.0.1:11434│
│ ▢ OpenAI            │ https://api.openai.com│
│ ▢ Anthropic         │ https://api.anthropic.com│
│ ▢ Together          │ https://api.together.xyz│
└─────────────────────┴───────────────────────┤
                              │
                              ▼
                      │ 模型名称
                      │ gpt-4o / claude-3.5-sonnet /
                      │ llama3.2等
                              │
                              ▼
                      │ API Key (需要用户手动输入或通过)
                      │ 系统凭据管理调用（如有集成）
                              │
                              ▼
                      │ 流式输出开关
                      │ 实时查看 AI 分析生成过程
```

### 4. 本地 Agent 调用方案

如果用户已经有本地模型代理（如 Ollama、OpenWebUI 等）：

1. **设置端点为** `http://127.0.0.1:11434` (默认 Ollama)
2. **模型名称** 填入已安装的模型名（如 `qwen2.5:7b`, `deepseek-coder:6.7b` 等）
3. **无需 API Key**——本地部署无需认证
4. **流式输出**由 Ollama 原生支持

### 5. 安全与隐私检查

- ✅ **API Key 存储**：建议通过 Claude Code 的 secret 机制或本地加密存储，避免明文保存在代码中
- ✅ **数据最小化**：仅发送 `Meta` 结构体，不发送文件内容、路径片段或任何可识别信息
- ✅ **流式安全**：流式传输仅传输生成的 four-part explanation 文本，不中传输原始数据
- ✅ **失败回退**：任何网络错误、超时、解析错误均自动回退到规则-based 解释
- ✅ **硬闸门**：在前端和后端双重验证 AI 输出是否包含执行建议

### 6. 流程图

```mermaid
graph TD
    A[用户扫描完成] --> B{用户是否启用 AI 解释}
    B -- 否 --> C[显示规则-based 解释]
    B -- 是 --> D{配置了 API Key/模型}
    D -- 否 --> C
    D -- 是 --> E[发送 Meta 结构体]
    E --> F{选择流式/非流式}
    F -- 非流式 --> G[调用 Explain()]
    F -- 流式 --> H[调用 ExplainStream()]
    H --> I[接收 Token 流]
    I --> J[解析为四要素 Explanation]
    J --> K[显示在 UI，标记 source=ai]
    K --> L{验证硬闸门}
    L -- 通过 --> M[保存并显示]
    L -- 命中建议措辞 --> N[丢弃，回退规则]
    M --> O[用户可撤销/重新分析]
```

### 7. 待实现的关键文件

| 文件路径 | 变更内容 |
|----------|----------|
| `internal/services/settings.go` | 新增 AI 相关字段 |
| `internal/core/explain/explain.go` | 增加 Client.Stream、ExplainStream()、各 Provider 实现 |
| `internal/services/ai_explain.go` | 增强 applyAIExplanationsStream() 支持流式 |
| `frontend/src/services/types.ts` | 新增 aiApiKey、aiStream 等字段 |
| `frontend/src/services/api.ts` | 新增 streamAIExplanations() API |
| `frontend/src/views/SourceDetail.tsx` | 增强 ExplanationPanel 支持流式和 AI 来源切换 |
| `frontend/src/components/SettingsPanel.tsx` (假设) | 新增 AI 设置子面板 |

## 备选方案：本地 Agent 调用

如果用户想调用已安装的本地 Agent（如通过 Claude Code SDK、OpenAI 代理等）：

1. 设置 `AIProvider: "auto"` 或具体 provider
2. 设置 `AIEndpoint` 为本地代理地址（如 `http://localhost:8080`）
3. 设置 `AIModel` 为对应模型名
4. `AIApiKey` 留空（本地代理可能无需认证）或使用代理的认证方式

## 总结

本方案在保持“AI只解释、不决策”核心约束的前提下，提供了：

1. **灵活的接入方式**：OpenAI 兼容端点、Ollama 本地模型、或任意自托管代理
2. **用户可控的 API Key**：在设置中由用户提供，前端通过安全绑定注入
3. **流式体验**：实时显示 AI 生成过程，提升 perceived performance
4. **本地部署友好**：无 API Key 即可使用本地 Ollama 等模型
5. **完整的安全防护**：元数据-only、硬闸门、失败回退

实现工作量估计：
- 后端：2-3 天（Go 结构增强 + 4 个 Provider 实现）
- 前端：2-3 天（TypeScript 类型 + API + UI 组件）
- 测试和文档：1-2 天

总计约 5-8 天的开发工作，可以分阶段实现（先支持 Ollama/非流式，再加 OpenAI 流式，最后加本代理适配）。