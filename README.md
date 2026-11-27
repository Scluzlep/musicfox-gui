# Musicfox GUI

**零 Chromium / 零 WebView2 / 纯 Go 原生架构的网易云音乐轻量客户端 + 游戏级首行贴顶桌面歌词。**

## 架构特点

项目彻底拆分为前后端独立双进程，兼顾「打游戏时极致低占用」与「打开主界面时 Apple Music / YesPlayMusic 级质感」：

1. **`musicfox-core.exe`（常驻后台引擎 + 原生桌面歌词，内存约 20~35 MB）**
   - 纯 Go 音频流式解码（`beep/v2` MP3 / FLAC / OGG / WAV），集成 `go-musicfox/netease-music` 全套协议（扫码登录、搜索、歌单、**音乐云盘**、红心收藏、逐字 `YRC` 歌词）。
   - **首行 `Y = 0` 真贴屏幕顶边桌面歌词**：无工具栏占位、无悬停小锁，默认永久鼠标穿透且 `WS_EX_NOACTIVATE` 不抢无边框游戏焦点；支持负 Y 偏移微调以贴齐物理顶边，支持单行/双行切换与 `YRC` 逐字染色扫光。
   - **只能手动解锁**：仅可通过托盘右键菜单或专属组合键解锁拖动/滚轮调字号。
   - **游戏内全局热键（支持管理员模式突破 UIPI 隔离）**：支持 `RegisterHotKey` 全局控制，也提供可选的基于 `RawInput`（非 `WH_MOUSE_LL` 低级钩子）的贴顶歌词区三连击手势。
2. **`musicfox-ui.exe`（按需启动的 Direct3D11 原生图形界面，关闭窗口直接退出进程归零占用）**
   - 基于 `Gio UI`（Windows 下直连 `d3d11.dll`，无浏览器内核、无 CGO）。
   - 支持中文输入法搜单曲/歌单、我的歌单增删曲目、我喜欢的音乐、**音乐云盘**、扫码登录、以及带封面流体取色背景 + 弹簧缩放封面 + 逐字滚动可点击跳转的沉浸式播放页。
   - 点右上角 `✕` 关闭窗口后进程直接退出，Windows 即刻回收 100% 显存与界面内存，后台播放与顶部桌面歌词不受任何影响。
3. **`musicfox-ctl.exe`（CLI 命令行控制端）**
   - 直接对运行中的 `musicfox-core` 下发 `toggle` / `next` / `prev` / `like` / `unlock` / `cloud` / `play-cloud` / `search` / `status` 指令。

## 默认全局快捷键

| 快捷键 | 功能 |
| :--- | :--- |
| `Ctrl + Alt + P` | 播放 / 暂停 |
| `Ctrl + Alt + Left` | 上一曲 |
| `Ctrl + Alt + Right` | 下一曲 |
| `Ctrl + Alt + L` | 红心收藏 / 取消当前歌曲 |
| `Ctrl + Alt + Shift + L` | 锁定 / 解锁桌面歌词 |

> **游戏内热键提示**：若游戏以管理员权限运行（如带反作弊网游），右键系统托盘图标选择「**以管理员权限重启**」即可穿透 Windows UIPI 隔离；全屏游戏建议使用「无边框窗口模式」以保证桌面歌词真置顶显示。

## 使用说明

将构建产物 `musicfox-core.exe`、`musicfox-ui.exe`、`musicfox-ctl.exe` 放在同一目录即可：
- 双击 `musicfox-ui.exe` 启动主界面（若后台核心未运行会自动拉起）。
- 选好歌单或云盘音乐后直接关闭 `musicfox-ui.exe`，仅留 `musicfox-core.exe` 驻留托盘并显示顶部贴边歌词。
- 配置文件与 Cookie 保存于 `%APPDATA%\musicfox-gui\`。
