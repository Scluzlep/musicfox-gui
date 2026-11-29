# MusicFox v1.1.1

零 Chromium / 零 WebView2 / 纯 Go 原生架构的网易云音乐客户端与首行贴顶桌面歌词。

## 分发版本

- **安装版（`MusicFox-v*-windows-amd64-Setup.exe`）**
  - 默认安装至 `%LOCALAPPDATA%\Programs\MusicFox`，自动移除 `portable.mode` 并创建安装目录下的 `cache\` 缓存目录，生成 `Uninstall.exe` 并注册 Windows「应用与功能」卸载入口。
  - 自动创建携带 `AppUserModelID (MusicFox)` 的开始菜单与桌面快捷方式，完整支持 Windows 系统媒体控制（SMTC）应用标识显示。
  - 配置与登录 Cookie 保存在 `%APPDATA%\musicfox-gui\`；支持静默命令行参数：`/S`（或 `--silent`）、`/D=<路径>`（或 `--dir=<路径>`）、`--uninstall`、`--no-register`。
- **便携版（`MusicFox-v*-windows-amd64-Portable.zip`）**
  - 解压至任意目录即可运行，内置 `portable.mode` 标记文件与空 `cache\` 目录。
  - 检测到同级目录存在 `portable.mode` 时，配置、Cookie 与队列数据保存于同级 `./data/`，音频缓存默认保存于同级 `./cache/`，不写入 `%APPDATA%` 或注册表。

## 程序组件

- **`MusicFox.exe`**：启动器（按需请求管理员权限，自动启动或接管后台核心并拉起主界面）。
- **`musicfox-core.exe`**：常驻后台音频与歌词服务，支持网易云扫码登录、歌单/专辑/歌手/云盘播放、纯 Go WASAPI 共享模式输出、Windows SMTC、全局热键及首行 `Y = 0` 防误触穿透桌面歌词。
- **`musicfox-ui.exe`**：基于 Gio Direct3D 11（支持 WARP 软渲染自动回退）的原生主界面，关闭窗口即释放界面内存，后台播放与桌面歌词不受影响。
- **`musicfox-ctl.exe`**：命令行控制工具。

## 主要功能与使用说明

- **`F12` 全屏环境时钟展示**：在主界面按 `F12`（或从沉浸播放页切换）进入全屏时钟与专辑封面环境展示模式，再次按 `F12` 或 `Esc` 退出。
- **自定义界面与桌面歌词字体**：在设置页可自由选择系统字体分别用于桌面歌词与主界面，并支持独立调整桌面歌词字号、宽度与字重。
- **桌面歌词描边设置**：支持开关桌面歌词文字描边，并可自定义描边宽度与颜色。
- **鼠标滚轮调节音量**：在底部播放栏音量区域或解锁状态的桌面歌词窗口上滚动鼠标滚轮即可快捷调节音量。
- **WASAPI 音频输出设置**：支持在设置页切换音频输出设备、开关音频增强（禁用增强时尝试以 `AUDCLNT_STREAMOPTIONS_RAW` 直通模式输出，失败时自动回退保障播放稳定），并实时检测空间音效与系统音量状态。

## 默认全局快捷键

| 快捷键 | 功能 |
| :--- | :--- |
| `Ctrl + Alt + P` | 播放 / 暂停 |
| `Ctrl + Alt + Left` | 上一首 |
| `Ctrl + Alt + Right` | 下一首 |
| `Ctrl + Alt + L` | 喜欢 / 取消喜欢 |
| `Ctrl + Alt + Shift + L` | 锁定 / 解锁桌面歌词 |
| `F12` | 主界面切换全屏环境时钟展示 |
