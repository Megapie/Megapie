<img src="internal/gui/tray/icon-256.png" width="88" alt="MegaPie">

# MegaPie

**fat bird lean code**

[English](README.md)

MegaPie 是跑在自己电脑上的模型管理器：API 密钥、订阅账号和本地模型收到一处，Claude Code、Codex 等 Agent 和兼容客户端都从同一个网关取用。它是 [Magpie](https://github.com/yetone/magpie) 的分支，只管模型，并重写了请求经过的主路径。

## 与 Magpie 的不同取舍

| | Magpie | MegaPie |
| --- | --- | --- |
| 定位 | Agent 的一体化工作台 | 模型管理器，代码、图片、视频、语音模型都管 |
| 路由 | 多种策略和规则，组内可以混用不同模型 | 一个组只放同一个模型，只有额度优先、按顺序、轮流三种策略 |
| 模型选择 | 可以用规则或判断模型自动选择 | 按客户端请求的模型和推理强度执行 |
| 请求内容 | 可以打码，也提供跨对话记忆 | 协议转换以外尽量保留原文 |
| 出错时 | 可以在内部自动换成别的模型继续 | 只在提供同一模型的账号和供应商之间自动切换，都不可用时返回错误，由用户决定是否在客户端里换模型 |
| 数据 | 云同步，正式版默认每天匿名上报一次使用情况，可关闭 | 只有本地备份，没有使用情况上报 |

## 架构

```mermaid
flowchart TB
    A["Agent 和其他客户端"]
    subgraph UI["管理入口"]
        direction LR
        T["<b>Tray</b><br/>原生快捷面板"] ~~~ W["<b>Web</b><br/>完整管理界面，在浏览器里打开"]
    end
    subgraph G["Core"]
        direction LR
        G1["<b>Access</b><br/>验证密钥与权限"] --> G2["<b>Route</b><br/>选账号、排队、换人"] --> G3["<b>Provider</b><br/>转换协议、签名"] --> G4["<b>Transport</b><br/>发送一次并接收回复"] --> G5["<b>Usage</b><br/>记录用量与费用"]
    end
    subgraph C["兼容层"]
        direction LR
        C1["旧配置与目录名"] ~~~ C2["插件的限额与报错"]
    end
    subgraph U["上游"]
        direction LR
        U1["API 密钥"] ~~~ U2["订阅账号"] ~~~ U3["本地模型"] ~~~ U4["供应商插件"]
    end
    A ==> G
    UI -->|"设置与状态"| G
    G ==> U
    G <-.-> C
```

- **Core**：网关和后台任务，每个进程只启动一次，不受页面和面板影响。`megapie serve` 可单独运行。
- **Tray**：菜单栏或系统托盘图标，带原生快捷面板，看路由、额度和用量。
- **Web**：完整管理界面，在默认浏览器里打开。`megapie web` 不需要托盘，可用于服务器。
- **兼容层**：`internal/legacy` 迁移 Magpie 的旧配置，`internal/plugin/compat` 统一插件的限额和报错。

## 我们做了什么

**移除**

| 范围 | 移除的功能 |
| --- | --- |
| 请求处理 | 提示词和图片打码、跨对话记忆、插件中间件、由网关代做的搜索和抓取 |
| 路由 | 组规则与分类器、速度优先和周期探测、混合模型组、全局备用模型、路由组的 AI 起草与分享 |
| 同步与上报 | 云同步、资源库跨设备同步、OpenTelemetry 导出、使用情况上报、应用自更新 |
| 界面 | 内嵌的 WebView 窗口（页面改在浏览器里打开）、终端界面、内置浏览器和聊天页、语音助手 Skydive、配置档案、提醒推送、自定义快捷键和背景图；界面语言只保留简体中文和英文 |
| 资源库 | 记忆、Hooks、环境变量、子代理、命令、规则、RTK、Bili、上下文模式、Pi 包、omp 插件，以及按项目管理 MCP |
| 供应商 | 七个中转站预设（仍可手动添加）、每日签到、推广位，以及只有命令行能设的选项：单个供应商的等待和暂停时长、列表刷新间隔、按规则自动加新模型、用量别名、上游模型名 |
| 平台与接入 | WSL 里的 Agent、Termux、Android、懒猫微服、网关密钥的 OIDC 换取、网关客户端证书 |

**重构**

- 供应商解释上游为什么拒绝，路由决定排队、重试还是换账号，发送层只收发一次。
- 候选规划、账号切换和重试判断各自独立。
- 模型列表和模型调用共用一套密钥授权规则。
- 图片、视频、语音、检索与聊天共用席位和每分钟限额。
- 费用按发出时的模型、账号和时间记录，以后改模型映射不影响旧账。
- 每个网关实例有自己的配置和服务，互不串用。
- 资源库各分区首次打开时才加载，关闭的分区不运行。

## 下载

[最新版](https://github.com/Megapie/Megapie/releases/latest)

| 系统 | 文件 |
| --- | --- |
| macOS 13 及以上 | `megapie-mac-arm64-*.zip`（Apple 芯片）或 `megapie-mac-amd64-*.zip`（Intel） |
| Windows | `megapie-windows-amd64.exe` 或 `megapie-windows-arm64.exe` |
| Linux | `megapie-linux-amd64-*.tar.gz` 或 `megapie-linux-arm64-*.tar.gz`。托盘需要 [GTK 4.14 及以上版本](https://github.com/egoist/mygo/blob/v1.0.0-beta.19/internal/linux/ffi.go#L1043-L1056) |

## 编译并运行

需要 Go 1.27.5、Make 和 POSIX Shell。

```sh
git clone https://github.com/Megapie/Megapie.git
cd Megapie
make cli
./megapie web --no-open
```

在浏览器里打开终端打印的链接，进入管理界面。链接带登录密钥，仅供自己使用。

`make build` 编译桌面版，`make app` 生成 macOS 的 `MegaPie.app`，[Dockerfile](Dockerfile) 用于容器部署。

## 与 Magpie 的关系

**不保证与 Magpie 兼容。** 首次启动会读取已有的 Magpie 配置，并询问是否迁移。带规则的旧路由组不会保留，切换前请先在 Magpie 里备份并退出它。

问题请报告到[本仓库的 Issues](https://github.com/Megapie/Megapie/issues)。

感谢 Magpie 的作者和贡献者。[MIT 许可证](LICENSE) · [第三方声明](THIRD_PARTY_NOTICES)
