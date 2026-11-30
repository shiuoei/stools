# shortcut-capture → Go 迁移

来源：[xiaou66/shortcut-capture](https://github.com/xiaou66/shortcut-capture)，审阅提交 `1a4b93e3582a3bceee4e4348988d2b10c850653e`。原项目为 MIT 许可的 uTools/Electron 插件，本次重写使用 Go 1.27.3 / MyGo v0.10.0 原生 UI。许可证随应用置于 `resources/licenses/shortcut-capture.txt`。

## 功能映射

| 原项目能力 | STools 实现 |
| --- | --- |
| 截图、三秒延时截图 | 原生蒙层，截取鼠标所在屏幕；拖选区域，Enter 整屏，Esc 取消 |
| 截图并复制 / 保存 | 确认区域后复制图片，或打开系统保存对话框 |
| 图片 / Base64 输入 | 文件、剪贴板图片及 data URL 导入 |
| 矩形、椭圆、直线、箭头、画笔 | 原图像素坐标标注，窗口缩放不改变导出分辨率 |
| 文字、序号 | 工具栏填内容后点击放置；移动工具选中后拖动、更新文字或删除 |
| 橡皮 | 清除标注层，保留原图；可撤销 |
| 马赛克 | 对齐像素块并实色覆盖，避免原实现半透明覆盖暴露原像素 |
| 撤回、清屏 | 撤销/重做；墨迹清屏保留文字序号；全部清屏清除标注 |
| 拖动 | 系统标题栏移动主窗口，移动工具调整标注，贴图窗口可拖动 |
| 悬浮插件 | 直接创建原生置顶贴图，无需第二个插件 |
| OCR 插件跳转 | 接入本地 Tesseract，图片通过 stdin 输入，结果在页面显示 |
| 图床上传 | 保留 `base64`、`autoCopy=true`、可选 `bed` 的表单 POST 协议，连接 `127.0.0.1:<port>` |
| 上传后关闭 | 设置中启用，仅成功响应才关闭图片 |
| 工具显示 | 单独显示/隐藏标注工具，快捷键仍可使用 |
| 自定义快捷键 | 支持 `|` 多绑定、冲突检查及 Alt+R 录制 |
| 文件名格式 | 年月日时分秒、毫秒、随机字符串与 Unix 时间戳变量 |
| 自动居中、边框 | 控制贴图窗口，不向导出图像添加窗口边框 |
| 鼠标穿透 | 贴图按钮启用；Ctrl/Cmd+Shift+X 恢复。恢复键注册失败时禁用穿透 |

额外增加裁剪、标注删除和重做。uTools 跳转和 Electron IPC 被原生窗口与 Go 回调替代，未迁入原项目调试打印、自动 DevTools 或图片日志。

## 使用

1. 运行 `scripts/stools.ps1 dev`，打开「图像与屏幕」分类，启动「截图与标注」进入完整工作区。
2. 点击区域截图或按 Ctrl/Cmd+Shift+A。要截另一个屏幕，将鼠标移到该屏后按全局快捷键。
3. 框选完成后直接进入桌面上的选区快捷编辑，主窗口保持隐藏。下方图标栏提供标注、撤销/重做、贴图、保存、复制、取消和完成；靠近边缘时自动移动工具栏。点击标注工具展开颜色/线宽选项，文字工具填内容后点击图片放置。
4. 复制和保存保留编辑界面；点击完成或按 Enter 复制并结束，Esc 取消，Tab 隐藏/显示工具栏。贴图成功后结束快捷编辑。OCR、图床上传、保存并关闭和清屏位于更多菜单。结束后恢复主窗口。保存支持 PNG、JPG/JPEG，所有输出均来自原分辨率文档快照。
5. 截图设置配置热键、文件名和服务；全局键被占用会提示，截图按钮仍可使用。全局键留空可禁用。

常用键：1 移动、2 矩形、3 椭圆、4 直线、5 箭头、6 画笔、8 橡皮、9 马赛克、0 裁剪；Ctrl/Cmd+T 文字，Ctrl/Cmd+Y 序号，Ctrl/Cmd+Z 撤销，Ctrl/Cmd+Shift+Z 重做，Ctrl/Cmd+S 保存，Ctrl/Cmd+Shift+S 保存并关闭，Ctrl/Cmd+C 复制，Enter 或 Ctrl/Cmd+Shift+C 复制并关闭。输入框保持正常文本编辑行为。

## 外部服务

原项目自身没有 OCR 引擎，而是跳转到 uTools 的另一个 OCR 插件；图床也需要已有服务。本次保留该集成边界：

- OCR：填写 Tesseract 路径或从 PATH 查找。默认 `eng`；中文需安装 `chi_sim` 语言包并填 `chi_sim+eng`。缺少程序或语言包会提示，识别结果不进入日志或设置。
- 图床：启动兼容表单协议的本地服务，默认端口 4126，可设图床名。仅点击上传后发送当前图片；请求带取消和超时，不跟随重定向。服务响应在页面显示并可复制，远端图床行为由本地服务决定。

## 架构和数据

`internal/capture` 管理不可变原图、标注命令、共享点数据的撤销历史、裁剪、像素渲染、命名、导出及协议。快照可安全移交后台执行。`internal/screen` 隔离 OS 截屏；Windows 以 HMONITOR 查询物理边界，避免混合 DPI 坐标误用。Windows/Linux 使用固定版本的 `kbinani/screenshot`；macOS 调用系统 `screencapture`，保持无 cgo 构建。

`internal/desktop/capture*.go` 管理界面、手势、主题、操作代号与后台预览。`QuickCapture` 复用工作区的手势/渲染/快捷键，拥有独立状态和画布句柄。`internal/app/capture.go` 管理主窗口隐藏、透明原生选区窗口、剪贴板、文件对话框、热键、置顶窗口和退出清理。选区确认后同一原生窗口切换为透明背景的快捷编辑，释放整屏图像，只绘制选中图像及悬浮控件。文件/剪贴板/Base64 导入仍使用主窗口完整工作区。

确认区域后只把选中像素复制到编辑文档，选区外桌面不能通过撤销或恢复原图展开。默认不保存截图历史；只有主动保存、复制、OCR 或上传才输出数据。macOS 的系统命令短暂生成临时 PNG，读取后清理。

## 支持范围和验证

支持 PNG/JPEG/GIF 首帧/BMP/WebP 及其 Base64 data URL。SVG、HEIC 和原插件附带的窗口坐标片段不作为编辑格式/窗口位置导入。上限：32 MiB 文件、2400 万像素、500 项标注、100 步撤销、每笔 4096 点。文字优先使用系统中文字体，缺失时回退 Go 字体。

Windows GDI 有真实截屏冒烟检查，图像领域和界面有自动测试。Linux 依赖桌面会话、GTK 3 与截图权限，Wayland 需截图 portal；macOS 需允许屏幕录制。交叉编译不代替实际桌面验证。

```powershell
.\scripts\stools.ps1 check
.\scripts\stools.ps1 race
.\scripts\stools.ps1 preview
.\scripts\stools.ps1 native-smoke
.\scripts\stools.ps1 build
```

显式启用的真实截屏检查仅验证尺寸，不保存或输出屏幕像素：

```powershell
$env:STOOLS_SCREEN_SMOKE = '1'
go1.27.3 test ./internal/screen -run TestNativeCaptureSmoke -count=1
```

Windows 原生窗口测试在 `internal/app/native_windows_test.go`，通过 `e2e` 标签启用；独立进程隔离数据目录，生产构建不包含自动化插件。本机已通过真实区域拖选、Esc 取消、Base64 导入、置顶/关闭贴图及退出清理验证。测试驱动使用与原生窗口一致的 DIP 坐标，避免 Windows 跨进程坐标虚拟化造成重复缩放。
