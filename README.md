# MusicFox v3.2.0

零 Chromium / 零 WebView2 / 原生 Go 架构的网易云音乐客户端与首行贴顶桌面歌词，全面支持 **Windows (`amd64`)**、**Linux (`amd64` / `arm64`)**、**macOS (`arm64` / `amd64`)** 与 **Android Phone & Pad (`arm64-v8a` / `armeabi-v7a` / `x86` / `x86_64`)** 四端发布。

## v3.2.0 核心亮点

- **全平台原生 BASS + BASSFLAC 音频引擎（大幅降低 Go PCM 轮询开销）**：
  - 集成官方 Un4seen **BASS 2.4** 与 **BASSFLAC 2.4** 原生解码与播放管线（macOS `arm64/amd64` `Contents/Frameworks/`、Windows `amd64` `CGO_ENABLED=0` `lib\`、Linux `amd64/arm64` `lib/` 或 `.deb` `/usr/lib/musicfox/`、Android 四架构 `16KB` 对齐 `jniLibs/`）。
  - 播放缓冲与解码下沉至原生 C 线程（`2s` 原生播放缓冲 + `5s` 渐进式流缓冲 + `256 KiB` 异步文件预读），实时混音器不依赖 Go 调度，显著降低 Go 调度抖动导致的卡顿风险；macOS/Linux/Android 的渐进式文件读取与响度 DSP 均为纯 C 实现，Windows（`CGO_ENABLED=0`）使用原生 WASAPI 与 `BASS_ATTRIB_VOLDSP`，仅在渐进式缓存未命中时由 BASS 后台 `STREAMFILE_BUFFER` 线程通过 Go 回调读取压缩数据。
  - **纯私密应用内加载**：仅从应用私有目录加载官方库（编译期校验固定 SHA-256），不搜索全局 `PATH` / `LD_LIBRARY_PATH` / `DYLD_LIBRARY_PATH`。
  - **单请求渐进式流式播放与无感回退**：缓存未命中时通过单一 HTTP 请求直接向 BASS `STREAMFILE_BUFFER` 供给数据，支持中断/切歌即时唤醒、Seek 与下载完成后直切本地文件；若库不可用、遇到非常规格式或自定义设备模式不匹配，自动在已打开流上回退至传统引擎（不重复请求）。
  - **音频引擎模式可切换**：设置页「声音与输出 → 音频引擎」支持 `自动`（默认优先 BASS）/ `BASS` / `传统引擎` 切换，保留完整 Metal 全屏修复、响度均衡、进度时钟、取消/试听判定与设备切换行为。
  - **第三方声明**：分发包内附 `THIRD_PARTY_NOTICES.txt`（BASS / BASSFLAC 仅限非商业免费使用，商业用途需联系 Un4seen Developments 授权）。

## v3.1.4 核心亮点

- **全平台高负载音频卡顿治理（P0 / P1）**：
  - 按 `QueueVer` 缓存与去重托盘/壳层状态同步，消除逐字歌词 25 Hz 广播时对完整播放队列的高频重复复制与分配；
  - **Windows WASAPI**：音频渲染线程接入 MMCSS `"Pro Audio"`（高优先级），缓冲提升至 `150ms`，并将默认设备变更检测移至独立后台线程，彻底消除渲染线程中的同步 COM 查询阻塞；
  - **macOS CoreAudio**：音频供给线程绑定 OS 线程并提升至 `QOS_CLASS_USER_INTERACTIVE`，对环形缓冲执行页对齐预触碰与 `mlock`；关闭桌面歌词/菜单栏歌词时跳过无效 cgo/ObjC 调用与绘制；
  - **全平台 PCM 与响度策略**：后台响度分析增加协作式让出限速（支持取消即时中止），PCM 环形缓冲扩至 6 秒并采用 `125ms -> 250ms -> 500ms` 自适应重缓冲，同时补充锁等待、供给间隔与解码耗时诊断日志。
- **包含 macOS 全屏 Metal 与 HAL 稳定性修复**：合入 `53da068` / `3958871` / `c4a9799`，隔离 HAL 属性轮询、同步 Adreno/UniXNU 全屏 Metal 渲染并统一使用 Metal 呈递全屏帧。

## v3.1.3 核心亮点

- macOS 改用原生 CoreAudio 输出，启动时读取默认设备采样率，播放中跟随系统默认设备和采样率变化。
- 增加输出和 PCM 缓冲欠载日志，减少系统媒体中心重复更新。

## v3.1.2 核心亮点

- **修复 macOS 15/26/27 中文缺字**：增加字库可渲染轮廓校验（自动拒绝仅含 Apple 私有 `hvgl` 轮廓表的 `PingFangUI.ttc`），默认优先加载标准轮廓 `Hiragino Sans GB.ttc`（`CFF `）与 `STHeiti`（`glyf`）。
- **适配 macOS 系统原生红黄绿窗口按钮**：保持 `FullSizeContentView` 透明标题栏与隐藏标题文本，保留原生关闭/最小化/缩放按钮并移除标题栏分隔线；同步窗口 `NSAppearance` 适配深浅色模式与播放页；主界面与播放页顶栏左侧预留安全区（全屏自动收起），并隐藏右上角 Windows 风格窗口按钮与直角外框。

## v3.1.1 核心亮点

- **修复 macOS `musicfox-ui` 启动主线程死锁**：将 `AppKitViewEvent` / `ConfigEvent` 窗口配置、位置恢复与状态查询从 `dispatch_sync(dispatch_get_main_queue())` 全部改为异步 `dispatch_async` 与 `NSWindow` 通知驱动的内存缓存（消除 Gio `gio_createWindow` 与 Go UI 协程互等死锁），同时为 Unix/macOS `StartDetached` 增加 `Setsid: true` 进程组隔离。
- **macOS 26/27 Liquid Glass 应用图标（浅色 / 深色 / 透明 / 色调）**：新增 `assets/macos/AppIcon.icon` 分层图标包并在 CI 使用 Xcode 26 `actool` 编译 `Contents/Resources/Assets.car`（保留 `AppIcon.icns` 兜底兼容 macOS 13–15）。
- **macOS 原生顶部菜单栏模板图标**：新增透明底单色 `assets/musicfox_menubar.png` 并启用 `NSImage.template = YES`，自动适配深/浅色菜单栏。

## v3.1.0 核心亮点

- **macOS 原生桌面端（Apple Silicon `darwin-arm64` 与 Intel `darwin-amd64`）**：基于 Gio Metal 原生渲染、CoreAudio（`oto/v3`）音频输出与 CoreText 系统 CJK 字体加载（自动探测 `PingFang SC` / `Hiragino Sans GB` / `STHeiti` 等系统字体），支持无边框窗口与自定义标题栏、深色模式与系统强调色同步、窗口位置记忆及原生 `NSOpenPanel` 目录选择。
- **macOS 菜单栏托盘、菜单栏歌词与桌面悬浮歌词**：顶部 `NSStatusItem` 原生状态栏托盘与可独立开关的实时菜单栏歌词（设置 → 桌面歌词 → 菜单栏歌词宽度，默认自适应至 210 pt，也可输入 40–600 pt 的固定宽度并按回车或点“应用”。两种模式下长句都会自动滚动，短句保持静止）；无边框透明 `NSPanel` 桌面悬浮歌词（CoreText/CoreGraphics 描边与逐字高亮扫光，兼容多桌面与全屏辅助空间，支持锁定穿透与解锁拖拽/滚轮调字号）。
- **macOS 系统集成与应用内更新**：接入 `MPNowPlayingInfoCenter` + `MPRemoteCommandCenter` 媒体控制与耳机播控、Carbon `RegisterEventHotKey` 全局快捷键、CoreAudio 输出设备枚举与系统声音设置跳转、`LaunchAgents` 开机自启、Homebrew `ffmpeg` 解码兜底探测（`/opt/homebrew/bin/ffmpeg`、`/usr/local/bin/ffmpeg`），以及 `.dmg` / `.tar.gz` 应用内更新（支持可写 `.app` 包安全原子替换）。
- **Go 工具链升级至 `1.27.5`**：同步升级 `go.mod`、`third_party/gioui/go.mod` 与 CI 构建环境。

> **macOS 首次打开提示**：默认分发包采用 ad-hoc 签名。拖入 `/Applications` 后首次打开如遇「已损坏」或「无法验证开发者」提示，请在终端执行以下命令移除隔离属性：
> ```bash
> sudo xattr -r -d com.apple.quarantine /Applications/MusicFox.app
> ```

## v3.0.6 核心亮点

- 依赖同步：`github.com/go-musicfox/netease-music: v1.7.0 -> v1.7.2`

## v3.0.5 核心亮点

- **听歌统计上报与「最近播放」**：接入网易云 `weapi/feedback/weblog` 播放开始（`startplay`）与结束（`playend` / `ui` / `interrupt` / `exception`）上报，精确累计实际播放时长（暂停不计入，切歌不足 5 秒过滤），并在「音乐库」新增「最近播放」标签页（支持一键播放全部与桌面/移动端共享行交互）。
- **收藏他人歌单、心动模式与私人 FM 垃圾桶**：歌单详情支持收藏/取消收藏他人歌单；「我喜欢的音乐」卡片与详情页新增「心动模式」（`playmode/intelligence/list`）；首页私人 FM 卡片与桌面/移动端播放页新增垃圾桶按钮（`radio/trash/add`），点击后上报并自动切到下一首。
- **登录态自动刷新**：启动时及运行期间每 6 小时自动调用 `login/token/refresh` 续期 Cookie，降低长时间使用掉登录概率。

## v3.0.4 核心亮点

- **识别 ID3v2 包裹的 ASF / WMAv2、Opus 与 APE 套壳音频**：穿透前置 `ID3v2` 标签精确匹配真实载荷魔数（包括酷我等来源伪装为 `.mp3` 扩展名的 ASF/WMAv2 文件，如云盘 `Liangmenpai`），避免误入 MP3 解码器触发 `is_pos was too big` 错误，并将 `.wma` / `.asf` / `.opus` / `.ape` 纳入可播放类型与缓存索引管理。
- **Windows 原生 Media Foundation 解码引擎（纯 Go / `CGO_ENABLED=0`）**：零外部依赖调用 `mfplat.dll` 与 `mfreadwrite.dll` 对 WMAv2 等格式进行内存流解封装与 PCM 解码，完整支持进度条 `Seek`、时长解析及响应式响度分析。
- **跨平台可选 `ffmpeg` 兜底与主备无缝衔接**：主解码器遇到伪装扩展名或非常规编码失败时自动在可回绕流上重新探测真实格式并切换至平台解码器或可选 `ffmpeg`（Windows 下隐藏控制台窗口），自动清理临时解码文件。

## v3.0.3 核心亮点

- **彻底解决自动下一曲卡死与按钮切歌无响应**：将 `PreparePlayAtAsync` 的旧流与音频设备清理移出全局 `coreService.mu` 锁，并在 `SeekMs` 停环切换前接入 `seekHoldStreamer` 防止误触发结束回调；修复 `asyncPCMBuffer.fillLoop` 提前/异常退出时未置位 `eof` 导致无限输出静音的问题。
- **Windows 游戏场景 WASAPI 假死自恢复**：`wasapiSink.runLoop` 新增播放态感知与连续 `WAIT_TIMEOUT` 超时检测恢复机制，扩展识别 `AUDCLNT_E_DEVICE_IN_USE` / `AUDCLNT_E_SERVICE_NOT_RUNNING` 错误并自动重建 WASAPI 流，避免全屏游戏、空间音效或音频设备抢占后播放停摆。
- **坏源自动跳过与曲目尾部脏字节容错**：针对曲目播放至末尾（≥95% 或剩余 ≤3 秒）出现的尾部解码异常（如 `flac: invalid sync-code`）按正常播完顺畅衔接下一曲并清理异常缓存；对无法播放曲目新增带连续失败上限保护（最多连跳 5 首）的自动跳过与高音质解码失败自动降级 `standard` 重试。
- **修复带 ID3v2 / 假同步头云盘曲目解码失败（`only layer3 (want 1; got 3)`）**：新增多层 `ID3v2` 剥离与真实负载魔数探测（兼容 ID3v2 包裹的 FLAC / M4A / AAC / OGG / WAV 及准确偏移 `Seek`），并对 MP3 引入真 Layer III 双帧同步定位器，跳过 `0xFF 0xFE` UTF-16 BOM 等假同步字节。

## v3.0.2 核心亮点

- **全平台纯 Go `.m4a` / `.aac` 原生解码**：基于纯 Go 的 `go-m4a` 与 `go-aac` 解复用和 AAC-LC 音频解码引擎（保持 Windows `CGO_ENABLED=0` 零外部依赖，兼容缓存与 Seek/响度分析），彻底打通云盘用户上传 `.m4a` / `.aac` 文件播放。
- **音乐云盘实时搜索与全量自动分页**：云盘页新增桌面与移动端响应式搜索栏，支持按歌名、歌手、专辑、上传文件名及全拼 / 拼音首字母过滤（支持 `Ctrl+F`、`Esc`、移动端 `Back` 手势与定位当前一键清筛选），并在后台自动续拉全部云盘分页。
- **云盘关联与无版权曲目智能兜底播放**：修复 `player/url/v1` 缺失 `os=pc` Cookie 与 30 秒试听提前拦截，补全 EAPI / 云盘下载（`/eapi/cloud/dowonload`）等多重回退链；当歌单、我喜欢或搜索中的无版权/试听曲目已存在于音乐云盘时，自动按 ID 及归一化歌名+歌手匹配云盘音源播放。

## v3.0.1 核心亮点

- **Android 原生 AAudio 音乐低抖动音频链路**：绕过通用低延迟混音通道，改用 `AAUDIO_USAGE_MEDIA` + `AAUDIO_CONTENT_TYPE_MUSIC` + `AAUDIO_PERFORMANCE_MODE_NONE` 原生 `float32` 立体声输出与 C11 无锁 SPSC 环形缓冲（~500ms 抗抖动 + ~300ms 硬件缓冲），按 `AudioManager.PROPERTY_OUTPUT_SAMPLE_RATE` 对齐硬件原生采样率并自动重建断连设备（蓝牙/USB-C 耳机切换）。
- **Android 真正全屏 Edge-to-Edge 播放详情页与 `20:9` 竖屏比例优化**：配置完全透明状态栏与手势导航栏、`LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES`、自适应亮/暗系统图标亮度及物理屏幕 Full-Bleed 背景延展；优化竖屏封面尺寸与底部安全间距，移除播放页多余桌面歌词按钮，支持封面 ⇄ 全屏歌词双向轻点切换（滑动滚动不误触）。
- **移动端排版对齐、加宽搜索栏与 140ms 顺滑抽屉收起**：修复多处 `Constraints.Min.Y` 透传造成的图标/文字纵轴错位；精简移动顶栏左侧文字，显著加宽搜索胶囊；将播放列表与底部弹层关闭动画加速至 140ms 并立即释放遮罩触控拦截。
- **三合一原生登录体验（验证码 / 密码 / 扫码）**：新增手机号区号+短信验证码（60 秒冷却倒计时）与手机号/邮箱密码登录，移动端默认优先展示验证码登录，桌面端默认展示扫码登录，切换离场自动停止扫码轮询并清理敏感输入状态。

## v3.0.0 核心亮点

- **三端统一品牌视觉徽标**：全新「网易云红渐变底色 + 唱片音符旋涡 + Fox 几何狐狸耳尾」矢量标志，覆盖 Windows 多分辨率 `.ico` / PE `.syso` 资源、Linux `hicolor` PNG / `.desktop` / X11 `_NET_WM_ICON` / SNI 托盘、Android 自适应图标与通知栏纯白单色小图标，以及应用内顶栏与设置页品牌标识。
- **Linux 桌面完整适配（`amd64` / `arm64`）**：原生 X11 / Wayland (`wlr-layer-shell` + XDG GlobalShortcuts Portal + X11 热键) 桌面歌词与全局快捷键、`MPRIS2` 媒体控制、`StatusNotifierItem` (SNI) 系统托盘菜单、ALSA/PulseAudio 音频输出，提供 `.deb` 安装包与绿色免安装 `.tar.gz`（支持安全自更新替换）。
- **Android 全架构适配与系统集成（`com.scluzlep.musicfox`）**：提供 `arm64-v8a`、`armeabi-v7a`、`x86`、`x86_64` 与 `universal` 共 5 枚签名 APK（全部通过 NDK r28 `16KB` ELF 页对齐与 `zipalign -P 16` + APK v2/v3 签名校验）；内置 `MediaPlayback` 前台服务与 `MediaSessionCompat` 锁屏播控、`AudioFocus` 焦点与耳机拔出自动暂停、`WindowManager` 系统悬浮窗歌词，及 `FileProvider` 应用内安全更新安装。
- **Android 手机竖屏 & 平板横屏响应式界面**：宽屏平板 (`>= 600dp`) 延续桌面级双栏沉浸播放与侧边歌单体验，窄屏手机 (`< 600dp`) 自动切换移动端五标签底栏、悬浮 MiniPlay 条（含实时进度线）、竖屏沉浸播放页（封面/全屏歌词一键切换）、触控友好底部弹窗与智能 `Back` 手势层级返回（根页面放行退至后台保活）。

## v2.2.2 修复亮点

- **矢量图标掩码步长修复**：修复分层自绘表面 `dibSurface.ensureIconMask` 因 `SubImage` 步长（`Stride`）未对齐宽度的底层缺陷，彻底解决 Mini 模式与托盘右键卡片矢量图标被垂直压扁错位的问题，并在单测中加入 25 枚图标纵向跨度回归校验。
- **纯净单体 Mini 模式与样式打磨**：移除底部断开且缩进的突出副条，将 Mini 模式精简为纯粹四边对齐的 `336×54dp` 单体圆角卡片（未悬停时第二行自动显示实时单行歌词，无歌词时回落歌手名；播放队列抽屉同步对齐 `336dp` 等宽）；同时将悬停居中播放按钮调整为更克制的细描边空心圆环样式。

## v2.2.1 修复亮点

- **窗口四角 L 型缩放热区优化**：新增按 DPI 缩放的 `~18dp` L 型窗口四角缩放热区，显著改善角落斜向等比缩放极难触发的问题，同时保留四边缩放拖拽并确保右上角窗口按钮交互不受影响。
- **真实滚动输入判定与全屏顶部栏防误唤醒**：播放详情页歌词区与列表自动隐藏滚动条切换至基于真实 `ScrollDelta` / 拖拽输入的判定，彻底修复自动滚词弹簧收尾或换行重排时误闪现右侧滚动条并唤醒全屏顶部栏的问题。
- **流式下载响度缓存竞态修复**：修复快速或小体积流式下载在完成配置前触发 EOF 导致响度缓存写入被跳过的竞态问题，确保响度分析结果与试听/完整缓存状态稳定落盘。

## v2.2.0 核心亮点

- **Core 原生分层透明 Mini 模式**：主界面顶栏与播放详情页新增 `◱` 入口，可在关闭/隐藏主界面时由 Core 原生维持分层透明 Mini 浮窗（顶部播控条 + 底部半透明贴合歌词条），支持封面异步加载、悬停播控、红心、独立音量胶囊及可滚动半透明即将播放队列抽屉，并在切回完整模式或关闭至托盘时自动衔接。
- **网易云风格深色圆角托盘右键菜单**：替换原生系统托盘菜单为深色圆角自绘弹出卡片，支持按需悬停/点击/滚轮展开的独立音量控制条（点击喇叭快捷静音）、播放模式二级浮层、Mini/完整模式切换、桌面歌词开关与锁定控制、直达设置页（`--route=settings`）及退出控制。
- **响度均衡（Loudness Normalization）**：优先解析接口返回曲目 `gain`/`peak`，并对本地缓存曲目在后台按 ITU-R BS.1770 标准分析并持久化至 `loudness.json`；内置防破音峰值限幅与软削波保护，并在设置页支持播放中实时开关。
- **桌面歌词快捷显隐与单击锁定**：新增全局热键 `Ctrl+Alt+D`（支持在设置页自定义/清除冲突）一键切换桌面歌词显隐；未锁定状态下直接单击桌面歌词窗口即可快速锁定（拖拽位移或边角缩放不触发误锁）。
- **播放详情页交互与高分屏全屏修复**：播放详情页音量浮层改用下方空间自适应的横向胶囊（空间不足时自动向上翻转）；切歌或歌词更新时自动将播放页歌词列表复位至顶部；修复高分屏 DPI 缩放下进入/退出全屏导致窗口尺寸或位置还原异常的问题。

## v2.1.0 核心亮点

- **主界面窗口位置与最大化状态持久化**：独立存储至 `ui_window.json`（不与 Core 竞态写入 `config.json`），启动时在显示前按多屏 DPI、工作区边界及断屏回退精准还原上次关闭前的窗口位置、尺寸与最大化状态，全屏或最小化期间不覆写正常窗口坐标。
- **Core 播放进度记忆与续播**：暂停、Seek、每 10 秒定期检查点以及关闭/注销/信号退出前原子落盘当前歌曲 `position_ms` 与 `track_id`；重启后界面、SMTC 与桌面歌词直接停驻在上次进度，空载状态下仍支持拖拽进度条微调，点击播放直接从保存进度加载解码续播。
- **全屏隐藏桌面歌词锁定状态与坐标完整保留**：进入全屏隐藏桌面歌词前同时记录启用状态与锁定状态，离开全屏或关闭窗口时精确恢复原先的开启与锁定/解锁状态及自定义 `X/Y/Width` 坐标（含拖拽中进入全屏的场景保护）。

## v2.0.9 核心亮点

- **Go 1.27.4 工具链与上游依赖同步**：全量切换并声明 Go `1.27.4` 编译，同步升级上游核心库 `github.com/go-musicfox/netease-music` 至 `v1.7.0`（支持新版 `xeapi/neapi` 传输与接口）及 `UnblockNeteaseMusic` 至 `v0.1.7`。
- **最小化延迟归还闲置内存**：窗口最小化 2 秒后若仍处于最小化状态，后台自动调用一次 `debug.FreeOSMemory()` 将闲置堆内存归还系统，同时保留字体与页面缓存以保证秒级恢复。
- **GitHub Actions 自动追踪上游更新与发版**：新增定时工作流，自动检测 `go-musicfox` 上游依赖更新、执行全量校验后按最后一位递增版本号（`2.0.9 -> 2.0.10 -> 2.0.11 ...`）并自动构建发布 Release。

## v2.0.8 核心亮点

- **UI 与 Core GC 堆空间扩容调优**：将界面进程 `GOGC` 调高至 `600`（配合 `384 MiB` `SetMemoryLimit`），Core 后台进程设置为 `GOGC=800` 与 `192 MiB` 内存软上限，大幅降低高频短生命周期 GC 回收压力。
- **Gio / D3D11 渲染管线零/低分配改造**：以无指针内容键重写 `gpu` 路径缓存键实现跨 `ops.Reset()` 复用（含 8 帧宽限期与完整清理释放），复用 `ops`/`vertCache` 底层切片与 D3D11 `foreignTarget`，`widget.Icon` 升级为 32 槽 MRU 缓存，并将文本整形 LRU 扩容至 4096 槽位原地复用节点。
- **UI 与后台热路径极速瘦身**：采用栈缓冲区与 `op.CallOp` 重写逐字歌词和流式标签排版，预生成时长/百分比/序号查表并量化图标悬停透明度；非逐字歌词播放向 UI 的 SSE 广播降至 5 Hz（切行仍即时推送，关闭 UI 且无桌面歌词时仅每秒同步一次 SMTC）并池化 SSE JSON 缓冲，60 秒 60 FPS D3D11 连续渲染实测仅触发 1 次 GC。

## v2.0.7 核心亮点

- **任务计划程序无感提权服务（零日常 UAC 弹窗）**：安装向导默认注册 `\MusicFoxCore` 交互会话任务，允许普通权限的 `MusicFox.exe` 与 `musicfox-ui.exe` 无弹窗按需拉起管理员权限 `musicfox-core.exe`，关闭 UI 后在管理员窗口或全屏游戏前台下仍可全局监听自定义热键与桌面歌词三击。
- **开机自启动与静默托盘策略**：支持一键开关开机自启动（开启无感提权服务时自动联动任务计划登录触发器，避免双开；未开启时写入用户级 `HKCU\...\Run`），默认开机静默驻留后台托盘不弹窗，可在设置中自由切换「静默驻留托盘 / 打开主界面」，卸载时自动清理任务计划与自启项。

## v2.0.1 核心亮点

- **沉浸播放页（NowPlaying）视觉与交互全面升级**：支持 4 种歌词背景模式（关闭 / 渐变 / 模糊封面 / 动态），顶部栏去除横线并新增左侧可点击播放来源跳转与全屏 2.2s 自动隐藏；时钟移至放大封面正上方，底部对称 5 键+悬停圆点进度条+垂直向上音量浮层（带百分比）；歌词保持左对齐与纯白逐字高亮、边缘渐隐及滚动才显示的极细滚动条。
- **双段式即将播放队列抽屉 & 封面常驻缓存**：固定「正在播放」与仅展示后续待播的「即将播放」，通过单枚无边框切换按钮切换随机序 / 原始序；主封面缓存扩容并固定槽位，彻底修复打开列表偶现封面缺失或背景发蓝的问题。
- **多维度外观强调色与排版自定义**：新增主题强调色（支持跟随 Windows 系统色、跟随专辑主色调（实验性）、League Akari 多款预设色及 `#RRGGBB` 自定义），界面字体 / 字重 / 字号（12–18）与播放页歌词字体 / 字重 / 字号独立可调，并内置 YPM `Barlow` 英数字体。
- **音乐库专辑 / 歌手收藏与精准直达**：音乐库新增「收藏的专辑」「关注的歌手」页签；歌手与专辑详情页支持收藏/关注，播放页与列表支持按精确 ID 直达对应歌手页/专辑页；新增空格键全局播放/暂停、桌面歌词开启默认解锁及锁图标防误触重排。
- **启动器与安装器可靠性修复**：修复 Windows Explorer 同名文件夹误判与网络未就绪阻塞导致只运行后台进程未拉起 UI 的问题，安装器自动读取上次安装路径。

## v2.0.0 核心亮点

- **YesPlayMusic 3.0 / 1.x 风格重构与 VSync 弹簧动效**：全面升级视觉排版、底部播放栏与沉浸播放页，支持帧同步（VSync）丝滑弹簧过渡动画。
- **自动跟随 Windows 系统浅色 / 深色模式**：默认启用「跟随系统」主题，实时响应系统明暗切换，并支持平滑色彩插值过渡及手动固定浅色 / 深色。
- **超低内存单字面字体与零 FBO 渲染**：采用单字面（Single-Face）字体加载与无离屏帧缓冲（Zero-FBO `PushOpacity` 零拷贝色彩淡入淡出）管线，配合激进 GC 内存上限大幅降低界面 RAM 与显存占用。
- **零延迟原生窗口拖拽**：主界面顶栏与空白区域直通 Win32 原生标题栏命中（`WM_NCHITTEST`），彻底消除高刷屏拖拽迟滞。
- **双向自适应音质选择浮层**：底部播放栏向上弹出、沉浸播放页向下弹出紧凑无边框音质菜单，支持 `Esc` 与点击外部关闭。
- **全屏桌面歌词自动避让与恢复**：进入 `F12` 全屏展示时自动隐藏桌面歌词防止遮挡，退出全屏后自动恢复原状态（全屏期间手动开关则保留用户选择）。
- **快捷键录制自动挂起全局热键**：在设置页录制新快捷键时自动临时挂起后台全局热键，防止录制按键误触播放控制，并自动清理跨槽位冲突热键。

## 分发版本

- **安装版（`MusicFox-v*-windows-amd64-Setup.exe`）**
  - 默认安装至 `%LOCALAPPDATA%\Programs\MusicFox`，自动移除 `portable.mode` 并创建安装目录下的 `cache\` 缓存目录，生成 `Uninstall.exe` 并注册 Windows「应用与功能」卸载入口。
  - 自动创建携带 `AppUserModelID (MusicFox)` 的开始菜单与桌面快捷方式，完整支持 Windows 系统媒体控制（SMTC）应用标识显示。
  - 配置与登录 Cookie 保存在 `%APPDATA%\musicfox-gui\`；支持静默命令行参数：`/S`（或 `--silent`）、`/D=<路径>`（或 `--dir=<路径>`）、`--uninstall`、`--no-register`。
- **便携版（`MusicFox-v*-windows-amd64-Portable.zip`）**
  - 解压至任意目录即可运行，内置 `portable.mode` 标记文件与空 `cache\` 目录。
  - 检测到同级目录存在 `portable.mode` 时，配置、Cookie 与队列数据保存于同级 `./data/`，音频缓存默认保存于同级 `./cache/`，不写入 `%APPDATA%` 或注册表。

## 程序组件

- **`MusicFox.exe`**：启动器（保持普通权限运行，通过 `\MusicFoxCore` 无感提权任务或本地进程自动接管后台核心并拉起主界面）。
- **`musicfox-core.exe`**：常驻后台音频与歌词服务，支持网易云扫码登录、歌单/专辑/歌手/云盘播放、纯 Go WASAPI 共享模式输出、Windows SMTC、全局热键及首行 `Y = 0` 防误触穿透桌面歌词。
- **`musicfox-ui.exe`**：基于 Gio Direct3D 11（支持 WARP 软渲染自动回退）的原生主界面，关闭窗口即释放界面内存，后台播放与桌面歌词不受影响。
- **`musicfox-ctl.exe`**：命令行控制工具。

## 主要功能与使用说明

- **`F12` 全屏环境时钟展示**：在主界面按 `F12`（或从沉浸播放页切换）进入全屏展示模式（时钟仅在全屏且开启显示时钟时呈现），再次按 `F12` 或 `Esc` 退出。
- **自定义界面与桌面歌词字体**：在设置页可自由选择系统字体分别用于桌面歌词与主界面，并支持独立调整桌面歌词字号、宽度、字重与文字描边。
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
| `Ctrl + Alt + D` | 显示 / 隐藏桌面歌词 |
| `F12` | 主界面切换全屏展示 |
