package explain

import (
	"context"
	"time"
)

// SystemAnalysisType 定义系统分析类型
type SystemAnalysisType string

const (
	AnalysisStartupSlow     SystemAnalysisType = "startup/slow"
	AnalysisPerformanceBottleneck SystemAnalysisType = "performance/bottleneck"
	AnalysisMemoryOptimize  SystemAnalysisType = "memory/optimize"
	AnalysisBatteryOptimize SystemAnalysisType = "battery/optimize"
	AnalysisCleanupSafe     SystemAnalysisType = "cleanup/safe"
	AnalysisStorageLow      SystemAnalysisType = "storage/low"
	AnalysisOptimization    SystemAnalysisType = "optimization/performance"
	AnalysisPrivacy         SystemAnalysisType = "privacy/security"
	AnalysisAppsUninstall   SystemAnalysisType = "apps/uninstall"
	AnalysisNetworkOptimize SystemAnalysisType = "network/optimize"
)

// SystemAnalysisContext 系统分析上下文
type SystemAnalysisContext struct {
	AnalysisType SystemAnalysisType `json:"analysisType"`
	UserContext  string             `json:"userContext"`
}

// SystemAnalysisResult 系统分析结果
type SystemAnalysisResult struct {
	Analysis   string          `json:"analysis"`
	Suggestions []Suggestion   `json:"suggestions"`
	Metrics    map[string]any  `json:"metrics"`
}

// Suggestion 系统优化建议
type Suggestion struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Action      string `json:"action"`      // navigate_to/run_scan/show_details/apply_optimization
	Target      string `json:"target"`      // 目标页面/功能
	Confidence  int    `json:"confidence"`  // 置信度 0-100
}

// SystemAnalyzer 系统分析器接口
type SystemAnalyzer interface {
	AnalyzeSystem(ctx context.Context, req SystemAnalysisContext) (SystemAnalysisResult, error)
}

// MockSystemAnalyzer 模拟系统分析器
type MockSystemAnalyzer struct{}

// NewMockSystemAnalyzer 创建模拟系统分析器
func NewMockSystemAnalyzer() *MockSystemAnalyzer {
	return &MockSystemAnalyzer{}
}

// AnalyzeSystem 模拟系统分析
func (m *MockSystemAnalyzer) AnalyzeSystem(ctx context.Context, req SystemAnalysisContext) (SystemAnalysisResult, error) {
	// 模拟AI分析延迟
	select {
	case <-ctx.Done():
		return SystemAnalysisResult{}, ctx.Err()
	case <-time.After(500 * time.Millisecond):
		// 继续执行
	}

	// 根据分析类型返回相应的建议
	switch req.AnalysisType {
	case AnalysisStartupSlow:
		return SystemAnalysisResult{
			Analysis: "检测到多个非必要启动项，预计可缩短启动时间10-15秒。建议禁用不常用的启动应用。",
			Suggestions: []Suggestion{
				{
					Title:       "优化启动项",
					Description: "禁用Dropbox、Google Drive等非必要启动项，加快启动速度",
					Action:      "navigate_to",
					Target:      "startup",
					Confidence:  85,
				},
				{
					Title:       "清理开机缓存",
					Description: "清理开机相关的临时文件和缓存",
					Action:      "run_scan",
					Target:      "startup_cache",
					Confidence:  75,
				},
			},
			Metrics: map[string]any{
				"启动项数量": 5,
				"预计改进时间": "10-15秒",
				"分析时间": time.Now().Format("15:04:05"),
			},
		}, nil

	case AnalysisStorageLow:
		return SystemAnalysisResult{
			Analysis: "磁盘空间使用率较高，建议清理大文件和系统缓存以释放空间。",
			Suggestions: []Suggestion{
				{
					Title:       "清理大文件",
					Description: "扫描并清理超过1GB的大文件",
					Action:      "navigate_to",
					Target:      "largefiles",
					Confidence:  90,
				},
				{
					Title:       "清理系统缓存",
					Description: "清理系统临时文件和缓存",
					Action:      "run_scan",
					Target:      "system_cache",
					Confidence:  80,
				},
			},
			Metrics: map[string]any{
				"磁盘使用率": "85%",
				"可释放空间": "8.2GB",
				"大文件数量": 3,
			},
		}, nil

	case AnalysisCleanupSafe:
		return SystemAnalysisResult{
			Analysis: "识别出可安全清理的缓存文件，清理后不会影响系统功能。",
			Suggestions: []Suggestion{
				{
					Title:       "清理浏览器缓存",
					Description: "清理Chrome、Safari等浏览器的缓存文件",
					Action:      "navigate_to",
					Target:      "browser_cache",
					Confidence:  95,
				},
				{
					Title:       "清理临时文件",
					Description: "清理系统临时文件和日志",
					Action:      "run_scan",
					Target:      "temp_files",
					Confidence:  88,
				},
			},
			Metrics: map[string]any{
				"可清理缓存": "4.7GB",
				"安全级别": "高",
				"影响评估": "无负面影响",
			},
		}, nil

	case AnalysisPerformanceBottleneck:
		return SystemAnalysisResult{
			Analysis: "系统资源使用率较高，建议优化后台进程和内存使用。",
			Suggestions: []Suggestion{
				{
					Title:       "管理后台进程",
					Description: "查看并结束不必要的后台进程",
					Action:      "navigate_to",
					Target:      "process",
					Confidence:  88,
				},
				{
					Title:       "优化内存使用",
					Description: "清理内存缓存和优化应用设置",
					Action:      "run_scan",
					Target:      "memory_optimization",
					Confidence:  82,
				},
			},
			Metrics: map[string]any{
				"CPU使用率": "78%",
				"内存使用率": "82%",
				"关键进程":  "Chrome, Slack, Spotify",
			},
		}, nil

	default:
		return SystemAnalysisResult{
			Analysis: "系统运行状态良好，建议定期维护以保持最佳性能。",
			Suggestions: []Suggestion{
				{
					Title:       "运行完整扫描",
					Description: "执行完整的系统扫描获取详细报告",
					Action:      "run_scan",
					Target:      "full_system",
					Confidence:  70,
				},
			},
			Metrics: map[string]any{
				"系统健康度": "良好",
				"建议置信度": "70%",
				"分析时间": time.Now().Format("15:04:05"),
			},
		}, nil
	}
}