package aiagent

// localLogos 是 aiidelist.com 目录未收录、但已采集到真实图标的手写条目。
// key 与 Registry 的 Agent.Key 一致；value 为图标来源，仅作留档，不参与渲染。
// 前端按 <key> 取本地镜像 frontend/src/assets/agents/site/<key>.png。
var localLogos = map[string]string{
	"croli":            "/Applications/Croli.app/Contents/Resources/icon.icns",
	"deepseek-harness": "/Applications/DeepSeek Harness.app/Contents/Resources/icon.icns",
	"kirocrew":         "/Applications/KiroCrew.app/Contents/Resources/icon.icns",
	"t3-code":          "/Applications/T3 Code (Beta).app/Contents/Resources/icon.icns",
	"openmausbot":      "https://www.openmausbot.com/apple-icon.png",
	"inscode":          "https://inscode.csdn.net/favicon.ico",
	"joycode":          "https://joycode.jd.com/img/favicon.ico",
}
