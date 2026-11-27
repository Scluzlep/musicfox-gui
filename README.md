# MusicFox v1.0.0

零 Chromium / 零 WebView2 / 纯 Go 原生架构的网易云音乐客户端与首行贴顶桌面歌词。

## 程序组件

将构建产物置于同一目录，双击 `MusicFox.exe` 即可启动：

- **`MusicFox.exe`**：启动器（请求管理员权限，自动启动或接管后台核心并打开主界面）。
- **`musicfox-core.exe`**：常驻后台音频与歌词服务，支持网易云扫码登录、歌单/专辑/歌手/云盘播放、`beep/v2` 流式解码、Windows 系统媒体控制（SMTC）、全局热键及首行 `Y = 0` 防误触穿透桌面歌词。
- **`musicfox-ui.exe`**：基于 Gio Direct3D 11（支持 WARP 软渲染自动回退）的原生主界面，关闭窗口即退出释放界面内存，后台播放与桌面歌词不受影响。
- **`musicfox-ctl.exe`**：命令行控制工具。

## 默认全局快捷键

| 快捷键 | 功能 |
| :--- | :--- |
| `Ctrl + Alt + P` | 播放 / 暂停 |
| `Ctrl + Alt + Left` | 上一首 |
| `Ctrl + Alt + Right` | 下一首 |
| `Ctrl + Alt + L` | 喜欢 / 取消喜欢 |
| `Ctrl + Alt + Shift + L` | 锁定 / 解锁桌面歌词 |

> 配置与登录 Cookie 保存于 `%APPDATA%\musicfox-gui\`。可在设置页自定义外观、硬件加速、网络代理、音质与快捷键，或通过系统托盘菜单快速开关/锁定桌面歌词。
