# STools

使用 **Go 1.27.3 + MyGo v0.10.0 原生 UI** 的本地桌面工具箱，包含 JSON 格式化、截图与标注、文件分组、端口检测、报关单下载、明暗主题、异步任务、设置和日志。

系统托盘提供打开主窗、区域截图、录屏入口、设置、检查更新与退出。新安装点击 × 默认隐藏到托盘，旧设置保留关闭即退出；可在设置中切换。隐藏后任务继续，真正退出时保留录像保存保护。左键托盘或再次启动可唤回窗口，右键选择“退出 STools”结束程序。详见 [托盘与后台运行](docs/tray.md)。

「文本与数据 → JSON 格式化」支持格式化、压缩、独立校验、JSON 字符串转义和单层反转义。可选 2/4 空格或 Tab 缩进，以及递归键排序；默认保留字段顺序，排序保留重复键，所有转换保留数字精度。错误提示行、Unicode 字符列和字节位置；支持粘贴、空输入示例、结果复制和回填输入，以及行数/容量显示。Ctrl/Cmd+Enter 格式化。输入最多 1 MiB，格式化/压缩最多 256 层嵌套，缩进结果预估超过 16 MiB 时拒绝；内容只在内存中处理，不自动保存。

「文档与办公 → 报关单下载」支持 XLSX/CSV 文本编号导入、手动确认和 Windows 浏览器辅助、本地 PDF 只读核验、不抢焦点的进度窗、暂停/重试、显式快照恢复和 CSV 导出。认证由用户完成，真实账号/UKey 环境请先试一条。见 [使用说明](docs/customs-download.md)。

首页采用「左侧分类 + 右侧工具卡片」：顶部常用入口、关键词搜索、星标收藏与一键启动。`Ctrl/Cmd+K` 搜索，Enter 启动首项；收藏跨重启保存，常用次数只保留在当前会话。详见 [工具中心布局方案](docs/tool-launcher-design.md)。

「网络与连接 → 端口检测」整合单主机/网段 TCP 检测与 Windows 本机监听/连接查看。支持端口列表和区间、并发/限速、取消、结果搜索与排序、TXT/CSV 报告。监控采用串行快照，不推断远端进程；输入和结果不自动保存。主动检测首版为 IPv4 TCP，本机查询支持 Windows IPv4/IPv6。见 [实现方案与交付边界](docs/port-scan-reimplementation.md)。

「文件与目录 → 文件分组」支持按数量复制/移动到分组子目录，先预览再执行，重名不覆盖，可取消并查看真实结果。导出文件名清单属于预览/结果辅助操作，清空指定目录位于更多操作；只有一个工具入口。Windows 回收站由后台辅助进程处理，永久清空需单独选择和确认。见 [实现说明与原方案](docs/directory-toolkit-reimplementation.md)。

截图功能从 [xiaou66/shortcut-capture](https://github.com/xiaou66/shortcut-capture) 迁移为 Go 原生实现。在「图像与屏幕」分类启动「截图与标注」后选择区域截图，或 **Ctrl/Cmd+Shift+A** 截取鼠标所在屏幕的区域；框选后可拖动内部移动选区、拖动边角缩放。选工具后范围固定，椭圆可单击放置或拖画，文字点击图片直接输入。输入时 Enter 确认、Shift+Enter 换行、Esc 取消输入。未框选时 Enter 截整屏，框选或标注后 Enter 复制并完成。详见 [功能映射与使用说明](docs/shortcut-capture-migration.md)。

界面按 `app-shell-ui` 的 App Mode 构建：224px 分类导航、柔和画布、单一蓝色强调色、等高工作面板。这里使用原生 `ui.Theme` 承载设计令牌，不引入 HTML、CSS 或 WebView。[MyGo 官方文档](https://mygo.run/zh/docs)说明了两种 UI 形态及其运行条件。

开发版新增「图像与屏幕 → 屏幕录制」：Windows amd64 使用独立 Go 进程录制全屏、窗口或单屏区域，支持区域精调、声音设备选择和双路音量、5 秒电平检测、30/60 fps、三档画质、基础演示效果、倒计时、暂停/继续、MP4 核验和回放。开始即录制，停止后再保存；保存有进度并可取消，原录像保留且不覆盖已有文件。默认启用可选分片 MP4，异常结束后可手动选择文件、提取完整片段并完整解码核验；原文件不改动，末尾片段及断电未落盘内容不保证恢复。Ctrl+Shift+F9 暂停/继续，Ctrl+Shift+F10 停止。更多演示样式与其他平台仍在后续阶段。详见 [录屏使用说明](docs/screen-recording.md) 和 [完整方案与交付边界](docs/screen-recorder-reimplementation.md)。

Windows x64 的「图像与屏幕 → 图片去背景」可直接从工具中心打开。选择、拖入或粘贴单张图片，点「去背景」后可选择独立主体、收紧边缘、联动缩放，并换成透明、白色或自定义底色。结果可复制或另存 PNG，纯色底还可保存 JPEG。首次处理优先使用本机已有组件或 EXE 旁的 `cutout-u2netp.zip`，缺少时可选择在线下载或导入离线包。「组件管理」支持预装、断点续传、校验、修复、回退和移除。图片只在本机处理。详见[使用说明与模型实测](docs/image-cutout-benchmark.md)。

## 开发

克隆仓库并安装固定的 Go SDK（先准备可运行的 Go 和 Git）：

```powershell
git clone git@github.com:shiuoei/stools.git
cd stools
go install golang.org/dl/go1.27.3@latest
go1.27.3 download
```

确保 Go 的 bin 目录位于 `PATH`，能运行 `go1.27.3`。MyGo SDK 和 CLI 都由 `go.mod` 固定，无需另行安装最新版。在项目根目录使用 PowerShell：

```powershell
.\scripts\stools.ps1 doctor
.\scripts\stools.ps1 dev
```

脚本验证精确版本，同时设置子进程的 `PATH`、`GOROOT` 和 `GOTOOLCHAIN=local`，退出后恢复环境；不用修改全局 Go 安装。构建、测试临时文件放在 `build/releases/_tmp`，Go/MyGo 缓存放在 `build/releases/_cache`，避免 Windows 隔离临时目录影响重命名验证；产物目录通过独立模块标记排除在根模块检查之外。

```powershell
.\scripts\stools.ps1 check       # 格式、Go vet、MyGo vet、测试、编译
.\scripts\stools.ps1 race        # 并发检查，需要本机 GCC
.\scripts\stools.ps1 preview     # 导出工具页面的明暗主题 PNG
.\scripts\stools.ps1 native-smoke # Windows GDI 与打包应用的原生窗口验证
.\scripts\stools.ps1 updater-smoke # 独立原生更新窗口、错误签名拒绝与程序不变验证
.\scripts\stools.ps1 tray-smoke # Windows 托盘、图标重建、隐藏恢复、菜单与退出验证
.\scripts\stools.ps1 recorder-smoke # 仅录制合成窗口，并验证 H.264/AAC 与独立进程
.\scripts\stools.ps1 recorder-soak -RecordingSeconds 120 # 延长受控录制并完整解码生成音视频
.\scripts\stools.ps1 build       # Windows 便携构建，跳过安装器
.\scripts\stools.ps1 build -Installer # 同时生成 Windows 安装器
.\scripts\stools.ps1 build -Output build/releases/0.10.0 # 原目录被占用时输出到独立目录
.\scripts\stools.ps1 cross -Platform linux/amd64
.\scripts\stools.ps1 cross -Platform darwin/arm64
```

在其他开发系统安装精确的 Go 1.27.3 SDK 后，可直接运行 `CGO_ENABLED=0 go test ./...`、`go tool mygo dev`。Windows 脚本面向当前 Windows amd64 开发机；其他系统使用原生命令。

Windows 的 `dev` 与 `build` 会先构建录屏辅助程序，再交给 MyGo 运行或打包。CI 的 Windows 打包步骤同样包含该程序；仅运行 `go tool mygo build` 前需自行生成对应平台资源。辅助程序与主程序共用 Go 1.27.3 和根模块依赖。

## 目录与边界

```text
main.go                     进程入口
mygo.json                   应用身份、版本、图标和打包入口
internal/
  app/                      依赖组装、单实例、窗口与退出生命周期
  desktop/                  导航、页面、原生组件与双主题令牌
  capture/                  图片文档、标注/裁剪/撤销、导入导出与服务协议
  screen/                   原生截屏的平台适配
    recording/              录屏辅助进程监督与 Windows 采集编码
  fileops/                  平台文件移动、回收站及不覆盖导出
  browserassist/            Windows 浏览器窗口与输入适配
  tabular/                  XLSX/CSV 编号导入与模板
  pdfcheck/                 本地 PDF 只读结构核验
  netstate/                 Windows 本机 TCP 表与进程身份适配
  tool/                     工具契约、注册表
    jsonfmt/                首个完整工具，纯 Go 业务逻辑
    directory/              文件分组计划与执行
    portscan/               有界 TCP 检测、结果与报告
    customs/                报关单下载计划与控制状态机
    recorder/               录屏计划、协议、选区与时间轴
  task/                     单任务并发限制、取消、超时、异常隔离
  settings/                 版本化偏好、校验、临时文件替换写入
  logging/                  slog JSON 文件日志与大小轮转
scripts/stools.ps1          固定 SDK 的日常命令
cmd/stools-recorder/        独立录屏辅助程序入口
docs/architecture.md        架构方案、决策与扩展路线
.github/workflows/ci.yml    三系统测试与 Windows 打包检查
resources/icon.png          官方模板应用图标，发布前换为产品图标
```

完整设计和新增工具步骤见 [架构方案](docs/architecture.md)。

## 已实现

- 工具箱、搜索与空状态、输入/结果工作区、设置、关于。
- JSON 格式化、压缩、校验、转义/反转义、自选缩进与递归键排序，保留数字精度和重复键；支持行列错误提示、粘贴与结果回填。
- 浅色、深色、跟随系统；保存偏好，不保存工具输入与结果。
- 设置页支持「开机自启」：登录系统后打开主窗口，可随时关闭或刷新系统实际状态。仅打包版可设置；Windows 使用当前用户启动项，无需管理员权限，移动便携版后需重新开启。
- MyGo 原生签名自动更新：启动 10 秒后检查、之后每天一次；关于页和托盘支持手动检查，提供更新说明、验签安装、跳过和稍后重启，可关闭自动检查。
- 文本工具后台执行、单任务限制与 30 秒超时；文件和网络工作流使用独立会话，可取消，关闭后拒绝迟到结果。
- 单实例与重复启动聚焦；关闭主窗口退出，取消后台工作并收尾。
- 标准用户目录、开发版数据隔离、日志大小轮转。
- 无窗口 UI 交互测试、两种窗口尺寸的布局检查、设置/任务/日志测试。
- 区域/三秒延时截图、文件/剪贴板/Base64 导入、形状/文字/序号、马赛克与橡皮。
- 原图像素编辑、移动/删除、撤销/重做、裁剪、PNG/JPEG 保存和复制。
- 原生置顶贴图；开启穿透后 Ctrl/Cmd+Shift+X 恢复。截图热键、编辑热键与命名可配置。

## 数据与分发

打包版通过 MyGo 的 `PathUserData` 和 `PathLogs` 访问标准用户目录；Windows 通常为 `%APPDATA%\STools` 和其 `logs` 子目录。开发版使用 `STools Dev` 独立目录。设置文件为 `settings.json`；日志只记录生命周期、工具 ID、耗时和是否成功，不记录输入、结果、异常载荷和业务错误详情。

`mygo build` 生成图标、版本信息和平台清单；普通 `go build` 用于编译验证。`build` 命令生成 `build/releases/<版本>/windows-amd64/` 下的便携产物。需要安装器时运行 `scripts/stools.ps1 build -Installer`，MyGo 会获取 NSIS；可用 `-Output` 指定 `build/releases` 内的独立输出目录，目录外路径及链接跳转会被拒绝。便携分发需带齐主程序、`bin` 辅助程序和其他资源，解压后运行 `STools.exe`；偏好仍使用标准用户数据目录。macOS 签名和 dmg 在 Mac 上完成。Linux 原生 UI 运行依赖 GTK 3。

当前为 **0.10.0**。截图默认仅保留当前会话，保存、复制、OCR 与图床上传由用户主动触发。Windows x64 可在「截图设置 → OCR 与图床」中安装 PP-OCRv6 Small 和 Tiny，支持原图选字，其他平台可用本地 Tesseract，图床需兼容服务。macOS 截屏短暂使用临时 PNG，读取后删除。自动更新已配置 GitHub 发布源和项目公钥，发布私钥仅由仓库外备份与 CI Secret 提供。

## 发布与签名自动更新

桌面版使用固定 MyGo v0.10.0 的 `plugins/updater/native` 原生更新窗口，无 WebView。启用自动检查时，启动 10 秒后检查，之后每 24 小时检查；关于页及托盘可手动打开更新窗口。窗口提供说明、安装、跳过和稍后提醒，使用内置 Ed25519 公钥验证归档或增量后安装，再提供重启。自动下载由用户在原生更新窗口中选择，默认不自动安装。当前应用界面和更新窗口均为简体中文，更新窗口语言在启动时固定。关闭主窗口按窗口偏好隐藏或退出；更新重启受到文件和录像保护拦截时，完成保护事项后请回更新窗口再次点击重启。

开发版不自动联网更新，手动入口会由原生窗口说明不可用原因；安装位置不可写时也不会自动更新。尚未包含签名更新器的旧版本，需要先手动安装一次新版，之后才能自动升级。

`mygo.json` 的 `updates` 声明 `github: shiuoei/stools`、`tagPrefix: v`、项目公钥、`changelog: RELEASES.md` 和最多 3 个增量基线。MyGo v0.10.0 对完整归档及增量包的 SHA-256 摘要做 Ed25519 签名；清单携带这些签名，清单 JSON 本身没有独立签名。运行时由 MyGo 验签，发布前另由 `cmd/stools-release` 检查签名、大小、版本和本仓库的下载 URL。

### 更新签名密钥

本项目公钥已配置在 `mygo.json`，私钥不入库、不写入构建目录或日志。本机专用密钥位于 `%APPDATA%\mygo\update-keys\stools\mygo-update.key`，公钥为同目录 `.pub` 文件；这类长期密钥是仓库外的安全配置，不属于构建产物。维护者应备份并长期复用同一私钥。新机器从受控备份恢复密钥，不能重新生成后直接替换公钥；丢失私钥后，原有客户端无法再接受新密钥签名的更新。

仅首次初始化全新密钥时运行 `./scripts/stools.ps1 keygen`，命令使用固定 SDK 和 MyGo，并拒绝覆盖已有文件。现有项目无需再次生成。

GitHub 仓库一次性设置：Settings → Secrets and variables → Actions → New repository secret，名称 `MYGO_UPDATER_PRIVATE_KEY`，值为与公钥匹配的 `mygo-update.key` 完整内容（一行 base64）。不要将私钥贴入 Issue、PR 或聊天。`GITHUB_TOKEN` 由 Actions 自动提供，仅发布作业授予 `contents: write`；若组织限制该权限，需要仓库管理员调整策略。

### 标签自动发布

发布前同步修改 `mygo.json` 的版本，并在 `CHANGELOG.md` 和 `RELEASES.md` 添加非空的对应版本章节。以下以 0.10.0 为例，将本次代码及工作流提交并推送后：

```powershell
git tag -a v0.10.0 -m "STools 0.10.0"
git push origin v0.10.0
```

`Release` 工作流依次校验标签和说明 → 三平台检查 → 校验签名 Secret 与公钥匹配 → 准备草稿 → 在 Windows runner 使用固定 MyGo `build -upload` 生成并上传签名更新 → 校验本地产物并补齐便携附件 → 清单最后上传 → 公开为 Latest。已经公开的版本拒绝覆盖；失败时保留草稿，可重跑失败作业。测试和预发布标签会被拒绝。

默认发布 Windows amd64，附件包含：

- `STools-0.10.0-windows-amd64.zip`：完整便携应用，只包含 MyGo 记录的运行文件。
- `stools-setup-0.10.0-amd64.exe`：当前用户 NSIS 安装包，安装到 `%LOCALAPPDATA%\Programs`，包含快捷方式和卸载入口。
- `stools-0.10.0-windows-amd64.tar.gz` 与 `update-windows-amd64.json`：签名完整归档及其清单。
- 可用时的 `stools-<旧版本>-to-0.10.0-windows-amd64.delta`：已验签的增量更新。
- `install.ps1`、`SHA256SUMS`，以及便携 ZIP 和安装器各自的 `.sha256`。

首个签名版本没有已发布的签名基线时只生成完整包；无法读取历史发布时也可能跳过增量。发布说明来自 `RELEASES.md` 对应章节。GitHub 自动生成的 Source code 是源码，安装用户应选择安装 EXE 或便携 ZIP。

### 本地签名构建

本地无需安装 `gh`，也无需上传即可验证。先准备与版本匹配的发布说明，设置私钥环境变量，构建和打包（下例版本为 0.10.0）：

```powershell
$previousKey = $env:MYGO_UPDATER_PRIVATE_KEY
try {
  $env:MYGO_UPDATER_PRIVATE_KEY = Get-Content "$env:APPDATA\mygo\update-keys\stools\mygo-update.key" -Raw
  ./scripts/stools.ps1 signing-check
  ./scripts/stools.ps1 build -Installer
  ./scripts/release.ps1 package -Tag v0.10.0
} finally {
  $env:MYGO_UPDATER_PRIVATE_KEY = $previousKey
}
```

应用、安装器及更新包位于 `build/releases/<版本>/windows-amd64`，发布附件位于该版本的 `assets`。`./scripts/stools.ps1 verify-updates` 可重新验签；缺私钥的普通验证构建仍可编译应用，但发布打包会拒绝缺失签名清单的产物。已有附件不覆盖。仅 Actions 发布流程使用 `-Upload`，它依赖已认证的 `gh`；本地验证不要加这个参数。

所有新增构建目录均限制在 `build/releases` 下：`<版本>/windows-amd64` 为完整应用和安装器，`<版本>/assets` 为上传附件，`_work` 为隔离源码副本，`_cache` 为缓存，`_tmp` 为临时文件，`_helpers` 为测试辅助程序，`previews` 为预览图。正式打包只修改隔离副本中的资源文件，不在源码目录生成辅助程序或 MyGo 资源文件。`dev` 会自动同步原始 Go 源码、配置和资源的修改、重命名与删除，由隔离工作区中的 MyGo 热重建。命令结束后自动清理本次源码副本；`./scripts/stools.ps1 clean` 只回收带有归属标记且未被占用的遗留工作区，跳过正在运行的工作区、未标记的旧目录、缓存及发布产物。

每次 Windows 构建会记录实际输出目录、完成状态和产物 SHA-256。发布脚本默认使用该版本最近一次构建的目录，所以 `./scripts/stools.ps1 build -Installer -Output build/releases/custom/0.10.0` 后，直接运行 `./scripts/release.ps1 package -Tag v0.10.0` 即可在该自定义目录的 `assets` 中生成附件；也可显式传入相同的 `-Output`。最新构建失败或未完成、产物内容变化或出现额外文件时拒绝打包。已有发布附件仍不会覆盖。
