<img src="internal/gui/tray/icon-256.png" width="88" alt="MegaPie">

# MegaPie

**fat bird lean code**

[简体中文](README.zh-CN.md)

MegaPie is a model manager that runs on your own computer. API keys, subscriptions and local models sit behind one gateway for Claude Code, Codex, other agents and compatible clients. It is a fork of [Magpie](https://github.com/yetone/magpie) that only manages models and rewrites the main path a request takes.

## Different choices from Magpie

| | Magpie | MegaPie |
| --- | --- | --- |
| Purpose | An all-in-one workspace for agents | A model manager for code, image, video and speech models |
| Routing | Many strategies and rules; a group can mix models | One model per group, with three strategies: quota first, in order, round robin |
| Model choice | Rules or a judging model can choose automatically | The model and effort the client asked for |
| Request content | Can mask it, and offers memory across conversations | Kept as sent wherever protocol conversion allows |
| When a provider fails | Can switch to a different model by itself and continue | Switches by itself only between accounts and providers of the same model, then returns the error; changing the model in the client is up to you |
| Data | Cloud sync; official builds send an anonymous daily usage report unless turned off | Local backups only, no usage reporting |

## Architecture

```mermaid
flowchart TB
    A["Agents and other clients"]
    subgraph UI["Manage it"]
        direction LR
        T["<b>Tray</b><br/>native quick panel"] ~~~ W["<b>Web</b><br/>full management, in your browser"]
    end
    subgraph G["Core"]
        direction LR
        G1["<b>Access</b><br/>checks keys and permissions"] --> G2["<b>Route</b><br/>picks accounts, queues, switches"] --> G3["<b>Provider</b><br/>converts protocols, signs"] --> G4["<b>Transport</b><br/>sends once, takes the reply"] --> G5["<b>Usage</b><br/>records usage and cost"]
    end
    subgraph C["Compatibility layer"]
        direction LR
        C1["Old settings and folder names"] ~~~ C2["Plugin limits and errors"]
    end
    subgraph U["Upstream"]
        direction LR
        U1["API keys"] ~~~ U2["Subscriptions"] ~~~ U3["Local models"] ~~~ U4["Provider plugins"]
    end
    A ==> G
    UI -->|"settings and status"| G
    G ==> U
    G <-.-> C
```

- **Core**: the gateway and its background work. It starts once per process and doesn't depend on a page or panel being open. `megapie serve` runs it alone.
- **Tray**: the menu bar or system tray icon, with a native quick panel for routing, allowances and usage.
- **Web**: the full management interface, opened in your default browser. `megapie web` needs no tray, so it also works on a server.
- **Compatibility layer**: `internal/legacy` migrates old Magpie settings, and `internal/plugin/compat` brings plugin limits and errors into common terms.

## What we changed

**Removed**

| Area | Removed |
| --- | --- |
| Requests | Prompt and image masking, memory across conversations, plugin middleware, web search and fetch done by the gateway |
| Routing | Group rules and classifiers, speed first and periodic probes, groups of mixed models, the global fallback model, AI drafting and sharing of groups |
| Sync and reporting | Cloud sync, Library sync between devices, OpenTelemetry export, usage reporting, self-updates |
| Interface | The embedded webview window (pages open in your browser instead), the terminal UI, the built-in browser and chat page, the Skydive voice assistant, profiles, alerts, custom shortcuts and background images; the interface is in English and Simplified Chinese only |
| Library | Memory, hooks, environment variables, subagents, commands, rules, RTK, Bili, context mode, Pi packages, omp plugins, and MCP servers per project |
| Providers | Seven relay presets (you can still add them by hand), daily check-ins, sponsor placements, and command-line-only options: the wait and rest lengths of one provider, its list refresh interval, exposing new models by rule, usage aliases, upstream model names |
| Platforms and access | Agents inside WSL, Termux, Android, LazyCat, OIDC exchange for gateway keys, gateway client certificates |

**Restructured**

- Providers explain why an upstream refused, routing decides whether to wait, retry or change accounts, and the transport sends once.
- Candidate planning, account switching and retry decisions are separate.
- Listing models and calling them use the same key rules.
- Image, video, speech and search requests share the seats and per-minute limits of chat.
- Costs are recorded with the model, account and time of sending, so changing a model mapping leaves past costs alone.
- Each gateway instance has its own configuration and services.
- Library sections load when first opened, and one that is off doesn't run.

## Download

[Latest release](https://github.com/Megapie/Megapie/releases/latest)

| System | File |
| --- | --- |
| macOS 13 or later | `megapie-mac-arm64-*.zip` (Apple silicon) or `megapie-mac-amd64-*.zip` (Intel) |
| Windows | `megapie-windows-amd64.exe` or `megapie-windows-arm64.exe` |
| Linux | `megapie-linux-amd64-*.tar.gz` or `megapie-linux-arm64-*.tar.gz`. The tray needs [GTK 4.14 or later](https://github.com/egoist/mygo/blob/v1.0.0-beta.19/internal/linux/ffi.go#L1043-L1056) |

## Build and run

You need Go 1.27.5, Make and a POSIX shell.

```sh
git clone https://github.com/Megapie/Megapie.git
cd Megapie
make cli
./megapie web --no-open
```

Open the link the terminal prints to manage MegaPie. It carries your sign-in key, so keep it to yourself.

`make build` builds the desktop version, `make app` creates `MegaPie.app` on macOS, and the [Dockerfile](Dockerfile) is for containers.

## Relationship to Magpie

**Compatibility with Magpie is not guaranteed.** On first start MegaPie reads existing Magpie settings and asks whether to migrate them. Old routing groups with rules are not kept, so back up in Magpie and quit it before switching.

Report problems in [this repository's issues](https://github.com/Megapie/Megapie/issues).

Thanks to Magpie's author and contributors. [MIT license](LICENSE) · [Third-party notices](THIRD_PARTY_NOTICES)
