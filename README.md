# CachePal

A desktop application built with **Go + [Wails3](https://v3.wails.io/)** and **React + TypeScript + Vite**.

## Development

```bash
# 前端开发 + Go 热重载
wails3 dev

# 仅生成前端 bindings（Go 服务方法变更后重新生成）
wails3 generate bindings

# 生产构建（输出到 build/）
wails3 build
```

## 项目结构

```
CachePal/
├── main.go                  # 程序入口：只做 embed frontend/dist，调用 internal/app.Run
├── go.mod / go.sum          # Go 模块定义
├── Taskfile.yml             # 任务运行器（构建/开发命令）
│
├── internal/                # 私有 Go 包（不对外暴露）
│   ├── app/                 #   应用启动：Wails 选项、窗口、事件注册
│   │   └── app.go
│   ├── core/                #   框架无关的领域逻辑（不依赖 Wails，可复用于 CLI/headless）
│   │   ├── rule/            #     声明式规则：结构体、TOML 加载、校验、内置规则
│   │   │   ├── rule.go      #       Rule/Registry/枚举 类型
│   │   │   ├── registry.go  #       Registry 及安全配置（protected/generic/large_scan）
│   │   │   ├── loader.go    #       多文件加载+合并+去重+校验
│   │   │   └── rules/       #       内置 TOML 规则，每工具一个文件（embed 进二进制）
│   │   │       ├── _shared.toml   #   全局：version + protected 全局清单 + large_scan
│   │   │       ├── npm.toml       #   npm
│   │   │       ├── pip.toml       #   pip
│   │   │       ├── uv.toml        #   uv
│   │   │       ├── go.toml        #   Go 构建缓存
│   │   │       ├── browsers.toml  #   Chrome / Edge / Firefox
│   │   │       ├── agents.toml    #   Claude / Codex / Ollama（会话 vs 缓存分开）
│   │   │       └── generic.toml   #   ~/Library/Caches / ~/.cache 通用根
│   │   ├── safety/          #     安全边界：保护路径、deny-glob、符号链接策略
│   │   │   └── safety.go
│   │   ├── scan/            #     扫描器：展开路径、测量大小、并行、安全过滤 → Candidate
│   │   │   ├── scan.go      #       Candidate/Plan DTO
│   │   │   └── scanner.go   #       Scanner 实现
│   │   └── clean/           #     执行器：dry-run、真实删除/回收站/命令（后续接入）
│   │       ├── clean.go     #       Executor 接口 + 本地实现
│   │       ├── hook.go      #       Hook 类型 + RegisterHook 注册表（数据↔行为桥接）
│   │       ├── clean_test.go
│   │       ├── hook_test.go
│   │       └── builtin/     #       仅需过程逻辑的工具才有的 Go 钩子（按需）
│   │           ├── npm.go   #         npm：检测 node 进程运行则跳过本轮
│   │           └── builtin_test.go
│   └── services/            #   仅 Wails 绑定层：参数校验→调 core→返回 DTO（薄）
│       ├── services.go      #     包文档
│       └── greet.go         #     示例服务
│
├── frontend/                # React + TypeScript + Vite 前端
│   ├── src/
│   │   ├── App.tsx          #   根组件
│   │   ├── main.tsx         #   入口
│   │   └── vite-env.d.ts
│   ├── bindings/            #   自动生成的 TS 绑定（勿手改，已 .gitignore）
│   ├── dist/                #   构建产物（已 .gitignore）
│   └── index.html
│
├── build/                   # 平台打包资源（wails3 生成）
│   ├── darwin/              #   macOS 打包配置
│   ├── windows/             #   Windows NSIS 配置
│   ├── linux/               #   Linux AppImage 配置
│   ├── ios/ / android/      #   移动端（可选）
│   ├── appicon.png / .icon  #   应用图标
│   ├── config.yml           #   打包配置
│   └── Taskfile.yml
│
├── temp/                    # 本地参考仓库（已 .gitignore，不参与构建）
│
├── .gitignore
└── README.md
```

### 添加新的服务

1. 在 `internal/services/` 下新建文件，定义导出结构体及其方法。
2. 运行 `wails3 generate bindings`。
3. 在前端从 `frontend/bindings/...` 导入调用。

## License

Private / TBD
