# AI 分析功能当前状态与实施摘要

## 代码库当前状态（截至 2026-12-01）

### 已实现的后端 Go 功能

1. **AI 设置结构体** - `internal/services/settings.go` (第 111-116 行)
   - `AIExplain bool` - 是否启用 AI 解释
   - `AIProvider string` - 提供商 (openai-compatible, ollama, rule)
   - `AIEndpoint string` - 端点 URL
   - `AIModel string` - 模型名称
   - `AIBatchSize int` - 批次大小
   - 默认值: `AIExplain: false`, `AIProvider: "ollama"`, `AIEndpoint: "http://127.0.0.1:11434"`, `AIModel: ""`, `AIBatchSize: 20`

2. **AI 客户端** - `internal/services/ai_explain.go`
   - `applyAIExplanations()` - 在项目列表中启用 AI 解释（仅当 `st.AIExplain` 为 true 时调用 `Explain()`）
   - `Explain()` - 在 `internal/core/explain/explain.go` 中实现，支持 OpenAI 兼容提供商
   - 已支持的提供商: openai、anthropic、ollama (openai-compatible 模式)

3. **规则-based 解释** - `internal/core/explain/explain.go`
   - `FromRule()` - 基于 TOML 规则的四要素解释 (what/purpose/risk/keep impact)
   - `FromProvider()` - 通过 LLM 提供商获取 AI 生成的解释
   - 过滤执行建议短语，确保 "AI 只解释、不决策" 约束

4. **DTO 类型** - `internal/services/task_dto.go`
   - `SummaryDTO` 包含 `Explanation *Explanation` 字段
   - `toSummary()` - 将扫描计划转换为 DTO

### 已实现的前端 TypeScript 功能

1. **类型定义** - `frontend/src/services/types.ts` (第 330-335 行)
   - `aiExplain: boolean`
   - `aiProvider: "ollama" | "rule" | "openai-compatible"`
   - `aiEndpoint: string`
   - `aiModel: string`
   - `aiBatchSize: number`

2. **API 服务** - `frontend/src/services/api.ts` (第 312-317 行)
   - 默认设置: `aiExplain: false`, `aiProvider: "ollama"`, `aiEndpoint: "http://127.0.0.1:11434"`, `aiModel: ""`, `aiBatchSize: 20`

3. **ExplanationPanel** - `frontend/src/views/SourceDetail.tsx` (第 592-653 行)
   - 已实现，显示四要素解释 (什么/目的/风险/保留影响)
   - 从项目项传递 `explanation` 属性

4. **SettingsView AI 部分** - `frontend/src/views/SettingsView.tsx` (第 302-340 行)
   - 存在 "AI 工具" section (key: "ai"), 但目前仅显示技能扫描器设置
   - 缺少 AI 解释配置 UI

### 设计文档

- `design-ai-analyze-plan.md` - 存在完整的实施计划，涵盖:
  1. 后端 Go 层改造
  2. 前端 TypeScript 改造
  3. 用户设置流程
  4. 本地 Agent 调用方案
  5. 安全与隐私检查
  6. 流程图
  7. 待实现的关键文件

## 当前实施的缺口

### 1. Settings UI - AI 解释配置
- **状态**: "AI 工具" section 存在但未填充 AI 解释配置
- **需要**: 添加开关、提供商选择、端点/模型字段到 SettingsView 的 AI section

### 2. 后端流式解释
- **状态**: 仅有非流程 `Explain()`，无 `streamAIExplanations()`
- **需要**: 实现 `ExplainStream()`，通过 channel 返回 Token 或完整 Explanation

### 3. 前端 API 服务
- **状态**: 基础设置已存在，无获取 AI 解释的 API 函数
- **需要**: 添加 `streamAIExplanations()` 函数到 api.ts

### 4. 前端 UI 组件增强
- **状态**: ExplanationPanel 已存在但不支持 AI 生成的解释
- **需要**: 更新 ExplanationPanel 以显示 AI 生成的四要素，并添加 "使用 AI 生成" 标识

### 5. 本地 Agent 调用
- **状态**: design-ai-analyze-plan.md 第 4 节描述了方案，但实际实现需要验证
- **需要**: 确认是否支持直接调用本地模型 (Ollama 等) 作为 AI 解释提供商

## 实施优先级

### P0 (必须立即实施)
1. 向 SettingsView 的 "AI 工具" section 添加 AI 解释配置 UI
   - AI 解释开关
   - 提供商选择 (Ollama / Rule / OpenAI 兼容)
   - 端点 URL 输入框
   - 模型名称输入框
   - 批次大小数值框

2. 实现前端 `streamAIExplanations()` API 函数

3. 更新 ExplanationPanel 以支持 AI 生成的解释显示

### P1 (应在 P0 之后实施)
1. 后端 `ExplainStream()` 函数实现
2. 将 AI 解释功能集成到扫描流程中
3. 添加 "使用 AI 生成" 标识到项目列表视图

### P2 (未来增强)
1. 流式 UI 更新以实现逐 token 渲染
2. 多模型切换和提供商负载均衡
3. 缓存 AI 解释结果
4. 本地 Agent 交互集成

## 安全与隐私概览

- AI 解释严格为**展示仅** - 从不更改风险、选择或路径
- "AI 只解释、不决策" 约束由 Go 层的短语过滤器强制执行
- 不允许执行建议短语: "建议清理", "建议删除", "推荐清理" 等
- 解释通过本地模型或 OpenAI 兼容端点生成
- 用户必须明确在设置中启用 `aiExplain` 才能使用 AI 功能