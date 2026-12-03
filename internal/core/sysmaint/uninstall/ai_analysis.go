package uninstall

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// AppAnalysisData 应用分析数据
type AppAnalysisData struct {
	TotalApps      int                `json:"totalApps"`
	LargeApps      []AppDetail        `json:"largeApps"`      // 占用空间大的应用
	UnusedApps     []AppDetail        `json:"unusedApps"`     // 长期未使用的应用
	DuplicateApps  []DuplicateApp     `json:"duplicateApps"`  // 重复应用
	Recommendations []AppRecommendation `json:"recommendations"`
	Metrics        map[string]any     `json:"metrics"`
}

// AppDetail 应用详细信息
type AppDetail struct {
	Name        string    `json:"name"`
	BundleID    string    `json:"bundleId"`
	SizeGB      float64   `json:"sizeGB"`
	LastUsed    time.Time `json:"lastUsed,omitempty"`
	DaysSinceUsed int     `json:"daysSinceUsed"`
	Category    string    `json:"category"`
	Description string    `json:"description,omitempty"`
}

// DuplicateApp 重复应用
type DuplicateApp struct {
	Name      string   `json:"name"`
	Versions  []string `json:"versions"`
	TotalSizeGB float64 `json:"totalSizeGB"`
	RecommendedAction string `json:"recommendedAction"`
}

// AppRecommendation 应用建议
type AppRecommendation struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Priority    int    `json:"priority"`    // 1-5，1为最高优先级
	Action      string `json:"action"`       // uninstall/keep/review
	AppName     string `json:"appName,omitempty"`
	Confidence  int    `json:"confidence"`   // 1-100，置信度
	ImpactScore int    `json:"impactScore"`  // 1-100，影响分数
}

// GetAppAnalysisData 获取应用分析数据（模拟实现）
func GetAppAnalysisData() (AppAnalysisData, error) {
	// 模拟应用数据
	apps := []AppDetail{
		{
			Name:           "Adobe Photoshop",
			BundleID:       "com.adobe.Photoshop",
			SizeGB:         4.2,
			LastUsed:       time.Now().Add(-30 * 24 * time.Hour),
			DaysSinceUsed:  30,
			Category:       "图形设计",
			Description:    "专业的图像编辑软件",
		},
		{
			Name:           "Final Cut Pro",
			BundleID:       "com.apple.FinalCutPro",
			SizeGB:         8.7,
			LastUsed:       time.Now().Add(-15 * 24 * time.Hour),
			DaysSinceUsed:  15,
			Category:       "视频编辑",
			Description:    "专业视频编辑软件",
		},
		{
			Name:           "Xcode",
			BundleID:       "com.apple.dt.Xcode",
			SizeGB:         12.5,
			LastUsed:       time.Now().Add(-7 * 24 * time.Hour),
			DaysSinceUsed:  7,
			Category:       "开发工具",
			Description:    "苹果开发工具套件",
		},
		{
			Name:           "Microsoft Office",
			BundleID:       "com.microsoft.Office",
			SizeGB:         3.8,
			LastUsed:       time.Now().Add(-3 * 24 * time.Hour),
			DaysSinceUsed:  3,
			Category:       "办公软件",
			Description:    "微软办公套件",
		},
		{
			Name:           "GarageBand",
			BundleID:       "com.apple.garageband",
			SizeGB:         1.2,
			LastUsed:       time.Now().Add(-120 * 24 * time.Hour),
			DaysSinceUsed:  120,
			Category:       "音乐制作",
			Description:    "音乐创作软件",
		},
	}

	data := AppAnalysisData{
		TotalApps: len(apps),
		Metrics:   make(map[string]any),
	}

	// 分析应用数据
	var largeApps []AppDetail
	var unusedApps []AppDetail
	
	// 阈值定义
	const largeAppThresholdGB = 2.0
	const unusedThresholdDays = 90
	
	for _, app := range apps {
		// 大型应用
		if app.SizeGB >= largeAppThresholdGB {
			largeApps = append(largeApps, app)
		}
		
		// 未使用应用
		if app.DaysSinceUsed >= unusedThresholdDays && app.SizeGB >= 0.5 {
			unusedApps = append(unusedApps, app)
		}
	}
	
	data.LargeApps = largeApps
	data.UnusedApps = unusedApps
	
	// 识别重复应用（模拟）
	data.DuplicateApps = []DuplicateApp{
		{
			Name:      "Adobe Reader",
			Versions:  []string{"2023", "2024"},
			TotalSizeGB: 1.8,
			RecommendedAction: "保留最新版本",
		},
	}
	
	// 生成建议
	data.Recommendations = generateAppRecommendations(data)
	
	// 计算指标
	data.Metrics["totalApps"] = data.TotalApps
	data.Metrics["largeAppCount"] = len(data.LargeApps)
	data.Metrics["unusedAppCount"] = len(data.UnusedApps)
	data.Metrics["totalSizeGB"] = calculateTotalSize(data)
	data.Metrics["potentialSavingsGB"] = calculatePotentialSavings(data)
	data.Metrics["analysisTime"] = time.Now().Format("15:04:05")
	
	// 排序
	sort.Slice(data.LargeApps, func(i, j int) bool {
		return data.LargeApps[i].SizeGB > data.LargeApps[j].SizeGB
	})
	
	sort.Slice(data.UnusedApps, func(i, j int) bool {
		return data.UnusedApps[i].DaysSinceUsed > data.UnusedApps[j].DaysSinceUsed
	})
	
	return data, nil
}

// getAppLastUsed 获取应用最后使用时间
func getAppLastUsed(bundleID string) time.Time {
	// 这里应该实现获取应用最后使用时间的逻辑
	// 目前返回模拟数据
	switch bundleID {
	case "com.apple.Safari", "com.google.Chrome":
		return time.Now().Add(-24 * time.Hour)
	case "com.microsoft.Word", "com.microsoft.Excel":
		return time.Now().Add(-7 * 24 * time.Hour)
	case "com.adobe.Photoshop", "com.adobe.Illustrator":
		return time.Now().Add(-30 * 24 * time.Hour)
	default:
		return time.Now().Add(-60 * 24 * time.Hour)
	}
}

// getAppCategory 获取应用类别
func getAppCategory(bundleID string) string {
	switch {
	case strings.Contains(bundleID, "com.apple."):
		return "系统应用"
	case strings.Contains(bundleID, "com.google."):
		return "谷歌应用"
	case strings.Contains(bundleID, "com.microsoft."):
		return "微软应用"
	case strings.Contains(bundleID, "com.adobe."):
		return "Adobe应用"
	case strings.Contains(bundleID, "jetbrains."):
		return "开发工具"
	default:
		return "其他应用"
	}
}

// identifyDuplicateApps 识别重复应用（模拟）
func identifyDuplicateApps(apps []AppDetail) []DuplicateApp {
	return []DuplicateApp{
		{
			Name:      "Adobe Reader",
			Versions:  []string{"2023", "2024"},
			TotalSizeGB: 1.8,
			RecommendedAction: "保留最新版本",
		},
	}
}

// calculateTotalSize 计算总大小
func calculateTotalSize(data AppAnalysisData) float64 {
	total := 0.0
	
	// 计算大型应用总大小
	for _, app := range data.LargeApps {
		total += app.SizeGB
	}
	
	// 计算未使用应用总大小
	for _, app := range data.UnusedApps {
		total += app.SizeGB
	}
	
	return total
}

// calculatePotentialSavings 计算潜在节省空间
func calculatePotentialSavings(data AppAnalysisData) float64 {
	savings := 0.0
	
	// 未使用应用的空间可以节省
	for _, app := range data.UnusedApps {
		savings += app.SizeGB
	}
	
	// 重复应用的空间可以节省
	for _, dup := range data.DuplicateApps {
		savings += dup.TotalSizeGB * 0.5 // 假设可以节省一半空间
	}
	
	return savings
}

// generateAppRecommendations 生成应用建议
func generateAppRecommendations(data AppAnalysisData) []AppRecommendation {
	var recommendations []AppRecommendation
	
	// 未使用应用建议
	if len(data.UnusedApps) > 0 {
		// 取前3个最大的未使用应用
		topUnused := data.UnusedApps
		if len(topUnused) > 3 {
			topUnused = topUnused[:3]
		}
		
		for _, app := range topUnused {
			if app.DaysSinceUsed > 180 && app.SizeGB > 1.0 {
				recommendations = append(recommendations, AppRecommendation{
					Title:       fmt.Sprintf("卸载未使用应用：%s", app.Name),
					Description: fmt.Sprintf("%s已超过%d天未使用，占用%.1fGB空间", app.Name, app.DaysSinceUsed, app.SizeGB),
					Priority:    1,
					Action:      "uninstall",
					AppName:     app.Name,
					Confidence:  85,
					ImpactScore: int(app.SizeGB * 20), // 根据大小计算影响分数
				})
			}
		}
	}
	
	// 大型应用建议
	if len(data.LargeApps) > 0 {
		// 取前2个最大的应用
		topLarge := data.LargeApps
		if len(topLarge) > 2 {
			topLarge = topLarge[:2]
		}
		
		for _, app := range topLarge {
			if app.SizeGB > 5.0 {
				recommendations = append(recommendations, AppRecommendation{
					Title:       fmt.Sprintf("审查大型应用：%s", app.Name),
					Description: fmt.Sprintf("%s占用%.1fGB空间，考虑是否真的需要", app.Name, app.SizeGB),
					Priority:    2,
					Action:      "review",
					AppName:     app.Name,
					Confidence:  75,
					ImpactScore: int(app.SizeGB * 15),
				})
			}
		}
	}
	
	// 重复应用建议
	if len(data.DuplicateApps) > 0 {
		for _, dup := range data.DuplicateApps {
			if dup.TotalSizeGB > 2.0 {
				recommendations = append(recommendations, AppRecommendation{
					Title:       fmt.Sprintf("清理重复应用：%s", dup.Name),
					Description: fmt.Sprintf("%s有%d个版本，共占用%.1fGB空间", dup.Name, len(dup.Versions), dup.TotalSizeGB),
					Priority:    3,
					Action:      "review",
					AppName:     dup.Name,
					Confidence:  90,
					ImpactScore: int(dup.TotalSizeGB * 10),
				})
			}
		}
	}
	
	// 如果没有具体建议，提供通用建议
	if len(recommendations) == 0 {
		recommendations = append(recommendations, AppRecommendation{
			Title:       "应用管理良好",
			Description: "当前应用配置合理，没有明显的优化空间",
			Priority:    5,
			Action:      "keep",
			Confidence:  95,
			ImpactScore: 10,
		})
	}
	
	// 按优先级排序
	sort.Slice(recommendations, func(i, j int) bool {
		if recommendations[i].Priority != recommendations[j].Priority {
			return recommendations[i].Priority < recommendations[j].Priority
		}
		return recommendations[i].ImpactScore > recommendations[j].ImpactScore
	})
	
	return recommendations
}