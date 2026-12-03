package startup

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// StartupAnalysisData 启动项分析数据
type StartupAnalysisData struct {
	TotalCount      int                  `json:"totalCount"`
	EnabledCount    int                  `json:"enabledCount"`
	DisabledCount   int                  `json:"disabledCount"`
	UnknownCount    int                  `json:"unknownCount"`
	UserItems       []StartupItemDetail  `json:"userItems"`
	SystemItems     []StartupItemDetail  `json:"systemItems"`
	HighImpactItems []HighImpactItem     `json:"highImpactItems"`
	Recommendations []StartupRecommendation `json:"recommendations"`
}

// StartupItemDetail 启动项详细信息
type StartupItemDetail struct {
	Name        string    `json:"name"`
	Path        string    `json:"path"`
	Enabled     bool      `json:"enabled"`
	Source      Source    `json:"source"`
	ImpactScore int       `json:"impactScore"` // 1-100分，影响程度
	LastUsed    time.Time `json:"lastUsed,omitempty"`
	Description string    `json:"description,omitempty"`
}

// HighImpactItem 高影响启动项
type HighImpactItem struct {
	Name        string `json:"name"`
	ImpactScore int    `json:"impactScore"`
	Reason      string `json:"reason"`
	Action      string `json:"action"` // disable/keep/monitor
}

// StartupRecommendation 启动项建议
type StartupRecommendation struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Priority    int    `json:"priority"` // 1-5，1为最高优先级
	Action      string `json:"action"`   // disable/enable/monitor
	Confidence  int    `json:"confidence"` // 1-100，置信度
}

// GetAnalysisData 获取启动项分析数据
func GetAnalysisData() (StartupAnalysisData, error) {
	items, err := Scan()
	if err != nil {
		return StartupAnalysisData{}, err
	}

	data := StartupAnalysisData{
		TotalCount:    len(items),
		EnabledCount:  0,
		DisabledCount: 0,
		UnknownCount:  0,
	}

	// 分析每个启动项
	var userItems []StartupItemDetail
	var systemItems []StartupItemDetail
	var highImpactItems []HighImpactItem

	for _, item := range items {
		detail := StartupItemDetail{
			Name:        item.Label,
			Path:        item.Path,
			Enabled:     item.RunAtLoad,
			Source:      item.Source,
			ImpactScore: calculateImpactScore(item),
			Description: getItemDescription(item),
		}

		if item.RunAtLoad {
			data.EnabledCount++
		} else if !item.Unknown {
			data.DisabledCount++
		} else {
			data.UnknownCount++
		}

		// 分类
		if item.Source == SourceUser {
			userItems = append(userItems, detail)
		} else {
			systemItems = append(systemItems, detail)
		}

		// 识别高影响项
		if detail.ImpactScore >= 70 && item.RunAtLoad {
			highImpactItems = append(highImpactItems, HighImpactItem{
				Name:        item.Label,
				ImpactScore: detail.ImpactScore,
				Reason:      getHighImpactReason(item),
				Action:      "monitor",
			})
		}
	}

	data.UserItems = userItems
	data.SystemItems = systemItems
	data.HighImpactItems = highImpactItems

	// 生成建议
	data.Recommendations = generateRecommendations(data)

	// 按影响程度排序
	sort.Slice(data.HighImpactItems, func(i, j int) bool {
		return data.HighImpactItems[i].ImpactScore > data.HighImpactItems[j].ImpactScore
	})

	sort.Slice(data.Recommendations, func(i, j int) bool {
		return data.Recommendations[i].Priority < data.Recommendations[j].Priority
	})

	return data, nil
}

// calculateImpactScore 计算启动项影响分数
func calculateImpactScore(item Item) int {
	score := 0

	// 根据名称判断
	name := strings.ToLower(item.Label)
	
	// 常见高影响应用
	highImpactApps := []string{
		"dropbox", "googledrive", "adobe", "creativecloud",
		"microsoft", "onedrive", "spotify", "slack",
		"teams", "zoom", "docker", "vscode",
	}
	
	for _, app := range highImpactApps {
		if strings.Contains(name, app) {
			score += 30
			break
		}
	}

	// 系统应用影响较低
	for _, prefix := range systemProgramPrefixes {
		if strings.HasPrefix(item.Path, prefix) {
			score -= 20
			break
		}
	}

	// 用户应用
	if item.Source == SourceUser {
		score += 15
	}

	// 已启用
	if item.RunAtLoad {
		score += 25
	}

	// 确保分数在1-100范围内
	if score < 1 {
		score = 1
	}
	if score > 100 {
		score = 100
	}

	return score
}

// getItemDescription 获取项目描述
func getItemDescription(item Item) string {
	name := strings.ToLower(item.Label)
	
	switch {
	case strings.Contains(name, "dropbox"):
		return "Dropbox云存储同步服务"
	case strings.Contains(name, "google"):
		return "Google云端同步服务"
	case strings.Contains(name, "adobe"):
		return "Adobe Creative Cloud服务"
	case strings.Contains(name, "microsoft"):
		return "Microsoft办公套件服务"
	case strings.Contains(name, "spotify"):
		return "Spotify音乐播放器"
	case strings.Contains(name, "slack"):
		return "Slack团队协作工具"
	case strings.Contains(name, "zoom"):
		return "Zoom视频会议"
	default:
		if item.Source == SourceUser {
			return "用户应用程序"
		}
		return "系统服务"
	}
}

// getHighImpactReason 获取高影响原因
func getHighImpactReason(item Item) string {
	score := calculateImpactScore(item)
	
	switch {
	case score >= 80:
		return "高资源消耗，显著影响启动速度"
	case score >= 60:
		return "中等资源消耗，对启动速度有一定影响"
	default:
		return "低资源消耗，影响较小"
	}
}

// generateRecommendations 生成建议
func generateRecommendations(data StartupAnalysisData) []StartupRecommendation {
	var recommendations []StartupRecommendation

	// 如果有高影响项
	if len(data.HighImpactItems) > 0 {
		recommendations = append(recommendations, StartupRecommendation{
			Title:       "优化高影响启动项",
			Description: fmt.Sprintf("发现%d个高影响启动项，建议检查是否需要开机自启动", len(data.HighImpactItems)),
			Priority:    1,
			Action:      "review",
			Confidence:  85,
		})
	}

	// 如果启动项过多
	if data.EnabledCount > 10 {
		recommendations = append(recommendations, StartupRecommendation{
			Title:       "减少启动项数量",
			Description: fmt.Sprintf("当前有%d个启动项，建议减少到10个以内以加快启动速度", data.EnabledCount),
			Priority:    2,
			Action:      "disable",
			Confidence:  80,
		})
	}

	// 如果有未知状态项
	if data.UnknownCount > 0 {
		recommendations = append(recommendations, StartupRecommendation{
			Title:       "检查未知启动项",
			Description: fmt.Sprintf("有%d个启动项状态未知，建议检查其安全性", data.UnknownCount),
			Priority:    3,
			Action:      "investigate",
			Confidence:  75,
		})
	}

	// 默认建议
	if len(recommendations) == 0 {
		recommendations = append(recommendations, StartupRecommendation{
			Title:       "启动项状态良好",
			Description: "当前启动项配置合理，无需优化",
			Priority:    5,
			Action:      "monitor",
			Confidence:  90,
		})
	}

	return recommendations
}

// 定义一些常量
const (
	ImpactHigh   = 80
	ImpactMedium = 60
	ImpactLow    = 40
)