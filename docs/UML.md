# YouRun 项目 UML 简析

核对日期：2026-10-14。依据当前工作区源码，描述已实现的结构与行为；图中省略次要字段和平台细节。

YouRun 是本地项目与命令管理工具。桌面端以 **MyGo WebView + React 前端**为基础（`mygo-native` 已停止维护），同时提供非交互 CLI。应用数据存入 SQLite，每次执行由独立进程管理，界面与命令的生命周期分离。

| UML 视图 | 回答的问题 | 可编辑源文件 |
| --- | --- | --- |
| [用例图](#用例图) | 谁使用哪些能力？ | [use-cases.puml](diagrams/use-cases.puml) |
| [组件图](#组件图) | 模块如何分工？ | [components.puml](diagrams/components.puml) |
| [类图](#类图) | 项目、命令与执行如何关联？ | [domain.puml](diagrams/domain.puml) |
| [时序图](#时序图) | 一条命令如何启动、停止并同步？ | [execution-sequence.puml](diagrams/execution-sequence.puml) |
| [活动图](#活动图) | 发现和导入项目有哪些分支？ | [import-activity.puml](diagrams/import-activity.puml) |
| [状态图](#状态图) | 运行状态如何变化？ | [run-states.puml](diagrams/run-states.puml) |
| [部署图](#部署图) | 进程和存储部署在哪里？ | [deployment.puml](diagrams/deployment.puml) |
| [商店更新](#商店更新) | 检查、下载、安装与重启核对如何衔接？ | 本节 Mermaid |

## 用例图

桌面用户及其连线使用橙色，CLI 调用方及其连线使用青绿色；两类参与者分列左右。

![YouRun 用例图](diagrams/use-cases.svg)

用户通过桌面端管理项目、命令、启动按钮、命令集及运行记录；脚本或 Agent 通过 CLI 调用静态发现、搜索、启动已保存命令、停止与日志能力。CLI 不提供导入或保存定义的入口，也不接受任意命令文本；`start`、`run` 和 `dev` 均读取已保存命令。扫描仅产生候选，导入与保存通过桌面端完成，不会自动执行命令。（CLI 范围于 2026-10-16 复核。）

源码：[桌面入口](../frontend/src/app.tsx)、[CLI 入口](../cmd/manager/main.go)。

## 组件图

橙色表示桌面端组件与调用，青绿色表示 CLI 组件与调用，灰色表示共享核心与执行器之间的依赖。

![YouRun 组件图](diagrams/components.svg)

React 前端采用 View → ViewModel → Repository 分层，由 MyGo WebView 承载并复用 `desktop.Host`（`mygo-native` 原生端已停止维护，不再参与默认构建）。工作区服务负责命令定义、修订检查与运行历史同步；`engine.Client` 是进程内控制器。CLI 直接调用 Go 库，无需连接桌面 HTTP 服务。

React 前端通过 `/api/events` 和 `/api/log-events` 接收 SSE 快照、增量及日志；宿主将文件变化与执行器退出事件转换为重新读取已提交数据的信号。`SyncRuntime` 先通过只读查询比对观察游标与运行快照，快照未变时不开启写事务，避免无谓 WAL 写入与自触发事件。

源码：[React ViewModel](../frontend/src/viewmodels/workspace-view-model.ts)、[React Repository](../frontend/src/repositories/workspace-repository.ts)、[MyGo 宿主入口](../mygo/main.go)、[Host](../desktop/host.go)、[事件流](../desktop/events.go)、[工作区服务](../internal/workspace/service.go)。

## 类图

![YouRun 领域类图](diagrams/domain.svg)

项目聚合启动按钮，命令可不属于项目。按钮最多三个，可留空或绑定同项目的命令。`Execution` 保存一次提交的命令快照，`Run` 保存执行结果；命令修改或删除后，运行历史仍保留。图中的关联是领域关系，不表示数据库外键或级联删除。

`Project`、`Command`、`Run`、项目元数据与设置在 SQLite 中保存；按钮、字段及参数集合使用 JSON 列。运行中的事实来自执行文件，工作区服务将变化同步为数据库历史。定义保存采用修订号检查，React 保存队列合并未冲突字段，同字段冲突拒绝覆盖。

源码：[领域结构与校验](../internal/engine/model.go)、[表结构](../internal/database/tables.go)、[运行同步](../internal/database/runtime.go)、[元数据](../internal/projectmeta/store.go)、[字段合并](../frontend/src/models/workspace.ts)。

## 时序图

![YouRun 命令执行时序图](diagrams/execution-sequence.svg)

图示 React 启动已保存命令的主路径。界面先等待保存完成，服务端再读取命令并生成快照。控制器用运行 ID 去重、检查活动命令及并发上限，原子发布执行目录，启动当前程序的 `_execute` 模式。启动确认超时不代表任务未启动，应读取同一运行 ID 的状态。

停止请求写入 `stop.json`，由持有控制句柄的执行器终止进程组。命令的标准输出与错误直接写日志文件；执行器结束时写最终状态。宿主关闭不会隐式停止任务。

源码：[运行 ViewModel](../frontend/src/viewmodels/use-run-view-model.ts)、[快照转换](../internal/workspace/service.go)、[启动与停止](../internal/engine/client.go)、[执行器](../internal/engine/worker.go)、[日志事件](../desktop/events.go)。

## 活动图

![YouRun 项目导入活动图](diagrams/import-activity.svg)

图示 React 导入流程。发现模块按规则静态读取项目文件，限制扫描目录、读取量和候选数量。界面排除已保存命令，需复核的候选默认不勾选；用户确认后先保存定义，再保存目录与图标元数据。第二步失败时保留已保存的命令，可单独重试元数据，因此导入包含两个提交阶段。

源码：[发现规则](../internal/discovery/registry.go)、[扫描器](../internal/discovery/scan.go)、[预览接口](../desktop/discovery.go)、[导入界面](../frontend/src/project-import.tsx)、[导入保存](../frontend/src/viewmodels/use-workspace-view-model.ts)。

## 状态图

![YouRun 运行状态图](diagrams/run-states.svg)

图中采用对外的 `Run.status`，内部 `phase` 另有 `pending`、`preparing`、`waiting`、`executing`、`finished`。所以 `running` 也包含尚在准备或等待前次执行结束的阶段。

`unknown` 表示无法确认执行结果，不能据此断言命令已退出；停止和重放都会拒绝接管这类记录。`stopping` 也可能只是读取到了停止请求，任务若抢先自然结束，仍可能显示 `success` 或 `failed`。重放创建新的运行 ID，使用原快照及环境，等待前次结束后启动；旧记录不会回到 `running`。`handedOff` 仅保留历史兼容，当前执行器没有生成它的路径。

源码：[状态读取与重放](../internal/engine/client.go)、[执行状态写入](../internal/engine/worker.go)、[前端状态类型](../frontend/src/model.ts)。

## 部署图

![YouRun 本地部署图](diagrams/deployment.svg)

各 GUI 宿主与 CLI 共享同一用户的数据目录：优先使用 `COMMAND_MANAGER_HOME`，否则使用系统用户配置目录下的 `command-manager`。每个 GUI 宿主监听独立的 `127.0.0.1` 随机端口，普通 API 校验 Bearer token、Host 和 Origin。执行器不打开 SQLite，也不启动 HTTP 服务。

Windows 使用 Job Object，Unix 使用进程组管理命令树。执行器与命令均可独立于 GUI 存活，命令持有自己的日志文件句柄。当前执行器直接使用已安装程序，没有额外复制到数据目录的步骤。`applicationUpdatesEnabled = false` 继续关闭便携版更新；商店版独立使用下节的 Windows 更新服务。

源码：[数据目录](../internal/engine/storage.go)、[执行程序选择](../internal/engine/install.go)、[Windows 进程控制](../internal/engine/process_windows.go)、[Unix 进程控制](../internal/engine/process_unix.go)、[更新开关](../desktop/updates.go)。

## 商店更新

适用于 Windows MyGo WebView MSIX。用户在设置中检查、下载和安装更新，Windows 负责部署。安装前等待保存并检查草稿、任务与包占用。历史失联任务按 Windows Job 或进程身份复核。仍在运行的任务、其他包实例以及无法核实的占用会阻止安装。

```mermaid
sequenceDiagram
    actor U as 用户
    participant UI as React 更新面板
    participant H as desktop.updateManager
    participant G as storeupdate / 包级进程锁
    participant W as Windows StoreContext
    participant J as 安装记录与 Windows 包注册
    U->>UI: 检查更新
    UI->>H: POST updates/check
    H->>W: GetAppAndOptionalStorePackageUpdatesAsync
    W-->>H: 更新列表
    opt 商店已无更新
        H->>J: 清除失效的下载记录，保留待核对的安装记录
    end
    H-->>UI: available / current
    U->>UI: 下载更新
    UI->>H: POST updates/download
    H->>J: 读取当前包版本基线
    H->>W: RequestDownloadStorePackageUpdatesAsync
    W-->>H: 下载完成
    H->>J: 原子写 downloaded + 基线
    H-->>UI: downloaded
    U->>UI: 安装更新
    UI->>UI: 禁止编辑，等待保存，检查草稿
    UI->>H: POST updates/install
    H->>W: 重新查询更新列表
    H->>G: 独占包锁，限制新命令启动
    G->>G: 检查其他实例与执行器
    H->>H: 复查任务活动状态
    H->>J: 原子写 pending + 实际安装版本基线
    H->>W: RequestDownloadAndInstallStorePackageUpdatesAsync
    W->>U: 系统确认；可能重启应用
    alt 当前进程仍存活
        W-->>H: 终态结果
        H->>J: 核对实际注册的包版本
        H->>G: 恢复共享锁，允许新启动
    else 应用重新打开
        H->>J: 读取 pending，核对实际注册的包版本
    end
    J-->>H: 全部相关包版本提高 / 无法确认
    H-->>UI: installed / unverified
```

图中省略重复可用性查询与错误返回。所有 WinRT 对象调用均在窗口 UI 线程执行，等待、占用检查和记录写入在后台执行。安装失败或系统取消时恢复可重试的下载态；系统安装已开始后，本地超时不作为部署已终止的证据，也不提前释放安装锁。成功只以包版本提高为依据。

```mermaid
stateDiagram-v2
    [*] --> idle
    idle --> checking: 检查
    checking --> available: 有更新
    checking --> current: 无更新
    checking --> downloaded: 保留已有下载记录
    available --> downloading: 下载
    downloading --> downloaded: 完成并持久化
    checking --> cancelled: 取消
    downloading --> cancelled: 取消
    checking --> failed: 错误
    downloading --> failed: 错误
    failed --> checking: 重试
    cancelled --> checking: 重试
    current --> checking: 再次检查
    downloaded --> preparingInstall: 安装
    preparingInstall --> downloaded: 草稿、任务、占用或检查失败
    preparingInstall --> current: 商店已无更新
    preparingInstall --> installing: 独占锁与 pending 记录已就绪
    installing --> downloaded: 系统取消或明确失败
    installing --> verifying: 系统报告完成
    installing --> waitingStore: 等待超过五分钟
    waitingStore --> verifying: 系统报告完成
    waitingStore --> downloaded: 系统取消或明确失败
    installing --> unverified: 结果未知或重启后未确认
    unverified --> verifying: 核对安装结果
    unverified --> checking: 重新检查并重试
    verifying --> installed: 所有相关包版本提高
    verifying --> unverified: 版本未提高或无法读取
    installed --> checking: 再次检查
```

准备安装和等待 Windows 部署期间均可关闭窗口。Windows 接受安装请求后，关闭窗口会保留待核对记录，重开时按已注册包版本核对结果。窗口保持打开时，后台继续观察系统结果并持有安装锁。

设置中登记的商店版 MCP 通过包族执行别名按请求启动进程，空闲连接由 Windows PowerShell 保持。已有的旧版接入可在设置中选择“更新连接”，随后由 Agent 重新连接。直接运行的 `YouRun.exe mcp` 仍持有包锁。

启动时恢复下载或待核对状态。安装记录位于系统本地应用数据目录下 `YouRun/store/<包族名称 SHA-256>/installation.json`；包级锁不受 `COMMAND_MANAGER_HOME` 影响，以覆盖不同工作区的实例。当前 GUI 的 WebView2 子进程按进程树与创建时间识别；其他同包进程不被停止或替换。旧版本进程不参与锁协议时以系统进程快照复查，无法保证快照后旧版本不会自行启动。

源码：[界面](../frontend/src/updates.tsx)、[安装前保存](../frontend/src/app.tsx)、[状态与接口](../desktop/store_updates.go)、[WinRT 调用](../internal/storeupdate/store_windows.go)、[进程锁](../internal/storeupdate/guard.go)、[系统包与占用](../internal/storeupdate/packages_windows.go)、[持久化核对](../internal/storeupdate/record.go)。静态检查与构建不能替代实际商店授权、下载、部署和重启验收。

## 图表维护

`diagrams/` 同时保存 PlantUML 源文件和 SVG，Markdown 可直接显示图片。商店更新图直接维护本页 Mermaid 代码块。修改 `.puml` 后使用本地 PlantUML 重新生成。用例图和组件图使用 Graphviz 布局以控制间距与连线，其余源文件沿用内置 Smetana 布局。生成示例（在仓库根目录执行，将 JAR 路径替换为本机路径；`-testdot` 可检查 Graphviz 是否可用）：

```powershell
java '-Djava.awt.headless=true' -jar C:/tools/plantuml.jar -charset UTF-8 -tsvg docs/diagrams/*.puml
```
