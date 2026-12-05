# STools

使用 **Go 1.27.3 + MyGo v0.10.0 原生 UI** 的本地桌面工具箱，包含 JSON 格式化、截图与标注、文件分组、端口检测、报关单下载、明暗主题、异步任务、设置和日志。

「文本与数据 → JSON 格式化」支持格式化、压缩、独立校验、JSON 字符串转义和单层反转义。可选 2/4 空格或 Tab 缩进，以及递归键排序；默认保留字段顺序，排序保留重复键，所有转换保留数字精度。错误提示行、Unicode 字符列和字节位置；支持粘贴、空输入示例、结果复制和回填输入，以及行数/容量显示。Ctrl/Cmd+Enter 格式化。输入最多 1 MiB，格式化/压缩最多 256 层嵌套，缩进结果预估超过 16 MiB 时拒绝；内容只在内存中处理，不自动保存。

「文档与办公 → 报关单下载」支持 XLSX/CSV 文本编号导入、手动确认和 Windows 浏览器辅助、本地 PDF 只读核验、不抢焦点的进度窗、暂停/重试、显式快照恢复和 CSV 导出。认证由用户完成，真实账号/UKey 环境请先试一条。见 [使用说明](docs/customs-download.md)。

首页采用「左侧分类 + 右侧工具卡片」：顶部常用入口、关键词搜索、星标收藏与一键启动。`Ctrl/Cmd+K` 搜索，Enter 启动首项；收藏跨重启保存，常用次数只保留在当前会话。详见 [工具中心布局方案](docs/tool-launcher-design.md)。

「网络与连接 → 端口检测」整合单主机/网段 TCP 检测与 Windows 本机监听/连接查看。支持端口列表和区间、并发/限速、取消、结果搜索与排序、TXT/CSV 报告。监控采用串行快照，不推断远端进程；输入和结果不自动保存。主动检测首版为 IPv4 TCP，本机查询支持 Windows IPv4/IPv6。见 [实现方案与交付边界](docs/port-scan-reimplementation.md)。

「文件与目录 → 文件分组」支持按数量复制/移动到分组子目录，先预览再执行，重名不覆盖，可取消并查看真实结果。导出文件名清单属于预览/结果辅助操作，清空指定目录位于更多操作；只有一个工具入口。Windows 回收站由后台辅助进程处理，永久清空需单独选择和确认。见 [实现说明与原方案](docs/directory-toolkit-reimplementation.md)。

截图功能从 [xiaou66/shortcut-capture](https://github.com/xiaou66/shortcut-capture) 迁移为 Go 原生实现。在「图像与屏幕」分类启动「截图与标注」后选择区域截图，或 **Ctrl/Cmd+Shift+A** 截取鼠标所在屏幕的区域；框选后直接在桌面选区上通过悬浮工具栏标注、复制、保存。选区阶段 Enter 整屏；编辑阶段 Enter 复制并完成，Esc 取消。详见 [功能映射与使用说明](docs/shortcut-capture-migration.md)。

界面按 `app-shell-ui` 的 App Mode 构建：224px 分类导航、柔和画布、单一蓝色强调色、等高工作面板。这里使用原生 `ui.Theme` 承载设计令牌，不引入 HTML、CSS 或 WebView。[MyGo 官方文档](https://mygo.run/zh/docs)说明了两种 UI 形态及其运行条件。

开发版新增「图像与屏幕 → 屏幕录制」：Windows amd64 使用独立 Go 进程录制全屏、窗口或单屏区域，支持区域精调、声音设备选择和双路音量、5 秒电平检测、30/60 fps、三档画质、基础演示效果、倒计时、暂停/继续、MP4 核验和回放。开始即录制，停止后再保存；保存有进度并可取消，原录像保留且不覆盖已有文件。默认启用可选分片 MP4，异常结束后可手动选择文件、提取完整片段并完整解码核验；原文件不改动，末尾片段及断电未落盘内容不保证恢复。Ctrl+Shift+F9 暂停/继续，Ctrl+Shift+F10 停止。更多演示样式与其他平台仍在后续阶段。详见 [录屏使用说明](docs/screen-recording.md) 和 [完整方案与交付边界](docs/screen-recorder-reimplementation.md)。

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

脚本验证精确版本，同时设置子进程的 `PATH`、`GOROOT` 和 `GOTOOLCHAIN=local`，退出后恢复环境；不用修改全局 Go 安装。测试临时文件放在 `artifacts/_tmp`，避免 Windows 隔离临时目录影响重命名验证；产物目录通过独立模块标记排除在根模块检查之外。

```powershell
.\scripts\stools.ps1 check       # 格式、Go vet、MyGo vet、测试、编译
.\scripts\stools.ps1 race        # 并发检查，需要本机 GCC
.\scripts\stools.ps1 preview     # 导出工具页面的明暗主题 PNG
.\scripts\stools.ps1 native-smoke # Windows GDI 与打包应用的原生窗口验证
.\scripts\stools.ps1 recorder-smoke # 仅录制合成窗口，并验证 H.264/AAC 与独立进程
.\scripts\stools.ps1 recorder-soak -RecordingSeconds 120 # 延长受控录制并完整解码生成音视频
.\scripts\stools.ps1 build       # Windows 便携构建，跳过安装器
.\scripts\stools.ps1 build -Installer # 同时生成 Windows 安装器
.\scripts\stools.ps1 build -Output build/releases/0.7.0 # 原目录被占用时输出到独立目录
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
- 文本工具后台执行、单任务限制与 30 秒超时；文件和网络工作流使用独立会话，可取消，关闭后拒绝迟到结果。
- 单实例与重复启动聚焦；关闭主窗口退出，取消后台工作并收尾。
- 标准用户目录、开发版数据隔离、日志大小轮转。
- 无窗口 UI 交互测试、两种窗口尺寸的布局检查、设置/任务/日志测试。
- 区域/三秒延时截图、文件/剪贴板/Base64 导入、形状/文字/序号、马赛克与橡皮。
- 原图像素编辑、移动/删除、撤销/重做、裁剪、PNG/JPEG 保存和复制。
- 原生置顶贴图；开启穿透后 Ctrl/Cmd+Shift+X 恢复。截图热键、编辑热键与命名可配置。

## 数据与分发

打包版通过 MyGo 的 `PathUserData` 和 `PathLogs` 访问标准用户目录；Windows 通常为 `%APPDATA%\STools` 和其 `logs` 子目录。开发版使用 `STools Dev` 独立目录。设置文件为 `settings.json`；日志只记录生命周期、工具 ID、耗时和是否成功，不记录输入、结果、异常载荷和业务错误详情。

`mygo build` 生成图标、版本信息和平台清单；普通 `go build` 用于编译验证。`build` 命令生成 `build/windows-amd64/` 下的便携产物。需要安装器时运行 `scripts/stools.ps1 build -Installer`，MyGo 会获取 NSIS；可用 `-Output` 指定独立输出目录。便携分发需带齐主程序、`bin` 辅助程序和其他资源，解压后运行 `STools.exe`；偏好仍使用标准用户数据目录。macOS 签名和 dmg 在 Mac 上完成。Linux 原生 UI 运行依赖 GTK 3。

当前为 **0.7.0**。截图默认仅保留当前会话，保存、复制、OCR 与图床上传由用户主动触发。OCR 需本地 Tesseract，图床需兼容服务。macOS 截屏短暂使用临时 PNG，读取后删除。自动更新在渠道明确后配置公钥、发布源及 CI 私钥，再验证旧版升级。
