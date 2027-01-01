package ui

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Scluzlep/musicfox-gui/assets"
	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/netease"
	"github.com/Scluzlep/musicfox-gui/internal/pinyin"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
	"github.com/Scluzlep/musicfox-gui/internal/updater"
)

const (
	loginTabCaptcha  = 0
	loginTabPassword = 1
	loginTabQR       = 2
)

type routeKind int

const minimizeFreeMemoryDelay = 2 * time.Second

var freeOSMemoryFunc = debug.FreeOSMemory

func (a *App) onWindowModeChange(mode app.WindowMode) {
	gen := a.minimizedGen.Add(1)
	if mode != app.Minimized {
		return
	}
	a.detailRowState = nil
	a.searchRowState = nil
	a.cloudRowState = nil
	a.queueRowClicks = nil
	if a.covers != nil {
		a.covers.TrimToPinned()
	}
	time.AfterFunc(minimizeFreeMemoryDelay, func() {
		a.tryMinimizedFreeMemory(gen)
	})
}

func (a *App) tryMinimizedFreeMemory(gen uint64) bool {
	if a.minimizedGen.Load() != gen {
		return false
	}
	a.mu.Lock()
	stillMin := a.winMode == app.Minimized
	a.mu.Unlock()
	if !stillMin || a.minimizedGen.Load() != gen {
		return false
	}
	freeOSMemoryFunc()
	return true
}

const (
	routeHome routeKind = iota
	routeExplore
	routeLibrary
	routeCloud
	routeSearch
	routePlaylist
	routeAlbum
	routeArtist
	routeDaily
	routeSettings
)

type navEntry struct {
	kind     routeKind
	playlist *protocol.Playlist
	album    *protocol.Album
	artist   *protocol.Artist
	query    string
	searchTy int
}

type frameView struct {
	pal                ThemePalette
	snap               protocol.PlayerSnapshot
	asyncErr           string
	bootDisableHWAccel bool
	hwAccelToggled     bool

	route routeKind

	homeLoaded         bool
	homeLoading        bool
	dailySongs         []protocol.Track
	dailyLoading       bool
	recommendPlaylists []protocol.Playlist
	toplists           []protocol.Playlist
	fmTracks           []protocol.Track
	fmIndex            int
	fmLoading          bool

	exploreCategory  string
	exploreLoadedCat string
	exploreLoading   bool
	explorePlaylists []protocol.Playlist

	likedLoaded          bool
	likedLoading         bool
	likedTracks          []protocol.Track
	playlistsLoaded      bool
	playlistsLoading     bool
	playlists            []protocol.Playlist
	selectedPlaylist     *protocol.Playlist
	playlistTracks       []protocol.Track
	playlistTrackIdx     []pinyin.TrackIndex
	playlistTrackLoading bool
	locateFlashID        int64
	locateFlashAnim      float32

	selectedAlbum       *protocol.Album
	albumTracks         []protocol.Track
	albumLoading        bool
	selectedArtist      *protocol.Artist
	artistTracks        []protocol.Track
	artistAlbums        []protocol.Album
	artistTab           int // 0=hot songs, 1=albums
	artistLoading       bool
	subAlbumsLoaded     bool
	subAlbumsLoading    bool
	subAlbums           []protocol.Album
	subArtistsLoaded    bool
	subArtistsLoading   bool
	subArtists          []protocol.Artist
	recentSongsLoaded   bool
	recentSongsLoading  bool
	recentSongs         []protocol.Track
	heartModeLoading    bool

	cloudLoaded   bool
	cloudLoading  bool
	cloudTotal    int
	cloudHasMore  bool
	cloudTracks   []protocol.Track
	cloudTrackIdx []pinyin.TrackIndex

	searchQuery     string
	searchType      int
	searchLoading   bool
	searchSongs     []protocol.Track
	searchPlaylists []protocol.Playlist
	searchAlbums    []protocol.Album
	searchArtists   []protocol.Artist

	qrVisible            bool
	qrOp                 paint.ImageOp
	qrReady              bool
	qrStatus             string
	loginTab             int
	loginSubmitting      bool
	captchaSending       bool
	captchaCooldownUntil time.Time
	loginErrMsg          string
	loginInfoMsg         string
	queueOpen            bool
	queueShowOrig           bool
	createPlVisible         bool
	createPlPrivate         bool
	createPlSubmitting      bool
	recordingAction         string
	lyricColorTarget        int
	fontPickerVisible       bool
	fontPickerLoading       bool
	fontPickerTarget        string
	systemFonts             []string
	filteredFonts           []string
	audioDevices            []protocol.AudioDevice
	audioDeviceDropdownOpen bool
	audioStatusLoading      bool
	winMode                 app.WindowMode
	routeAnim               float32
	routeAnimDir            int
	npAnim                  float32
	queueAnim               float32
	qualityMenuOpen         bool
	qualityMenuDown         bool
	qualityMenuAnim         float32
	ctxMenuAnim             float32
	modalAnim               float32
	userMenuOpen            bool
	userMenuAnim            float32
	updateChecking          bool
	updateApplying          bool
	updateStatus            string
	updateErr               string
	updateRelease           *updater.ReleaseInfo
	updateAvailable         bool
	updateDownloading       bool
	updateProgress          updater.DownloadProgress
	updateDownloadedPath    string
}

type listScrollState struct {
	showUntil time.Time
	alpha     float32
}

type widgetAnim struct {
	hover, press float32
}

type trackRowWidgets struct {
	rowBtn    widget.Clickable
	coverBtn  widget.Clickable
	playBtn   widget.Clickable
	artistBtn widget.Clickable
	albumBtn  widget.Clickable
	heartBtn  widget.Clickable
	extraBtn  widget.Clickable
	moreBtn   widget.Clickable
	ctxTag    byte
}

type queueRowWidgets struct {
	playBtn   widget.Clickable
	removeBtn widget.Clickable
	ctxTag    byte
}

type trackMenuTarget struct {
	track      protocol.Track
	tracks     []protocol.Track
	index      int
	inPlaylist bool
	playlistID int64
	fromQueue  bool
	queueIdx   int
	inOrigView bool
}

type App struct {
	win    *app.Window
	hwnd   uintptr
	th     *material.Theme
	icons  *Icons
	client *protocol.Client
	covers *CoverManager

	mu                 sync.Mutex
	snap               protocol.PlayerSnapshot
	queueCleared       bool
	asyncErr           string
	lastLikeVer        uint64
	likeSyncing        bool
	bootDisableHWAccel bool
	hwAccelToggled     bool
	pendingNav         *navEntry
	pendingBack        bool
	createPlDone       bool
	pendingUIFont      *string
	lastDrawPosMs       int64
	lastDrawSweep       float64
	autoRefreshInFlight bool
	lastOpenRouteSeq    uint64

	winOptionHook  func(...app.Option)
	winPerformHook func(system.Action)

	volMu       sync.Mutex
	volTarget   float64
	volDirty    bool
	volInFlight bool

	// Navigation state (UI goroutine)
	navHistory     []navEntry
	navIdx         int
	showNowPlaying bool
	queueOpen      bool

	// Top bar & window chrome widgets
	winMode                   app.WindowMode
	winState                  config.UIWindowState
	lastSavedWinState         config.UIWindowState
	minimizedGen              atomic.Uint64
	preFullscreenMode         app.WindowMode
	preFullscreenLyricSaved   bool
	preFullscreenLyricEnabled bool
	preFullscreenLyricLocked  bool
	lastWinSize               image.Point
	restoreW                  unit.Dp
	restoreH                  unit.Dp
	lastPxPerDp               float32
	sysDark                   bool
	themeMix                  float32
	themeMixReady             bool
	navIndX                   float32
	navIndW                   float32
	navIndReady               bool
	btnNavBack                widget.Clickable
	btnNavForward             widget.Clickable
	btnBrandHome              widget.Clickable
	topNavClicks              [4]widget.Clickable
	searchEditor              widget.Editor
	btnSearchIcon             widget.Clickable
	btnUserBadge              widget.Clickable
	userMenuOpen              bool
	userMenuAnim              float32
	btnUserMenuBg             widget.Clickable
	userMenuClicks            [2]widget.Clickable
	btnTopSettings            widget.Clickable
	btnTopMiniMode            widget.Clickable
	btnTopFullscreen          widget.Clickable
	btnWinMin                 widget.Clickable
	btnWinMax                 widget.Clickable
	btnWinClose               widget.Clickable
	btnNpMiniMode             widget.Clickable
	btnNpWinMin               widget.Clickable
	btnNpWinMax               widget.Clickable
	btnNpWinClose             widget.Clickable

	// Home view state
	homeLoaded         bool
	homeLoading        bool
	dailySongs         []protocol.Track
	dailyLoading       bool
	recommendPlaylists []protocol.Playlist
	toplists           []protocol.Playlist
	fmTracks           []protocol.Track
	fmIndex            int
	fmLoading          bool
	homeList           widget.List
	btnHomeDaily       widget.Clickable
	btnHomeDailyPlay   widget.Clickable
	btnHomeFMPlay      widget.Clickable
	btnHomeFMNext      widget.Clickable
	btnHomeFMHeart     widget.Clickable
	btnHomeFMTrash     widget.Clickable
	btnHomeExploreMore widget.Clickable
	homeRecClicks      []widget.Clickable
	homeTopClicks      []widget.Clickable

	// Explore view state
	exploreCategory   string
	exploreLoadedCat  string
	exploreLoading    bool
	explorePlaylists  []protocol.Playlist
	exploreList       widget.List
	exploreCatClicks  []widget.Clickable
	exploreCardClicks []widget.Clickable

	// Library & playlists state
	likedLoaded      bool
	likedLoading     bool
	likedTracks      []protocol.Track
	playlistsLoaded  bool
	playlistsLoading bool
	playlists        []protocol.Playlist
	libList            widget.List
	libFilter          int
	libFilterClicks    [6]widget.Clickable
	btnLibLikedCard    widget.Clickable
	btnLibLikedPlay    widget.Clickable
	btnLibHeartMode    widget.Clickable
	libQuickClicks     []widget.Clickable
	btnLibCreatePl     widget.Clickable
	btnLibRefresh      widget.Clickable
	libQuickTags       [6]byte
	libCardClicks      []widget.Clickable
	libDelClicks       []widget.Clickable
	subAlbumsLoaded    bool
	subAlbumsLoading   bool
	subAlbums          []protocol.Album
	subArtistsLoaded   bool
	subArtistsLoading  bool
	subArtists         []protocol.Artist
	recentSongsLoaded  bool
	recentSongsLoading bool
	recentSongs        []protocol.Track
	recentRowState     []trackRowWidgets
	btnRecentPlayAll   widget.Clickable
	heartModeLoading   bool

	// Detail views state
	selectedPlaylist       *protocol.Playlist
	playlistTracks         []protocol.Track
	playlistTrackIdx       []pinyin.TrackIndex
	playlistTrackLoading   bool
	playlistSearchEditor   widget.Editor
	playlistSearchQuery    string
	btnPlaylistSearchClear widget.Clickable
	pendingSourceLocate      bool
	pendingSourceRoute       routeKind
	pendingSourceTrackID     int64
	pendingDetailScrollReset bool
	locateFlashID            int64
	locateFlashAnim        float32
	btnDetailLocate        widget.Clickable
	selectedAlbum          *protocol.Album
	albumTracks          []protocol.Track
	albumLoading         bool
	btnAlbumSub          widget.Clickable
	btnAlbumArtist       widget.Clickable
	selectedArtist       *protocol.Artist
	artistTracks         []protocol.Track
	artistAlbums         []protocol.Album
	artistTab            int
	artistTabClicks      [2]widget.Clickable
	artistAlbumClicks    []widget.Clickable
	btnArtistFollow      widget.Clickable
	artistLoading        bool
	detailList           widget.List
	detailRowState       []trackRowWidgets
	btnDetailPlayAll     widget.Clickable
	btnDetailRefresh     widget.Clickable
	btnDetailArtist      widget.Clickable
	btnDetailDeletePl    widget.Clickable
	btnPlaylistSub       widget.Clickable
	btnDetailHeartMode   widget.Clickable

	// Search state
	searchQuery      string
	searchType       int
	searchSeq        uint64
	searchLoading    bool
	searchSongs      []protocol.Track
	searchPlaylists  []protocol.Playlist
	searchAlbums     []protocol.Album
	searchArtists    []protocol.Artist
	searchTrackList  widget.List
	searchRowState   []trackRowWidgets
	searchGridList   widget.List
	searchCardClicks []widget.Clickable
	searchTabClicks  [4]widget.Clickable

	// Cloud state
	cloudLoaded             bool
	cloudLoading            bool
	cloudTotal              int
	cloudHasMore            bool
	cloudLoadSeq            uint64
	cloudTracks             []protocol.Track
	cloudTrackIdx           []pinyin.TrackIndex
	cloudSearchEditor       widget.Editor
	cloudSearchQuery        string
	btnCloudSearchClear     widget.Clickable
	pendingCloudSearchClear bool
	cloudTrackList          widget.List
	cloudRowState           []trackRowWidgets
	btnCloudPlayAll         widget.Clickable
	btnRefreshCloud         widget.Clickable
	btnCloudMore            widget.Clickable
	btnCloudLocate          widget.Clickable

	// Queue drawer state
	queueList          widget.List
	queueRowClicks     []queueRowWidgets
	btnQueueScrim      widget.Clickable
	btnQueueClear      widget.Clickable
	btnQueueClose      widget.Clickable
	btnQueueOrderMode  widget.Clickable
	queueShowOrig      bool
	lastQueueOpen      bool
	lastQueueCenterKey string

	// Context menu, quality popup & transition animations
	rootPtrTag          byte
	lastPtrPos          image.Point
	fsCursorTag         byte
	fsScrollTag         byte
	modalScrimBlockTag  byte
	modalCardBlockTag   byte
	queueScrimBlockTag  byte
	queueDrawerBlockTag byte
	ctxMenuCardBlockTag     byte
	qualityMenuCardBlockTag byte
	userMenuCardBlockTag    byte
	lastFsPtrPos       f32.Point
	lastPtrActivity    time.Time
	ctxMenu            *trackMenuTarget
	ctxMenuPos         image.Point
	btnCtxMenuBg       widget.Clickable
	ctxMenuBgTag       byte
	ctxMenuClicks      [4]widget.Clickable
	qualityMenuOpen    bool
	qualityMenuDown    bool
	qualityMenuCenterX int
	qualityMenuAnim    float32
	qualityMenuClicks  [8]widget.Clickable
	btnQualityMenuBg   widget.Clickable
	widgetAnims        map[*widget.Clickable]*widgetAnim
	listScrollAnims    map[*widget.List]*listScrollState
	frameDt            float64
	widgetAnimating    bool
	heartPop           float32
	lastLikedID        int64
	lastLikedVal       bool
	uiAnimTime         time.Time
	routeAnim          float32
	routeAnimDir       int
	npAnim             float32
	queueAnim          float32
	ctxMenuAnim        float32
	modalAnim          float32

	// Settings state
	settingsList    widget.List
	btnThemeSystem  widget.Clickable
	btnThemeLight   widget.Clickable
	btnThemeDark    widget.Clickable
	btnHWAccelOn    widget.Clickable
	btnHWAccelOff   widget.Clickable
	btnRelaunchUI       widget.Clickable
	btnProxyDirect      widget.Clickable
	btnProxySystem      widget.Clickable
	btnAutoStartOff     widget.Clickable
	btnAutoStartOn      widget.Clickable
	btnAutoStartSilent  widget.Clickable
	btnAutoStartOpenUI  widget.Clickable
	btnSilentAdminOn    widget.Clickable
	btnSilentAdminOff   widget.Clickable
	btnHotkeyElevate    widget.Clickable
	qualityClicks       []widget.Clickable
	btnSetEnabled   widget.Clickable
	btnSetMenuBar   widget.Clickable

	btnMenuAuto     widget.Clickable
	btnMenuFixed    widget.Clickable
	btnMenuApply    widget.Clickable
	menuWidthEditor widget.Editor
	lastMenuWidth   int

	btnSetLock      widget.Clickable
	btnSetDouble    widget.Clickable
	btnSetTriple    widget.Clickable
	btnSetResetTop  widget.Clickable
	btnOffsetMinus  widget.Clickable
	btnOffsetPlus   widget.Clickable
	btnOffsetReset  widget.Clickable
	hotkeyClicks    [6]widget.Clickable
	recordingAction string

	// Cache controls
	cacheDirEditor     widget.Editor
	lastSyncedCacheDir string
	btnCacheDirApply   widget.Clickable
	btnCacheDirBrowse  widget.Clickable
	btnCacheDirDefault widget.Clickable
	btnCacheDirOpen    widget.Clickable
	btnCacheClear      widget.Clickable
	cacheMaxClicks     [7]widget.Clickable
	cacheMaxEditor     widget.Editor
	lastSyncedCacheMax int64
	hasSyncedCacheMax  bool
	btnCacheMaxApply   widget.Clickable
	pickingFolder      atomic.Bool

	// Desktop lyric style controls
	btnLyricSizeMinus       widget.Clickable
	btnLyricSizePlus        widget.Clickable
	lyricSizePresets        [4]widget.Clickable
	btnLyricWidthMinus      widget.Clickable
	btnLyricWidthPlus       widget.Clickable
	lyricWidthPresets       [3]widget.Clickable
	lyricWeightClicks       [6]widget.Clickable
	btnLyricFontPicker      widget.Clickable
	lyricFontQuick          [5]widget.Clickable
	btnLyricOutlineOn       widget.Clickable
	btnLyricOutlineOff      widget.Clickable
	lyricOutlineWidthClicks [5]widget.Clickable
	lyricColorTargets       [4]widget.Clickable
	lyricColorSwatches      [10]widget.Clickable
	lyricColorEditor        widget.Editor
	btnLyricColorApply      widget.Clickable
	lyricColorTarget        int
	lastSyncedHexTarget     int
	lastSyncedHexVal        string

	// UI font & audio output settings
	btnUIFontPicker         widget.Clickable
	btnUIFontDefault        widget.Clickable
	audioStatusLoading      bool
	audioDevices            []protocol.AudioDevice
	audioDeviceDropdownOpen bool
	btnAudioDeviceToggle    widget.Clickable
	audioDeviceClicks       []widget.Clickable
	btnAudioRefresh         widget.Clickable
	btnSpatialAudioInfo     widget.Clickable
	btnAudioEnhOn           widget.Clickable
	btnAudioEnhOff          widget.Clickable
	btnAudioEnhInfo         widget.Clickable
	btnAudioEngineAuto      widget.Clickable
	btnAudioEngineBass      widget.Clickable
	btnAudioEngineLegacy    widget.Clickable
	btnLoudnessNormOn       widget.Clickable
	btnLoudnessNormOff      widget.Clickable

	// Font picker modal
	fontPickerVisible  bool
	fontPickerLoading  bool
	fontPickerTarget   string
	systemFonts        []string
	filteredFonts      []string
	fontSearchQuery    string
	fontSearchEditor   widget.Editor
	fontCustomEditor   widget.Editor
	btnFontCustomApply widget.Clickable
	btnFontPickerClose widget.Clickable
	fontPickerList     widget.List
	fontPickerClicks   []widget.Clickable

	// Create playlist modal
	createPlVisible    bool
	createPlPrivate    bool
	createPlSubmitting bool
	createPlEditor     widget.Editor
	btnCreatePlSubmit  widget.Clickable
	btnCreatePlCancel  widget.Clickable
	btnCreatePlPrivate widget.Clickable

	// Add-to-playlist modal
	addTargetTrack *protocol.Track
	addPlList      widget.List
	addPlClicks    []widget.Clickable
	btnCloseAddPl  widget.Clickable

	// Login modal (验证码登录 | 密码登录 | 扫码登录)
	qrVisible            bool
	qrCancel             context.CancelFunc
	qrOp                 paint.ImageOp
	qrReady              bool
	qrStatus             string
	loginTab             int
	loginSubmitting      bool
	captchaSending       bool
	captchaCooldownUntil time.Time
	loginErrMsg          string
	loginInfoMsg         string
	pendingLoginClear    bool
	loginReqEpoch        uint64
	loginModalList       widget.List
	loginEditorsInit     bool
	loginCountryEd       widget.Editor
	loginPhoneEd         widget.Editor
	loginCaptchaEd       widget.Editor
	loginAccountEd       widget.Editor
	loginPasswordEd      widget.Editor
	btnLoginTabs         [3]widget.Clickable
	btnSendCaptcha       widget.Clickable
	btnLoginSubmit       widget.Clickable
	btnQRRefresh         widget.Clickable
	btnCenterLogin       widget.Clickable
	btnCloseQR           widget.Clickable

	// Bottom bar & Now playing controls
	seekFloat        widget.Float
	seeking          bool
	npSeeking        bool
	seekPreview      float32
	seekHoverTag     byte
	seekHover        bool
	seekBarAnim      float32
	volFloat         widget.Float
	volDragging      bool
	volLastSentAt    time.Time
	volLastSentVal   float32
	volHoldUntil     time.Time
	miniVolScrollTag byte
	npVolScrollTag   byte
	btnMiniMute      widget.Clickable
	btnNpMute        widget.Clickable
	preMuteVol       float64

	btnMiniCover   widget.Clickable
	btnMiniTitle   widget.Clickable
	btnMiniArtist  widget.Clickable
	btnMiniHeart   widget.Clickable
	btnMiniMode    widget.Clickable
	btnMiniPrev    widget.Clickable
	btnMiniPlay    widget.Clickable
	btnMiniNext    widget.Clickable
	btnMiniLyric   widget.Clickable
	btnMiniLock    widget.Clickable
	btnMiniQuality widget.Clickable
	btnMiniQueue   widget.Clickable
	btnMiniExpand  widget.Clickable

	btnNpCollapse      widget.Clickable
	btnNpSource        widget.Clickable
	btnNpShowLyric     widget.Clickable
	btnNpLock          widget.Clickable
	btnNpQuality       widget.Clickable
	btnNpQueue         widget.Clickable
	btnNpClock         widget.Clickable
	btnNpFullscreen    widget.Clickable
	btnNpArtist        widget.Clickable
	btnNpArtistClicks  [4]widget.Clickable
	btnNpAlbum         widget.Clickable
	btnNpHeart         widget.Clickable
	btnNpAddPl         widget.Clickable
	btnNpFMTrash       widget.Clickable
	btnNpMode          widget.Clickable
	btnNpPrev          widget.Clickable
	btnNpPlay          widget.Clickable
	btnNpNext          widget.Clickable

	// Typography & accent state
	uiTypeface          font.Typeface
	lyricTypeface       font.Typeface
	lastFontInit        bool
	lastUIFam           string
	lastUIWeight        int
	lastNPFam           string
	lastNPWeight        int
	sysAccent           color.NRGBA
	sysAccentOK         bool
	albumAccent         color.NRGBA
	albumAccentCur      color.NRGBA
	albumAccentOK       bool
	lastAccentPollAt    time.Time
	accentHexEditor     widget.Editor
	lastSyncedAccentHex string
	btnAccentHexApply   widget.Clickable
	accentPresetClicks  [10]widget.Clickable

	// Settings section jump & controls
	settingsAnchorClicks  [7]widget.Clickable
	settingsActiveAnchor  int
	settingsLastFirst     int
	settingsLastOffset    int
	settingsJumpFrames    int
	uiWeightClicks        [5]widget.Clickable
	uiSizeClicks            [7]widget.Clickable
	npLyricWeightClicks     [5]widget.Clickable
	npLyricSizeClicks       [10]widget.Clickable
	btnNpLyricSizeMinus     widget.Clickable
	btnNpLyricSizePlus      widget.Clickable
	btnNpLyricFontPicker    widget.Clickable
	btnNpLyricFontDefault   widget.Clickable
	npBgDropdownOpen        bool
	npBgDropdownAnim        float32
	btnNpBgToggle           widget.Clickable
	btnNpBgScrim            widget.Clickable
	npBgMenuClicks          [4]widget.Clickable
	uiFontDropdownClicks    [4]widget.Clickable

	// NowPlaying chrome, seek, and vertical volume popover state
	npChromeAlpha     float32
	npChromeLastMove  time.Time
	npStartTime       time.Time
	npSeekHoverTag    byte
	npSeekHover       bool
	npSeekDotAnim     float32
	npVolHoverTag     byte
	npVolPopupTag     byte
	npVolSliderTag    byte
	npVolHovered      bool
	npVolPopupHovered bool
	npVolOpen         bool
	npVolHoverUntil   time.Time
	npVolPopoverAnim  float32
	npVolFloat        widget.Float
	npBottomSpacePx   int
	miniVolHoverTag   byte
	miniVolHovered    bool
	miniVolHoverUntil time.Time
	miniTrackCtxTag   byte

	lyricList           widget.List
	lyricClicks         []widget.Clickable
	lyricRowHeights     []int
	lyricEstRowY        []int
	lastLyricLine       int
	lastLyricTrackID    int64
	lastLyricVer        uint64
	manualScrollAt      time.Time
	lyricScrollShowAt   time.Time
	lyricScrollAlpha    float32
	lyricScrollOffsetPx float32
	lyricSpringActive   bool
	lyricActiveFlash    float32

	// Updater state
	updateChecking       bool
	updateApplying       bool
	applyingUpdate       atomic.Bool
	updateStatus         string
	updateErr            string
	updateRelease        *updater.ReleaseInfo
	updateAvailable      bool
	updateDownloading    bool
	updateProgress       updater.DownloadProgress
	updateDownloadedPath string
	updateCancel         context.CancelFunc
	btnUpdateCheck       widget.Clickable
	btnUpdateReleases    widget.Clickable
	btnUpdateDownload    widget.Clickable
	btnUpdateCancel      widget.Clickable
	btnUpdateApply       widget.Clickable

	coverScale             float32
	lastAnimTime           time.Time
	lastNpClockRendered    bool
	lastNpCoverPx          int
	lastVolPopWidth        int
	lastVolPopHeight       int
	lastVolPopLabelW       int
	lastVolPopLabelH       int
	lastVolPopLabelBoxW    int
	lastVolPopLabelCenterX float32
	lastVolPopLabelCenterY float32
	lastVolPopX            int
	lastVolPopY            int
	lastVolPopDown         bool
	npVolTouchOpening      bool

	// Cross-platform insets / mobile state
	frameRawSize           image.Point
	frameSafeSize          image.Point
	frameInsetOff          image.Point
	lastBarLightIcons      bool
	lastBarColSet          bool
	btnSetOverlayPerm      widget.Clickable
	mobileNavClicks        [5]widget.Clickable
	btnMobMiniBar          widget.Clickable
	btnMobMiniPlay         widget.Clickable
	btnMobMiniQueue        widget.Clickable
	btnMobSearchOpen       widget.Clickable
	btnMobSearchClear      widget.Clickable
	btnMobNpCoverToggle    widget.Clickable
	mobNpLyricTapTag       byte
	mobNpTapActive         bool
	mobNpTapMoved          bool
	mobNpTapPID            pointer.ID
	mobNpTapStart          f32.Point
	mobLastCtxMenu         *trackMenuTarget
	btnMobNpMore           widget.Clickable
	btnMobNpQueue          widget.Clickable
	mobCtxClicks           [8]widget.Clickable
	mobSheetBlockTags      [4]byte
	mobNpShowLyrics        bool
	lastMobTopSearchW      int
	lastMobTopLabelH       int
	lastMobSheetRowH       int
	lastMobSheetLabelH     int
	lastMobNpTopLabelH     int
	lastMobNpCoverPx       int
	lastMobNpBottomPad     int
	lastLoginCaptchaFieldW int
	lastFrameWidthDp       float32
	brandLogoOnce          sync.Once
	brandLogoImg        paint.ImageOp
}

func (a *App) brandIconOp() paint.ImageOp {
	a.brandLogoOnce.Do(func() {
		if rgba, err := assets.DecodeIconRGBA(128); err == nil && rgba != nil {
			a.brandLogoImg = paint.NewImageOp(rgba)
		}
	})
	return a.brandLogoImg
}

func (a *App) fullBleedRect(sz image.Point) image.Rectangle {
	if a.frameRawSize.X > 0 && a.frameRawSize.Y > 0 {
		return image.Rectangle{
			Min: image.Pt(-a.frameInsetOff.X, -a.frameInsetOff.Y),
			Max: image.Pt(a.frameRawSize.X-a.frameInsetOff.X, a.frameRawSize.Y-a.frameInsetOff.Y),
		}
	}
	return image.Rectangle{Max: sz}
}

func (a *App) bottomInsetExtensionPx() int {
	if a.frameRawSize.X > 0 && a.frameRawSize.Y > 0 && a.frameSafeSize.Y > 0 {
		if ext := (a.frameRawSize.Y - a.frameInsetOff.Y) - a.frameSafeSize.Y; ext > 0 {
			return ext
		}
	}
	return 0
}

func (a *App) drawBrandBadge(gtx layout.Context, dpSize unit.Dp) layout.Dimensions {
	opImg := a.brandIconOp()
	if opImg.Size() == (image.Point{}) {
		return layout.Dimensions{}
	}
	px := max(1, gtx.Dp(dpSize))
	sz := image.Pt(px, px)
	gtx.Constraints = layout.Exact(sz)
	widget.Image{Src: opImg, Fit: widget.Contain, Position: layout.Center}.Layout(gtx)
	return layout.Dimensions{Size: sz}
}

func parseInitialRoute(args []string) routeKind {
	for i := 0; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		if strings.EqualFold(arg, "--route=settings") {
			return routeSettings
		}
		if strings.EqualFold(arg, "--route") && i+1 < len(args) && strings.EqualFold(strings.TrimSpace(args[i+1]), "settings") {
			return routeSettings
		}
	}
	return routeHome
}

func Run(client *protocol.Client) {
	cfg := config.LoadConfig()
	savedWin := config.LoadUIWindowState()
	initRoute := parseInitialRoute(os.Args[1:])
	go func() {
		w := new(app.Window)
		winOpts, initWinState, initWinMode, initRestoreW, initRestoreH, dpiScale := platformInitWindowOptions(savedWin)

		preMuteVol := cfg.Volume
		if preMuteVol <= 0.01 {
			preMuteVol = 0.5
		}
		sysDark := platformIsSystemDark()
		sysR, sysG, sysB, sysOK := platformSystemAccent()
		initThemeMix := float32(0)
		if resolveEffectiveDark(cfg.Theme, sysDark) {
			initThemeMix = 1
		}
		th, uiTF, lyricTF := NewThemeWithFonts(cfg.UIFontFamily, cfg.UIFontWeight, cfg.NPLyricFontFamily, cfg.NPLyricFontWeight)
		a := &App{
			win:                w,
			th:                 th,
			uiTypeface:         uiTF,
			lyricTypeface:      lyricTF,
			lastFontInit:       true,
			lastUIFam:          strings.TrimSpace(cfg.UIFontFamily),
			lastUIWeight:       config.NormalizeUIFontWeight(cfg.UIFontWeight),
			lastNPFam:          strings.TrimSpace(cfg.NPLyricFontFamily),
			lastNPWeight:       config.NormalizeNPLyricFontWeight(cfg.NPLyricFontWeight),
			sysAccent:          color.NRGBA{R: sysR, G: sysG, B: sysB, A: 255},
			sysAccentOK:        sysOK,
			icons:              NewIcons(),
			client:             client,
			bootDisableHWAccel: cfg.DisableHWAccel,
			snap: protocol.PlayerSnapshot{
				Theme:               cfg.Theme,
				AccentColor:         cfg.AccentColor,
				DisableHWAccel:      cfg.DisableHWAccel,
				ProxyMode:           cfg.ProxyMode,
				UIFontFamily:        cfg.UIFontFamily,
				UIFontWeight:        cfg.UIFontWeight,
				UIFontSize:          cfg.UIFontSize,
				NPLyricFontFamily:   cfg.NPLyricFontFamily,
				NPLyricFontWeight:   cfg.NPLyricFontWeight,
				NPLyricFontSize:     cfg.NPLyricFontSize,
				LyricsBackground:    cfg.LyricsBackground,
				ShowClock:           cfg.ShowClock,
				AudioEngine:         cfg.AudioEngine,
				AudioDeviceID:       cfg.AudioDeviceID,
				AudioEnhancements:   cfg.AudioEnhancements,
				LoudnessNorm:        cfg.LoudnessNorm,
				CacheDir:            cfg.CacheDir,
				CacheMaxMB:          cfg.CacheMaxMB,
				Quality:             cfg.Quality,
				Volume:              cfg.Volume,
				PlayMode:            cfg.PlayMode,
				LyricEnabled:        cfg.Lyric.Enabled,
				MenuBarLyricEnabled: cfg.Lyric.MenuBarEnabled,
				MenuBarFixed:        cfg.Lyric.MenuBarFixed,
				MenuBarWidth:        cfg.Lyric.MenuBarWidth,
				LyricLocked:         cfg.Lyric.Locked,
				LyricWidth:          cfg.Lyric.Width,
				LyricFontSize:       cfg.Lyric.FontSize,
				LyricFontFamily:     cfg.Lyric.FontFamily,
				LyricFontWeight:     cfg.Lyric.FontWeight,
				LyricHighlightColor: cfg.Lyric.HighlightColor,
				LyricNormalColor:    cfg.Lyric.NormalColor,
				LyricSubColor:       cfg.Lyric.SubColor,
				LyricOutlineColor:   cfg.Lyric.OutlineColor,
				LyricOutlineEnabled: cfg.Lyric.OutlineEnabled,
				LyricOutlineWidth:   cfg.Lyric.OutlineWidth,
				DoubleLine:          cfg.Lyric.DoubleLine,
				TripleClick:         cfg.Lyric.TripleClickControl,
				OffsetMs:            cfg.Lyric.OffsetMs,
				Hotkeys:             cfg.Hotkeys,
			},
			navHistory:          []navEntry{{kind: routeHome}},
			navIdx:              0,
			exploreCategory:     "全部",
			searchType:          1,
			coverScale:          0.95,
			npChromeAlpha:       1.0,
			winMode:             initWinMode,
			preFullscreenMode:   app.Windowed,
			restoreW:            initRestoreW,
			restoreH:            initRestoreH,
			winState:            initWinState,
			lastSavedWinState:   initWinState,
			lastPxPerDp:         dpiScale,
			sysDark:             sysDark,
			themeMix:            initThemeMix,
			themeMixReady:       true,
			widgetAnims:         make(map[*widget.Clickable]*widgetAnim),
			listScrollAnims:     make(map[*widget.List]*listScrollState),
			preMuteVol:          preMuteVol,
			fontPickerTarget:    "lyric",
			lastAnimTime:        time.Now(),
			uiAnimTime:          time.Now(),
			lastPtrActivity:     time.Now(),
			routeAnim:           1,
			lyricActiveFlash:    1,
			lastLyricLine:       -1,
			lastSyncedHexTarget: -1,
		}
		applyThemePalette(a.th, lerpPalette(lightPalette(), darkPalette(), a.themeMix))
		a.searchEditor.SingleLine = true
		a.searchEditor.Submit = true
		a.playlistSearchEditor.SingleLine = true
		a.cloudSearchEditor.SingleLine = true
		a.createPlEditor.SingleLine = true
		a.createPlEditor.Submit = true
		a.cacheDirEditor.SingleLine = true
		a.cacheDirEditor.Submit = true
		a.cacheMaxEditor.SingleLine = true
		a.cacheMaxEditor.Submit = true
		a.menuWidthEditor.SingleLine = true
		a.menuWidthEditor.Submit = true
		a.menuWidthEditor.Filter = "0123456789"
		a.lyricColorEditor.SingleLine = true
		a.lyricColorEditor.Submit = true
		a.fontSearchEditor.SingleLine = true
		a.fontSearchEditor.Submit = true
		a.fontCustomEditor.SingleLine = true
		a.fontCustomEditor.Submit = true

		a.homeList.List.Axis = layout.Vertical
		a.exploreList.List.Axis = layout.Vertical
		a.libList.List.Axis = layout.Vertical
		a.detailList.List.Axis = layout.Vertical
		a.searchTrackList.List.Axis = layout.Vertical
		a.searchGridList.List.Axis = layout.Vertical
		a.cloudTrackList.List.Axis = layout.Vertical
		a.queueList.List.Axis = layout.Vertical
		a.settingsList.List.Axis = layout.Vertical
		a.addPlList.List.Axis = layout.Vertical
		a.lyricList.List.Axis = layout.Vertical
		a.fontPickerList.List.Axis = layout.Vertical
		a.accentHexEditor.SingleLine = true
		a.initLoginModalWidgets()

		a.covers = NewCoverManager(func() {
			w.Invalidate()
		})
		w.Option(winOpts...)

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go a.subscribeLoop(ctx)
		go func() {
			ticker := time.NewTicker(1500 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					a.mu.Lock()
					isSysTheme := config.NormalizeTheme(a.snap.Theme) == "system"
					isSysAccent := config.NormalizeAccentColor(a.snap.AccentColor) == "system"
					a.mu.Unlock()
					var cur bool
					var sr, sg, sb uint8
					var sok bool
					if isSysTheme {
						cur = platformIsSystemDark()
					}
					if isSysAccent {
						sr, sg, sb, sok = platformSystemAccent()
					}
					newSysAc := color.NRGBA{R: sr, G: sg, B: sb, A: 255}
					a.mu.Lock()
					changed := false
					if isSysTheme && cur != a.sysDark {
						a.sysDark = cur
						changed = true
					}
					accentChanged := false
					if isSysAccent && (sok != a.sysAccentOK || (sok && a.sysAccent != newSysAc)) {
						a.sysAccent = newSysAc
						a.sysAccentOK = sok
						accentChanged = true
					}
					a.mu.Unlock()
					if (changed && isSysTheme) || (accentChanged && isSysAccent) {
						w.Invalidate()
					}
					a.syncWindowState(false)
				}
			}
		}()
		a.ensureHomeLoaded()
		if initRoute == routeSettings {
			a.showNowPlaying = false
			a.queueOpen = false
			a.navigateTo(navEntry{kind: routeSettings})
			a.routeAnim = 1
		}

		var ops op.Ops
		for {
			ev := w.Event()
			switch e := ev.(type) {
			case *app.ClosingEvent:
				a.unsuspendHotkeysSyncIfRecording()
				a.setRecordingAction("")
				a.restoreFullscreenLyricIfNeeded(true)
				a.syncWindowState(true)
			case app.DestroyEvent:
				a.unsuspendHotkeysSyncIfRecording()
				a.setRecordingAction("")
				a.closeQRModal()
				a.restoreFullscreenLyricIfNeeded(true)
				a.syncWindowState(true)
				if platformExitOnDestroy() {
					os.Exit(0)
				}
			case app.ConfigEvent:
				platformHandleViewEvent(a, e)
				if modeChanged, sizeChanged, darkChanged := a.handleConfigEvent(e); modeChanged || sizeChanged || darkChanged {
					w.Invalidate()
				}
			case app.FrameEvent:
				if e.Metric.PxPerDp > 0 {
					a.mu.Lock()
					dpiChanged := math.Abs(float64(e.Metric.PxPerDp-a.lastPxPerDp)) > 1e-4
					a.lastPxPerDp = e.Metric.PxPerDp
					a.mu.Unlock()
					if dpiChanged {
						if opts := platformMinSizeOptions(); len(opts) > 0 {
							w.Option(opts...)
						}
					}
				}
				a.frameRawSize = e.Size
				a.frameInsetOff = image.Pt(e.Metric.Dp(e.Insets.Left), e.Metric.Dp(e.Insets.Top))
				gtx := app.NewContext(&ops, e)
				a.handleGlobalKeys(gtx)
				a.renderFrame(gtx)
				e.Frame(gtx.Ops)
			default:
				platformHandleViewEvent(a, ev)
			}
		}
	}()
	app.Main()
}

func (a *App) handleConfigEvent(e app.ConfigEvent) (modeChanged, sizeChanged, darkChanged bool) {
	if !e.Config.Focused && a.recordingAction != "" {
		a.setRecordingAction("")
	}
	curSysDark := platformIsSystemDark()

	a.mu.Lock()
	hwnd := a.hwnd
	pxPerDp := a.lastPxPerDp
	a.mu.Unlock()

	var placementFullscreen bool
	var havePlacement bool
	if pxPerDp <= 0 && hwnd != 0 {
		if nx, ny, nw, nh, _, _, fs, ok := platformQueryPlacement(hwnd); ok {
			placementFullscreen = fs
			havePlacement = true
			pxPerDp = platformDPIForPlacement(hwnd, nx, ny, nw, nh)
		} else {
			pxPerDp = platformDPIForPlacement(hwnd, 0, 0, 0, 0)
		}
	}

	a.mu.Lock()
	prevMode := a.winMode
	if a.lastPxPerDp > 0 {
		pxPerDp = a.lastPxPerDp
	} else if pxPerDp > 0 {
		a.lastPxPerDp = pxPerDp
	}
	modeChanged = e.Config.Mode != prevMode
	sizeChanged = e.Config.Size != a.lastWinSize
	darkChanged = curSysDark != a.sysDark
	a.winMode = e.Config.Mode
	a.lastWinSize = e.Config.Size
	a.sysDark = curSysDark
	notFullscreen := e.Config.Mode != app.Fullscreen && prevMode != app.Fullscreen && (!havePlacement || !placementFullscreen)
	if e.Config.Mode == app.Windowed && prevMode == app.Windowed && notFullscreen && pxPerDp > 0 && e.Config.Size.X > 0 && e.Config.Size.Y > 0 {
		a.restoreW = unit.Dp(float32(e.Config.Size.X) / pxPerDp)
		a.restoreH = unit.Dp(float32(e.Config.Size.Y) / pxPerDp)
	}
	a.mu.Unlock()

	if modeChanged {
		a.onWindowModeChange(e.Config.Mode)
	}
	if modeChanged && e.Config.Mode != app.Fullscreen && e.Config.Mode != app.Minimized {
		a.restoreFullscreenLyricIfNeeded(false)
	}
	a.syncWindowState(false)
	if modeChanged {
		a.lastPtrActivity = time.Now()
	}
	return modeChanged, sizeChanged, darkChanged
}

func (a *App) currentEntryLocked() navEntry {
	if a.navIdx >= 0 && a.navIdx < len(a.navHistory) {
		return a.navHistory[a.navIdx]
	}
	return navEntry{kind: routeHome}
}

func (a *App) currentEntry() navEntry {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.currentEntryLocked()
}

func (a *App) isShowNowPlaying() bool {
	a.mu.Lock()
	open := a.showNowPlaying
	a.mu.Unlock()
	return open
}

func (a *App) setShowNowPlaying(open bool) {
	a.mu.Lock()
	a.showNowPlaying = open
	a.mu.Unlock()
	if !open {
		a.npSeeking = false
		a.mobNpShowLyrics = false
	}
}

func (a *App) toggleShowNowPlaying() {
	a.mu.Lock()
	a.showNowPlaying = !a.showNowPlaying
	open := a.showNowPlaying
	a.mu.Unlock()
	if !open {
		a.npSeeking = false
	}
}

func (a *App) navCapabilities() (canBack, canFwd bool) {
	a.mu.Lock()
	canBack = a.navIdx > 0
	canFwd = a.navIdx+1 < len(a.navHistory)
	a.mu.Unlock()
	return canBack, canFwd
}

func topTabOrder(k routeKind) int {
	switch k {
	case routeHome:
		return 0
	case routeExplore:
		return 1
	case routeLibrary:
		return 2
	case routeCloud:
		return 3
	default:
		return -1
	}
}

func (a *App) invalidate() {
	if a.win != nil {
		a.win.Invalidate()
	}
}

func (a *App) triggerRouteAnim(dir int) {
	a.routeAnim = 0
	a.routeAnimDir = dir
	if a.win != nil {
		a.invalidate()
	}
}

func (a *App) navigateTo(entry navEntry) {
	a.queueOpen = false
	a.qualityMenuOpen = false
	a.userMenuOpen = false
	a.ctxMenu = nil
	a.npSeeking = false
	a.setRecordingAction("")

	a.mu.Lock()
	a.showNowPlaying = false
	cur := a.currentEntryLocked()
	if sameNavEntry(cur, entry) {
		a.mu.Unlock()
		a.loadRouteData(entry)
		return
	}
	dir := 1
	curTab := topTabOrder(cur.kind)
	nextTab := topTabOrder(entry.kind)
	if curTab >= 0 && nextTab >= 0 {
		if nextTab < curTab {
			dir = -1
		} else {
			dir = 1
		}
	} else if nextTab >= 0 && curTab < 0 {
		dir = -1
	}
	if a.navIdx+1 < len(a.navHistory) {
		a.navHistory = append([]navEntry(nil), a.navHistory[:a.navIdx+1]...)
	}
	a.navHistory = append(a.navHistory, entry)
	if len(a.navHistory) > 40 {
		a.navHistory = append([]navEntry(nil), a.navHistory[len(a.navHistory)-40:]...)
	}
	a.navIdx = len(a.navHistory) - 1
	a.mu.Unlock()

	a.triggerRouteAnim(dir)
	a.loadRouteData(entry)
}

func (a *App) canGoBack() bool {
	a.mu.Lock()
	ok := a.navIdx > 0
	a.mu.Unlock()
	return ok
}

func (a *App) goBack() {
	a.mu.Lock()
	if a.navIdx <= 0 {
		a.mu.Unlock()
		return
	}
	a.navIdx--
	a.showNowPlaying = false
	cur := a.currentEntryLocked()
	a.mu.Unlock()

	a.npSeeking = false
	a.qualityMenuOpen = false
	a.userMenuOpen = false
	a.ctxMenu = nil
	a.setRecordingAction("")
	a.triggerRouteAnim(-1)
	a.loadRouteData(cur)
}

func (a *App) goForward() {
	a.mu.Lock()
	if a.navIdx+1 >= len(a.navHistory) {
		a.mu.Unlock()
		return
	}
	a.navIdx++
	a.showNowPlaying = false
	cur := a.currentEntryLocked()
	a.mu.Unlock()

	a.npSeeking = false
	a.qualityMenuOpen = false
	a.userMenuOpen = false
	a.ctxMenu = nil
	a.setRecordingAction("")
	a.triggerRouteAnim(1)
	a.loadRouteData(cur)
}

func sameNavEntry(x, y navEntry) bool {
	if x.kind != y.kind {
		return false
	}
	switch x.kind {
	case routePlaylist:
		var xid, yid int64
		if x.playlist != nil {
			xid = x.playlist.ID
		}
		if y.playlist != nil {
			yid = y.playlist.ID
		}
		return xid == yid
	case routeAlbum:
		var xid, yid int64
		if x.album != nil {
			xid = x.album.ID
		}
		if y.album != nil {
			yid = y.album.ID
		}
		return xid == yid
	case routeArtist:
		var xid, yid int64
		if x.artist != nil {
			xid = x.artist.ID
		}
		if y.artist != nil {
			yid = y.artist.ID
		}
		return xid == yid
	case routeSearch:
		return x.query == y.query && x.searchTy == y.searchTy
	default:
		return true
	}
}

func (a *App) loadRouteData(e navEntry) {
	switch e.kind {
	case routeHome:
		a.ensureHomeLoaded()
	case routeExplore:
		a.ensureExploreLoaded()
	case routeLibrary:
		a.ensureLikedLoaded()
	case routeCloud:
		a.ensureCloudLoaded()
	case routeDaily:
		a.ensureDailyLoaded()
	case routePlaylist:
		if e.playlist != nil {
			a.mu.Lock()
			same := a.selectedPlaylist != nil && a.selectedPlaylist.ID == e.playlist.ID && (len(a.playlistTracks) > 0 || a.playlistTrackLoading)
			a.mu.Unlock()
			if !same {
				a.loadPlaylistDetail(*e.playlist)
			}
		}
	case routeAlbum:
		if e.album != nil {
			a.mu.Lock()
			same := a.selectedAlbum != nil && a.selectedAlbum.ID == e.album.ID && (len(a.albumTracks) > 0 || a.albumLoading)
			a.mu.Unlock()
			if !same {
				a.loadAlbumDetail(*e.album)
			}
		}
	case routeArtist:
		if e.artist != nil {
			a.mu.Lock()
			same := a.selectedArtist != nil && a.selectedArtist.ID == e.artist.ID && (len(a.artistTracks) > 0 || a.artistLoading)
			a.mu.Unlock()
			if !same {
				a.loadArtistDetail(*e.artist)
			}
		}
	case routeSettings:
		a.refreshAudioStatus()
	}
}

func (a *App) refreshAudioStatus() {
	a.mu.Lock()
	if a.audioStatusLoading {
		a.mu.Unlock()
		return
	}
	a.audioStatusLoading = true
	a.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		st, err := a.client.AudioStatus(ctx)
		a.mu.Lock()
		a.audioStatusLoading = false
		if err == nil {
			a.audioDevices = append([]protocol.AudioDevice(nil), st.Devices...)
			if st.ActiveDeviceID != "" {
				a.snap.AudioDeviceID = st.ActiveDeviceID
			}
			a.snap.SystemVolumePercent = st.SystemVolumePercent
			a.snap.SystemMuted = st.SystemMuted
			a.snap.SpatialAudioActive = st.SpatialAudioActive
		}
		a.mu.Unlock()
		a.invalidate()
	}()
}

func (a *App) snapshotView() frameView {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.themeMixReady {
		if resolveEffectiveDark(a.snap.Theme, a.sysDark) {
			a.themeMix = 1
		} else {
			a.themeMix = 0
		}
		a.themeMixReady = true
	}
	var pal ThemePalette
	switch {
	case a.themeMix <= 0.001:
		pal = paletteForThemeWithAccentAndSysDark("light", a.snap.AccentColor, false, a.sysAccent, a.sysAccentOK, a.albumAccentCur, a.albumAccentOK)
	case a.themeMix >= 0.999:
		pal = paletteForThemeWithAccentAndSysDark("dark", a.snap.AccentColor, true, a.sysAccent, a.sysAccentOK, a.albumAccentCur, a.albumAccentOK)
	default:
		lightPal := paletteForThemeWithAccentAndSysDark("light", a.snap.AccentColor, false, a.sysAccent, a.sysAccentOK, a.albumAccentCur, a.albumAccentOK)
		darkPal := paletteForThemeWithAccentAndSysDark("dark", a.snap.AccentColor, true, a.sysAccent, a.sysAccentOK, a.albumAccentCur, a.albumAccentOK)
		pal = lerpPalette(lightPal, darkPal, a.themeMix)
	}
	return frameView{
		pal:                     pal,
		snap:                    a.snap,
		asyncErr:                a.asyncErr,
		bootDisableHWAccel:      a.bootDisableHWAccel,
		hwAccelToggled:          a.hwAccelToggled,
		route:                   a.currentEntryLocked().kind,
		homeLoaded:              a.homeLoaded,
		homeLoading:             a.homeLoading,
		dailySongs:              a.dailySongs,
		dailyLoading:            a.dailyLoading,
		recommendPlaylists:      a.recommendPlaylists,
		toplists:                a.toplists,
		fmTracks:                a.fmTracks,
		fmIndex:                 a.fmIndex,
		fmLoading:               a.fmLoading,
		exploreCategory:         a.exploreCategory,
		exploreLoadedCat:        a.exploreLoadedCat,
		exploreLoading:          a.exploreLoading,
		explorePlaylists:        a.explorePlaylists,
		likedLoaded:             a.likedLoaded,
		likedLoading:            a.likedLoading,
		likedTracks:             a.likedTracks,
		playlistsLoaded:         a.playlistsLoaded,
		playlistsLoading:        a.playlistsLoading,
		playlists:               a.playlists,
		selectedPlaylist:        a.selectedPlaylist,
		playlistTracks:          a.playlistTracks,
		playlistTrackIdx:        a.playlistTrackIdx,
		playlistTrackLoading:    a.playlistTrackLoading,
		locateFlashID:           a.locateFlashID,
		locateFlashAnim:         a.locateFlashAnim,
		selectedAlbum:           a.selectedAlbum,
		albumTracks:             a.albumTracks,
		albumLoading:            a.albumLoading,
		selectedArtist:          a.selectedArtist,
		artistTracks:            a.artistTracks,
		artistAlbums:            a.artistAlbums,
		artistTab:               a.artistTab,
		artistLoading:           a.artistLoading,
		subAlbumsLoaded:         a.subAlbumsLoaded,
		subAlbumsLoading:        a.subAlbumsLoading,
		subAlbums:               a.subAlbums,
		subArtistsLoaded:        a.subArtistsLoaded,
		subArtistsLoading:       a.subArtistsLoading,
		subArtists:              a.subArtists,
		recentSongsLoaded:       a.recentSongsLoaded,
		recentSongsLoading:      a.recentSongsLoading,
		recentSongs:             a.recentSongs,
		heartModeLoading:        a.heartModeLoading,
		cloudLoaded:             a.cloudLoaded,
		cloudLoading:            a.cloudLoading,
		cloudTotal:              a.cloudTotal,
		cloudHasMore:            a.cloudHasMore,
		cloudTracks:             a.cloudTracks,
		cloudTrackIdx:           a.cloudTrackIdx,
		searchQuery:             a.searchQuery,
		searchType:              a.searchType,
		searchLoading:           a.searchLoading,
		searchSongs:             a.searchSongs,
		searchPlaylists:         a.searchPlaylists,
		searchAlbums:            a.searchAlbums,
		searchArtists:           a.searchArtists,
		qrVisible:            a.qrVisible,
		qrOp:                 a.qrOp,
		qrReady:              a.qrReady,
		qrStatus:             a.qrStatus,
		loginTab:             a.loginTab,
		loginSubmitting:      a.loginSubmitting,
		captchaSending:       a.captchaSending,
		captchaCooldownUntil: a.captchaCooldownUntil,
		loginErrMsg:          a.loginErrMsg,
		loginInfoMsg:         a.loginInfoMsg,
		queueOpen:            a.queueOpen,
		queueShowOrig:           a.queueShowOrig,
		createPlVisible:         a.createPlVisible,
		createPlPrivate:         a.createPlPrivate,
		createPlSubmitting:      a.createPlSubmitting,
		recordingAction:         a.recordingAction,
		lyricColorTarget:        a.lyricColorTarget,
		fontPickerVisible:       a.fontPickerVisible,
		fontPickerLoading:       a.fontPickerLoading,
		fontPickerTarget:        a.fontPickerTarget,
		systemFonts:             a.systemFonts,
		filteredFonts:           a.filteredFonts,
		audioDevices:            a.audioDevices,
		audioDeviceDropdownOpen: a.audioDeviceDropdownOpen,
		audioStatusLoading:      a.audioStatusLoading,
		winMode:                 a.winMode,
		routeAnim:               a.routeAnim,
		routeAnimDir:            a.routeAnimDir,
		npAnim:                  a.npAnim,
		queueAnim:               a.queueAnim,
		qualityMenuOpen:         a.qualityMenuOpen,
		qualityMenuDown:         a.qualityMenuDown,
		qualityMenuAnim:         a.qualityMenuAnim,
		ctxMenuAnim:             a.ctxMenuAnim,
		modalAnim:               a.modalAnim,
		userMenuOpen:            a.userMenuOpen,
		userMenuAnim:            a.userMenuAnim,
		updateChecking:          a.updateChecking,
		updateApplying:          a.updateApplying,
		updateStatus:            a.updateStatus,
		updateErr:               a.updateErr,
		updateRelease:           a.updateRelease,
		updateAvailable:         a.updateAvailable,
		updateDownloading:       a.updateDownloading,
		updateProgress:          a.updateProgress,
		updateDownloadedPath:    a.updateDownloadedPath,
	}
}

func (a *App) isAnyEditorFocused(gtx layout.Context) bool {
	return gtx.Focused(&a.searchEditor) ||
		gtx.Focused(&a.playlistSearchEditor) ||
		gtx.Focused(&a.cloudSearchEditor) ||
		gtx.Focused(&a.cacheDirEditor) ||
		gtx.Focused(&a.cacheMaxEditor) ||
		gtx.Focused(&a.menuWidthEditor) ||
		gtx.Focused(&a.lyricColorEditor) ||
		gtx.Focused(&a.accentHexEditor) ||
		gtx.Focused(&a.fontSearchEditor) ||
		gtx.Focused(&a.fontCustomEditor) ||
		gtx.Focused(&a.createPlEditor) ||
		gtx.Focused(&a.loginCountryEd) ||
		gtx.Focused(&a.loginPhoneEd) ||
		gtx.Focused(&a.loginCaptchaEd) ||
		gtx.Focused(&a.loginAccountEd) ||
		gtx.Focused(&a.loginPasswordEd)
}

func (a *App) handleGlobalKeys(gtx layout.Context) {
	if a.recordingAction != "" {
		for {
			ev, ok := gtx.Event(key.Filter{
				Optional: key.ModCtrl | key.ModAlt | key.ModShift | key.ModSuper,
			})
			if !ok {
				break
			}
			ke, ok := ev.(key.Event)
			if !ok || ke.State != key.Press {
				continue
			}
			if ke.Name == key.NameEscape {
				a.setRecordingAction("")
				break
			}
			if mods, vk, label, valid := gioKeyToWin32(ke); valid {
				action := a.recordingAction
				a.recordingAction = ""
				a.sendControl(protocol.ControlRequest{
					Action:       "set_hotkey",
					HotkeyAction: action,
					Hotkey: &config.HotkeyBinding{
						Modifiers: mods,
						VK:        vk,
						Label:     label,
					},
				})
				a.invalidate()
				break
			}
		}
		return
	}

	a.mu.Lock()
	curKind := a.currentEntryLocked().kind
	npOpen := a.showNowPlaying
	qrOpen := a.qrVisible
	canBack := a.navIdx > 0
	a.mu.Unlock()

	var filterBuf [18]event.Filter
	filters := filterBuf[:0]
	filters = append(filters,
		key.Filter{Name: key.NameEscape},
		key.Filter{Name: key.NameF1},
		key.Filter{Name: key.NameF2},
		key.Filter{Name: key.NameF3},
		key.Filter{Name: key.NameF4},
		key.Filter{Name: key.NameF5},
		key.Filter{Name: key.NameF6},
		key.Filter{Name: key.NameF7},
		key.Filter{Name: key.NameF8},
		key.Filter{Name: key.NameF11},
		key.Filter{Name: key.NameF12},
	)
	if !a.isAnyEditorFocused(gtx) && !a.fontPickerVisible && !a.createPlVisible {
		filters = append(filters, key.Filter{Name: key.NameSpace})
	}
	if curKind == routeSettings && !npOpen && !a.fontPickerVisible {
		filters = append(filters,
			key.Filter{Name: key.NamePageDown},
			key.Filter{Name: key.NamePageUp},
		)
	}
	if (curKind == routePlaylist || curKind == routeCloud) && !npOpen && !a.fontPickerVisible && !a.createPlVisible && a.addTargetTrack == nil && !qrOpen {
		filters = append(filters, key.Filter{Name: "F", Required: key.ModCtrl})
	}
	canConsumeBack := a.qualityMenuOpen || a.userMenuOpen || a.ctxMenu != nil || a.audioDeviceDropdownOpen || a.npBgDropdownOpen || qrOpen ||
		a.fontPickerVisible || a.addTargetTrack != nil || a.createPlVisible || a.queueOpen ||
		npOpen || a.isAnyEditorFocused(gtx) ||
		(curKind == routePlaylist && a.playlistSearchQuery != "") ||
		(curKind == routeCloud && a.cloudSearchQuery != "") ||
		canBack
	if canConsumeBack {
		filters = append(filters, key.Filter{Name: key.NameBack})
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		switch ke.Name {
		case "F":
			if ke.Modifiers.Contain(key.ModCtrl) && !a.isShowNowPlaying() {
				switch a.currentEntry().kind {
				case routePlaylist:
					gtx.Execute(key.FocusCmd{Tag: &a.playlistSearchEditor})
				case routeCloud:
					gtx.Execute(key.FocusCmd{Tag: &a.cloudSearchEditor})
				}
			}
		case key.NameSpace:
			if !a.isAnyEditorFocused(gtx) {
				// Clear Clickable focus so Space toggles playback instead of re-clicking focused buttons.
				gtx.Execute(key.FocusCmd{Tag: nil})
				a.sendControl(protocol.ControlRequest{Action: "toggle"})
			}
		case key.NameEscape:
			a.mu.Lock()
			qrOpen := a.qrVisible
			isFullscreen := a.winMode == app.Fullscreen
			npOpen := a.showNowPlaying
			a.mu.Unlock()
			switch {
			case a.qualityMenuOpen:
				a.qualityMenuOpen = false
			case a.userMenuOpen:
				a.userMenuOpen = false
			case a.ctxMenu != nil:
				a.ctxMenu = nil
			case qrOpen:
				a.closeQRModal()
			case a.fontPickerVisible:
				a.fontPickerVisible = false
			case a.addTargetTrack != nil:
				a.addTargetTrack = nil
			case a.createPlVisible:
				a.createPlVisible = false
			case gtx.Focused(&a.playlistSearchEditor):
				a.playlistSearchEditor.SetText("")
				a.playlistSearchQuery = ""
				a.detailList.List.Position = layout.Position{First: 0, Offset: 0}
				gtx.Execute(key.FocusCmd{Tag: nil})
			case gtx.Focused(&a.cloudSearchEditor):
				a.cloudSearchEditor.SetText("")
				a.cloudSearchQuery = ""
				a.cloudTrackList.List.Position = layout.Position{First: 0, Offset: 0}
				gtx.Execute(key.FocusCmd{Tag: nil})
			case a.queueOpen:
				a.queueOpen = false
			case isFullscreen:
				a.toggleFullscreen()
			case npOpen:
				a.setShowNowPlaying(false)
			}
		case key.NameBack:
			a.mu.Lock()
			qrOpenNow := a.qrVisible
			npOpenNow := a.showNowPlaying
			a.mu.Unlock()
			switch {
			case a.qualityMenuOpen:
				a.qualityMenuOpen = false
			case a.userMenuOpen:
				a.userMenuOpen = false
			case a.ctxMenu != nil:
				a.ctxMenu = nil
			case a.audioDeviceDropdownOpen:
				a.audioDeviceDropdownOpen = false
			case a.npBgDropdownOpen:
				a.npBgDropdownOpen = false
			case qrOpenNow:
				a.closeQRModal()
			case a.fontPickerVisible:
				a.fontPickerVisible = false
			case a.addTargetTrack != nil:
				a.addTargetTrack = nil
			case a.createPlVisible:
				a.createPlVisible = false
			case a.queueOpen:
				a.queueOpen = false
			case npOpenNow && a.mobNpShowLyrics:
				a.mobNpShowLyrics = false
			case npOpenNow:
				a.setShowNowPlaying(false)
			case gtx.Focused(&a.playlistSearchEditor) || (a.currentEntry().kind == routePlaylist && a.playlistSearchQuery != ""):
				a.playlistSearchEditor.SetText("")
				a.playlistSearchQuery = ""
				a.detailList.List.Position = layout.Position{First: 0, Offset: 0}
				gtx.Execute(key.FocusCmd{Tag: nil})
			case gtx.Focused(&a.cloudSearchEditor) || (a.currentEntry().kind == routeCloud && a.cloudSearchQuery != ""):
				a.cloudSearchEditor.SetText("")
				a.cloudSearchQuery = ""
				a.cloudTrackList.List.Position = layout.Position{First: 0, Offset: 0}
				gtx.Execute(key.FocusCmd{Tag: nil})
			case a.isAnyEditorFocused(gtx):
				gtx.Execute(key.FocusCmd{Tag: nil})
			case a.canGoBack():
				a.goBack()
			}
		case key.NameF1:
			a.navigateTo(navEntry{kind: routeHome})
		case key.NameF2:
			a.navigateTo(navEntry{kind: routeExplore})
		case key.NameF3:
			a.navigateTo(navEntry{kind: routeLibrary})
		case key.NameF4:
			a.navigateTo(navEntry{kind: routeCloud})
		case key.NameF5:
			a.navigateTo(navEntry{kind: routeSettings})
		case key.NameF6:
			a.qualityMenuOpen = false
			a.queueOpen = false
			a.toggleShowNowPlaying()
		case key.NameF7:
			if a.isShowNowPlaying() {
				a.toggleQualityMenu(true, gtx.Constraints.Max.X-gtx.Dp(unit.Dp(242)))
			} else {
				a.toggleQualityMenu(false, gtx.Constraints.Max.X-gtx.Dp(unit.Dp(248)))
			}
		case key.NameF8:
			a.queueOpen = !a.queueOpen
			if a.queueOpen {
				a.refreshState()
			}
		case key.NameF11, key.NameF12:
			a.toggleFullscreen()
		case key.NamePageDown:
			if a.currentEntry().kind == routeSettings {
				a.settingsJumpFrames = 0
				a.settingsList.List.Position.First = 6
				a.settingsList.List.Position.Offset = 0
			}
		case key.NamePageUp:
			if a.currentEntry().kind == routeSettings {
				a.settingsJumpFrames = 0
				a.settingsList.List.Position.First = 0
				a.settingsList.List.Position.Offset = 0
			}
		}
	}
}

func gioKeyToWin32(ke key.Event) (uint32, uint32, string, bool) {
	switch ke.Name {
	case key.NameCtrl, key.NameShift, key.NameAlt, key.NameSuper, key.NameCommand, "":
		return 0, 0, "", false
	}

	var mods uint32
	var modParts []string
	if ke.Modifiers.Contain(key.ModCtrl) {
		mods |= config.ModControl
		modParts = append(modParts, "Ctrl")
	}
	if ke.Modifiers.Contain(key.ModAlt) {
		mods |= config.ModAlt
		modParts = append(modParts, "Alt")
	}
	if ke.Modifiers.Contain(key.ModShift) {
		mods |= config.ModShift
		modParts = append(modParts, "Shift")
	}
	if ke.Modifiers.Contain(key.ModSuper) || ke.Modifiers.Contain(key.ModCommand) {
		mods |= config.ModWin
		modParts = append(modParts, "Win")
	}

	vk, keyLabel := gioNameToVK(ke.Name)
	if vk == 0 {
		return 0, 0, "", false
	}
	isFn := vk >= 0x70 && vk <= 0x7B
	if mods == 0 && !isFn {
		return 0, 0, "", false
	}
	modParts = append(modParts, keyLabel)
	return mods, vk, strings.Join(modParts, "+"), true
}

func gioNameToVK(name key.Name) (uint32, string) {
	switch name {
	case key.NameSpace:
		return 0x20, "Space"
	case key.NameLeftArrow:
		return 0x25, "Left"
	case key.NameUpArrow:
		return 0x26, "Up"
	case key.NameRightArrow:
		return 0x27, "Right"
	case key.NameDownArrow:
		return 0x28, "Down"
	case key.NameReturn, key.NameEnter:
		return 0x0D, "Enter"
	case key.NameHome:
		return 0x24, "Home"
	case key.NameEnd:
		return 0x23, "End"
	case key.NamePageUp:
		return 0x21, "PageUp"
	case key.NamePageDown:
		return 0x22, "PageDown"
	case key.NameDeleteForward:
		return 0x2E, "Delete"
	case key.NameF1:
		return 0x70, "F1"
	case key.NameF2:
		return 0x71, "F2"
	case key.NameF3:
		return 0x72, "F3"
	case key.NameF4:
		return 0x73, "F4"
	case key.NameF5:
		return 0x74, "F5"
	case key.NameF6:
		return 0x75, "F6"
	case key.NameF7:
		return 0x76, "F7"
	case key.NameF8:
		return 0x77, "F8"
	case key.NameF9:
		return 0x78, "F9"
	case key.NameF10:
		return 0x79, "F10"
	case key.NameF11:
		return 0x7A, "F11"
	case key.NameF12:
		return 0x7B, "F12"
	}
	runes := []rune(string(name))
	if len(runes) != 1 {
		return 0, ""
	}
	r := unicode.ToUpper(runes[0])
	if r >= 'A' && r <= 'Z' {
		return uint32(r), string(r)
	}
	if r >= '0' && r <= '9' {
		return uint32(r), string(r)
	}
	switch r {
	case '!':
		return '1', "1"
	case '@':
		return '2', "2"
	case '#':
		return '3', "3"
	case '$':
		return '4', "4"
	case '%':
		return '5', "5"
	case '^':
		return '6', "6"
	case '&':
		return '7', "7"
	case '*':
		return '8', "8"
	case '(':
		return '9', "9"
	case ')':
		return '0', "0"
	case '-', '_':
		return 0xBD, "-"
	case '=', '+':
		return 0xBB, "="
	case '[', '{':
		return 0xDB, "["
	case ']', '}':
		return 0xDD, "]"
	case ';', ':':
		return 0xBA, ";"
	case '\'', '"':
		return 0xDE, "'"
	case ',', '<':
		return 0xBC, ","
	case '.', '>':
		return 0xBE, "."
	case '/', '?':
		return 0xBF, "/"
	case '`', '~':
		return 0xC0, "`"
	}
	return 0, ""
}

func (a *App) renderFrame(gtx layout.Context) {
	a.mu.Lock()
	pendingNav := a.pendingNav
	a.pendingNav = nil
	pendingBack := a.pendingBack
	a.pendingBack = false
	createDone := a.createPlDone
	a.createPlDone = false
	loginClear := a.pendingLoginClear
	a.pendingLoginClear = false
	pendingUIFont := a.pendingUIFont
	a.pendingUIFont = nil
	uiFam := a.snap.UIFontFamily
	uiW := a.snap.UIFontWeight
	npFam := a.snap.NPLyricFontFamily
	npW := a.snap.NPLyricFontWeight
	themeName := a.snap.Theme
	sysDark := a.sysDark
	qrVisibleNow := a.qrVisible
	curTrack := a.snap.Current
	accentMode := config.NormalizeAccentColor(a.snap.AccentColor)
	a.mu.Unlock()

	if a.pendingDetailScrollReset {
		a.pendingDetailScrollReset = false
		a.detailList.List.Position = layout.Position{}
	}
	if pendingUIFont != nil {
		uiFam = *pendingUIFont
	}
	normUIFam := strings.TrimSpace(uiFam)
	normUIW := config.NormalizeUIFontWeight(uiW)
	normNPFam := strings.TrimSpace(npFam)
	normNPW := config.NormalizeNPLyricFontWeight(npW)
	if pendingUIFont != nil || !a.lastFontInit || a.lastUIFam != normUIFam || a.lastUIWeight != normUIW || a.lastNPFam != normNPFam || a.lastNPWeight != normNPW {
		a.uiTypeface, a.lyricTypeface = UpdateThemeFonts(a.th, uiFam, uiW, npFam, npW)
		a.lastFontInit = true
		a.lastUIFam = normUIFam
		a.lastUIWeight = normUIW
		a.lastNPFam = normNPFam
		a.lastNPWeight = normNPW
	}
	if createDone {
		a.createPlVisible = false
		a.createPlEditor.SetText("")
	}
	if loginClear {
		a.resetSensitiveLoginEditors()
	}
	if pendingBack {
		a.goBack()
	}
	if pendingNav != nil {
		if pendingNav.kind == routeSearch && pendingNav.query != "" {
			a.pendingSourceLocate = false
			a.pendingSourceRoute = routeHome
			a.pendingSourceTrackID = 0
			a.searchEditor.SetText(pendingNav.query)
			a.runSearchWithQuery(pendingNav.query, pendingNav.searchTy)
		} else {
			a.navigateTo(*pendingNav)
		}
	}

	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: &a.rootPtrTag,
			Kinds:  pointer.Press,
		})
		if !ok {
			break
		}
		if pe, ok := ev.(pointer.Event); ok {
			if pe.Kind == pointer.Press && pe.Buttons.Contain(pointer.ButtonSecondary) {
				a.lastPtrPos = pe.Position.Round()
			}
		}
	}

	now := gtx.Now
	if a.lastPtrActivity.IsZero() {
		a.lastPtrActivity = now
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: &a.fsCursorTag,
			Kinds:  pointer.Move | pointer.Press | pointer.Release | pointer.Drag,
		})
		if !ok {
			break
		}
		pe, isPtr := ev.(pointer.Event)
		if !isPtr {
			continue
		}
		switch pe.Kind {
		case pointer.Move:
			dist := math.Hypot(float64(pe.Position.X-a.lastFsPtrPos.X), float64(pe.Position.Y-a.lastFsPtrPos.Y))
			a.lastFsPtrPos = pe.Position
			if dist >= 1.0 {
				a.lastPtrActivity = now
			}
		case pointer.Press, pointer.Release, pointer.Drag:
			a.lastFsPtrPos = pe.Position
			a.lastPtrActivity = now
		}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target:  &a.fsScrollTag,
			Kinds:   pointer.Scroll,
			ScrollY: pointer.ScrollRange{Min: -120, Max: 120},
		})
		if !ok {
			break
		}
		if _, isPtr := ev.(pointer.Event); isPtr {
			a.lastPtrActivity = now
		}
	}

	dt := now.Sub(a.uiAnimTime).Seconds()
	if a.uiAnimTime.IsZero() || dt <= 0 {
		dt = 1.0 / 120.0
	} else if dt > 0.08 {
		dt = 0.016
	}
	a.uiAnimTime = now
	a.frameDt = dt
	a.widgetAnimating = false
	if a.widgetAnims == nil {
		a.widgetAnims = make(map[*widget.Clickable]*widgetAnim)
	} else if len(a.widgetAnims) > 512 {
		clear(a.widgetAnims)
	}

	wantDark := resolveEffectiveDark(themeName, sysDark)
	targetMix := float32(0)
	if wantDark {
		targetMix = 1
	}
	if !a.themeMixReady {
		a.themeMix = targetMix
		a.themeMixReady = true
	}
	animating := expApproach(&a.themeMix, targetMix, dt, 14.0, 0.003)

	if accentMode == "album" && curTrack != nil && curTrack.PicURL != "" {
		hero := a.covers.GetHero(curTrack.PicURL)
		if hero.HasAccent {
			if !a.albumAccentOK {
				a.albumAccentCur = hero.Accent
			}
			a.albumAccent = hero.Accent
			a.albumAccentOK = true
		}
	}
	if a.albumAccentOK && a.albumAccentCur != a.albumAccent {
		blend := float32(1 - math.Exp(-8.0*dt))
		if blend < 0.08 {
			blend = 0.08
		}
		nextCur := lerpNRGBA(a.albumAccentCur, a.albumAccent, blend)
		if nextCur == a.albumAccentCur {
			nextCur = a.albumAccent
		}
		a.albumAccentCur = nextCur
		if a.albumAccentCur != a.albumAccent {
			animating = true
		}
	}

	if curTrack != nil {
		if curTrack.ID == a.lastLikedID && !a.lastLikedVal && curTrack.Liked {
			a.heartPop = 1.0
		}
		a.lastLikedID = curTrack.ID
		a.lastLikedVal = curTrack.Liked
	} else {
		a.lastLikedID = 0
		a.lastLikedVal = false
	}
	animating = stepAnim(&a.heartPop, 0, dt, 0.32) || animating

	animating = expApproach(&a.routeAnim, 1.0, dt, 16.0, 0.002) || animating
	showNowPlaying := a.isShowNowPlaying()
	npTarget := float32(0)
	if showNowPlaying {
		npTarget = 1
	}
	animating = expApproach(&a.npAnim, npTarget, dt, 14.0, 0.002) || animating
	if !showNowPlaying && a.npAnim <= 0.001 {
		a.npVolOpen = false
		a.npVolHovered = false
		a.npVolPopupHovered = false
		a.npSeekHover = false
		a.npSeeking = false
	}
	if a.queueOpen {
		animating = expApproach(&a.queueAnim, 1, dt, 22.0, 0.002) || animating
	} else if a.queueAnim > 0 {
		animating = stepAnim(&a.queueAnim, 0, dt, 0.14) || animating
	}
	if a.qualityMenuOpen {
		animating = expApproach(&a.qualityMenuAnim, 1, dt, 28.0, 0.003) || animating
	} else if a.qualityMenuAnim > 0 {
		animating = stepAnim(&a.qualityMenuAnim, 0, dt, 0.12) || animating
	}
	if a.userMenuOpen {
		animating = expApproach(&a.userMenuAnim, 1, dt, 28.0, 0.003) || animating
	} else if a.userMenuAnim > 0 {
		animating = stepAnim(&a.userMenuAnim, 0, dt, 0.12) || animating
	}
	if a.ctxMenu != nil {
		cp := *a.ctxMenu
		a.mobLastCtxMenu = &cp
		animating = expApproach(&a.ctxMenuAnim, 1, dt, 28.0, 0.003) || animating
	} else if a.ctxMenuAnim > 0 {
		animating = stepAnim(&a.ctxMenuAnim, 0, dt, 0.12) || animating
		if a.ctxMenuAnim <= 0.001 {
			a.mobLastCtxMenu = nil
		}
	}
	if a.npBgDropdownOpen {
		animating = expApproach(&a.npBgDropdownAnim, 1, dt, 28.0, 0.003) || animating
	} else if a.npBgDropdownAnim > 0 {
		animating = stepAnim(&a.npBgDropdownAnim, 0, dt, 0.08) || animating
	}
	if a.locateFlashAnim > 0 {
		animating = stepAnim(&a.locateFlashAnim, 0, dt, 1.1) || animating
	}
	modalTarget := float32(0)
	if qrVisibleNow || a.fontPickerVisible || a.createPlVisible || a.addTargetTrack != nil {
		modalTarget = 1
	}
	animating = expApproach(&a.modalAnim, modalTarget, dt, 18.0, 0.003) || animating
	animating = expApproach(&a.lyricScrollOffsetPx, 0, dt, 11.5, 0.4) || animating
	animating = expApproach(&a.lyricActiveFlash, 1.0, dt, 14.0, 0.004) || animating

	v := a.snapshotView()
	if v.winMode != app.Fullscreen {
		a.lastPtrActivity = now
	}
	a.npChromeLastMove = a.lastPtrActivity
	pxPerDp := gtx.Metric.PxPerDp
	if pxPerDp <= 0 {
		pxPerDp = 1
	}
	a.frameSafeSize = gtx.Constraints.Max
	a.mu.Lock()
	a.lastFrameWidthDp = float32(gtx.Constraints.Max.X) / pxPerDp
	a.lastDrawPosMs = v.snap.PositionMs
	a.lastDrawSweep = v.snap.WordProgress
	a.mu.Unlock()
	applyThemePalette(a.th, v.pal)
	a.platformSyncSystemBars(v.pal, v.npAnim > 0.5)
	a.covers.SetProxyMode(v.snap.ProxyMode)

	if v.snap.User != nil && v.snap.User.UserID != 0 && !v.likedLoaded && !v.likedLoading {
		a.ensureLikedLoaded()
		v = a.snapshotView()
	}

	bleed := a.fullBleedRect(gtx.Constraints.Max)
	paint.FillShape(gtx.Ops, v.pal.Bg, clip.Rect(bleed).Op())

	layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Max
			if sz.X > 0 && sz.Y > 0 {
				defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
				event.Op(gtx.Ops, &a.fsScrollTag)
			}
			return layout.Dimensions{Size: sz}
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			if v.npAnim >= 0.999 {
				return layout.Dimensions{Size: gtx.Constraints.Max}
			}
			return a.layoutMainWorkspace(gtx, v)
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			if v.npAnim <= 0.001 {
				return layout.Dimensions{}
			}
			if v.npAnim >= 0.999 {
				return a.layoutNowPlaying(gtx, v)
			}
			sz := gtx.Constraints.Max
			npBleed := a.fullBleedRect(sz)
			e := easeOutQuint(v.npAnim)
			paint.FillShape(gtx.Ops, color.NRGBA{R: 6, G: 7, B: 10, A: uint8(165 * e)}, clip.Rect(npBleed).Op())
			yOff := int(math.Round(float64(npBleed.Dy()) * float64(1-e)))
			tStack := op.Offset(image.Pt(0, yOff)).Push(gtx.Ops)
			dims := a.layoutNowPlaying(gtx, v)
			tStack.Pop()
			return dims
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			if v.queueAnim <= 0.001 {
				return layout.Dimensions{}
			}
			return a.layoutQueueDrawer(gtx, v)
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			if v.qualityMenuAnim <= 0.001 {
				return layout.Dimensions{}
			}
			return a.layoutQualityMenu(gtx, v)
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			if v.userMenuAnim <= 0.001 {
				return layout.Dimensions{}
			}
			return a.layoutUserMenu(gtx, v)
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			modalOpen := v.qrVisible || v.fontPickerVisible || a.createPlVisible || a.addTargetTrack != nil
			if !modalOpen {
				return layout.Dimensions{}
			}
			sz := gtx.Constraints.Max
			e := easeOutQuart(v.modalAnim)
			if e <= 0.01 {
				e = 0.01
			}
			scrim := v.pal.ModalScrim
			scrim.A = uint8(float32(scrim.A) * e)
			paint.FillShape(gtx.Ops, scrim, clip.Rect(a.fullBleedRect(sz)).Op())
			a.blockPointerArea(gtx, sz, &a.modalScrimBlockTag)
			if e < 0.999 {
				yOff := int(math.Round(float64(1-e) * float64(gtx.Dp(unit.Dp(12)))))
				defer op.Offset(image.Pt(0, yOff)).Push(gtx.Ops).Pop()
			}
			if v.qrVisible {
				return a.layoutQRModal(gtx, v)
			}
			if v.fontPickerVisible {
				return a.layoutFontPickerModal(gtx, v)
			}
			if a.createPlVisible {
				return a.layoutCreatePlaylistModal(gtx, v)
			}
			if a.addTargetTrack != nil {
				return a.layoutAddPlaylistModal(gtx, v)
			}
			return layout.Dimensions{}
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			if a.ctxMenu == nil && (!isMobileLayout(gtx) || a.mobLastCtxMenu == nil || v.ctxMenuAnim <= 0.001) {
				return layout.Dimensions{}
			}
			return a.layoutTrackContextMenu(gtx, v)
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			if v.asyncErr == "" {
				return layout.Dimensions{}
			}
			return layout.S.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Point{}
				return layout.Inset{Bottom: unit.Dp(78)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return drawBox(gtx, gtx.Dp(unit.Dp(8)), color.NRGBA{R: 185, G: 28, B: 28, A: 240}, color.NRGBA{}, 0, false, func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(7), Bottom: unit.Dp(7), Left: unit.Dp(14), Right: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(a.th, unit.Sp(12), v.asyncErr)
							lbl.Color = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
							return lbl.Layout(gtx)
						})
					})
				})
			})
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Max
			if platformShowDesktopWindowControls() && v.winMode != app.Maximized && v.winMode != app.Fullscreen && sz.X > 2 && sz.Y > 2 {
				col := v.pal.Border
				paint.FillShape(gtx.Ops, col, clip.Rect{Max: image.Pt(sz.X, 1)}.Op())
				paint.FillShape(gtx.Ops, col, clip.Rect{Min: image.Pt(0, sz.Y-1), Max: sz}.Op())
				paint.FillShape(gtx.Ops, col, clip.Rect{Max: image.Pt(1, sz.Y)}.Op())
				paint.FillShape(gtx.Ops, col, clip.Rect{Min: image.Pt(sz.X-1, 0), Max: sz}.Op())
			}
			defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
			defer pointer.PassOp{}.Push(gtx.Ops).Pop()
			event.Op(gtx.Ops, &a.rootPtrTag)
			event.Op(gtx.Ops, &a.fsCursorTag)
			if v.winMode == app.Fullscreen && !v.qualityMenuOpen && !a.npVolOpen && !a.volDragging && !a.seeking && !a.npSeeking && a.ctxMenu == nil && !a.userMenuOpen && !a.isAnyEditorFocused(gtx) {
				if now.Sub(a.lastPtrActivity) > 2200*time.Millisecond {
					pointer.CursorNone.Add(gtx.Ops)
				} else {
					hideAt := a.lastPtrActivity.Add(2250 * time.Millisecond)
					if hideAt.After(now) {
						gtx.Execute(op.InvalidateCmd{At: hideAt})
					}
				}
			}
			return layout.Dimensions{Size: sz}
		}),
	)

	if animating || a.widgetAnimating {
		gtx.Execute(op.InvalidateCmd{})
	}
}

func (a *App) blockPointerArea(gtx layout.Context, sz image.Point, tag *byte) {
	if sz.X <= 0 || sz.Y <= 0 || tag == nil {
		return
	}
	for {
		if _, ok := gtx.Event(pointer.Filter{
			Target:  tag,
			Kinds:   pointer.Press | pointer.Release | pointer.Move | pointer.Drag | pointer.Scroll,
			ScrollX: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20},
			ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20},
		}); !ok {
			break
		}
	}
	defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, tag)
}

func (a *App) withPointerBlocker(gtx layout.Context, tag *byte, w layout.Widget) layout.Dimensions {
	m := op.Record(gtx.Ops)
	dims := w(gtx)
	c := m.Stop()
	a.blockPointerArea(gtx, dims.Size, tag)
	c.Add(gtx.Ops)
	return dims
}

func (a *App) applySnapshot(s protocol.PlayerSnapshot) {
	a.applySnapshotInternal(s, false)
}

func (a *App) applySnapshotInternal(s protocol.PlayerSnapshot, isFull bool) {
	if (s.Quitting || (s.MiniMode && runtime.GOOS == "linux")) && !a.applyingUpdate.Load() {
		a.syncWindowState(true)
		os.Exit(0)
	}
	a.mu.Lock()
	prevSnap := a.snap
	needRefresh := false
	if !isFull {
		if s.Queue == nil {
			if s.QueueVer == prevSnap.QueueVer {
				if len(prevSnap.Queue) > 0 && !a.queueCleared && (s.QueueIndex >= 0 || s.Current != nil) {
					s.Queue = prevSnap.Queue
				}
				if len(prevSnap.OrigQueue) > 0 && !a.queueCleared && (s.OrigQueueIndex >= 0 || len(prevSnap.Queue) > 0 || s.Current != nil) {
					s.OrigQueue = prevSnap.OrigQueue
				}
			} else if s.QueueVer > 0 && !a.queueCleared {
				s.QueueVer = prevSnap.QueueVer
				needRefresh = true
			}
		} else {
			if s.OrigQueue == nil && s.QueueVer == prevSnap.QueueVer && len(prevSnap.OrigQueue) > 0 && !a.queueCleared && (s.OrigQueueIndex >= 0 || len(s.Queue) > 0 || s.Current != nil) {
				s.OrigQueue = prevSnap.OrigQueue
			}
			a.queueCleared = len(s.Queue) == 0 && len(s.OrigQueue) == 0
		}
		if s.Lyrics == nil {
			if s.LyricsVer == prevSnap.LyricsVer && len(prevSnap.Lyrics) > 0 {
				s.Lyrics = prevSnap.Lyrics
			} else if s.LyricsVer > 0 && s.LyricsVer != prevSnap.LyricsVer {
				s.LyricsVer = prevSnap.LyricsVer
				needRefresh = true
			}
		}
	} else {
		a.queueCleared = len(s.Queue) == 0 && len(s.OrigQueue) == 0
	}
	if s.UIFontFamily != prevSnap.UIFontFamily {
		f := s.UIFontFamily
		a.pendingUIFont = &f
	}
	prevUID := int64(0)
	if a.snap.User != nil {
		prevUID = a.snap.User.UserID
	}
	newUID := int64(0)
	if s.User != nil {
		newUID = s.User.UserID
	}
	a.snap = s
	needSync := s.LikeVer > 0 && s.LikeVer != a.lastLikeVer && !a.likeSyncing
	userChanged := newUID != prevUID
	if userChanged {
		a.homeLoaded = false
		a.likedLoaded = false
		a.playlistsLoaded = false
		a.subAlbumsLoaded = false
		a.subArtistsLoaded = false
		a.cloudLoaded = false
		a.cloudTracks = nil
		a.cloudTrackIdx = nil
		a.cloudTotal = 0
		a.cloudHasMore = false
		a.cloudLoading = false
		a.cloudLoadSeq++
		a.pendingCloudSearchClear = true
		a.exploreLoadedCat = ""
	}
	openRouteTriggered := false
	if s.OpenRouteSeq != a.lastOpenRouteSeq {
		a.lastOpenRouteSeq = s.OpenRouteSeq
		if strings.EqualFold(strings.TrimSpace(s.OpenRoute), "settings") {
			a.showNowPlaying = false
			a.pendingNav = &navEntry{kind: routeSettings}
			openRouteTriggered = true
		}
	}
	changed := openRouteTriggered || (userChanged && a.winMode != app.Minimized) || shouldInvalidateSnapshot(prevSnap, s, a.winMode, a.showNowPlaying, a.lastDrawPosMs, a.lastDrawSweep)
	if changed {
		a.lastDrawPosMs = s.PositionMs
		a.lastDrawSweep = s.WordProgress
	}
	shouldAutoRefresh := false
	if needRefresh && !a.autoRefreshInFlight {
		a.autoRefreshInFlight = true
		shouldAutoRefresh = true
	}
	a.mu.Unlock()
	if changed {
		a.invalidate()
	}
	if shouldAutoRefresh {
		a.refreshState()
	}
	if userChanged {
		a.loadHome(true)
	}
	if needSync {
		a.maybeSyncLikes(s.LikeVer)
	}
}

func snapshotStructuralChanged(a, b protocol.PlayerSnapshot) bool {
	if a.Playing != b.Playing ||
		a.DurationMs != b.DurationMs ||
		math.Abs(a.Volume-b.Volume) > 1e-4 ||
		a.PlayMode != b.PlayMode ||
		a.Quality != b.Quality ||
		a.QueueIndex != b.QueueIndex ||
		a.OrigQueueIndex != b.OrigQueueIndex ||
		a.QueueVer != b.QueueVer ||
		len(a.Queue) != len(b.Queue) ||
		len(a.OrigQueue) != len(b.OrigQueue) ||
		a.ActiveLine != b.ActiveLine ||
		a.LyricsVer != b.LyricsVer ||
		len(a.Lyrics) != len(b.Lyrics) ||
		a.LyricEnabled != b.LyricEnabled ||
		a.MenuBarLyricEnabled != b.MenuBarLyricEnabled ||
		a.MenuBarFixed != b.MenuBarFixed || a.MenuBarWidth != b.MenuBarWidth ||
		a.LyricLocked != b.LyricLocked ||
		a.LyricWidth != b.LyricWidth ||
		math.Abs(float64(a.LyricFontSize-b.LyricFontSize)) > 0.1 ||
		a.LyricFontFamily != b.LyricFontFamily ||
		a.LyricFontWeight != b.LyricFontWeight ||
		a.LyricHighlightColor != b.LyricHighlightColor ||
		a.LyricNormalColor != b.LyricNormalColor ||
		a.LyricSubColor != b.LyricSubColor ||
		a.LyricOutlineColor != b.LyricOutlineColor ||
		a.LyricOutlineEnabled != b.LyricOutlineEnabled ||
		a.LyricOutlineWidth != b.LyricOutlineWidth ||
		a.DoubleLine != b.DoubleLine ||
		a.TripleClick != b.TripleClick ||
		a.OffsetMs != b.OffsetMs ||
		a.Theme != b.Theme ||
		a.DisableHWAccel != b.DisableHWAccel ||
		a.ProxyMode != b.ProxyMode ||
		a.SilentAdmin != b.SilentAdmin ||
		a.AutoStart != b.AutoStart ||
		a.AutoStartOpenUI != b.AutoStartOpenUI ||
		a.UIFontFamily != b.UIFontFamily ||
		a.ShowClock != b.ShowClock ||
		a.AudioEngine != b.AudioEngine ||
		a.ActiveAudioBackend != b.ActiveAudioBackend ||
		a.AudioDeviceID != b.AudioDeviceID ||
		a.AudioEnhancements != b.AudioEnhancements ||
		a.LoudnessNorm != b.LoudnessNorm ||
		a.MiniMode != b.MiniMode ||
		a.OpenRoute != b.OpenRoute ||
		a.OpenRouteSeq != b.OpenRouteSeq ||
		a.SystemVolumePercent != b.SystemVolumePercent ||
		a.SystemMuted != b.SystemMuted ||
		a.SpatialAudioActive != b.SpatialAudioActive ||
		a.CacheDir != b.CacheDir ||
		a.CacheMaxMB != b.CacheMaxMB ||
		a.CacheUsedBytes != b.CacheUsedBytes ||
		a.CacheFiles != b.CacheFiles ||
		a.Hotkeys != b.Hotkeys ||
		a.IsAdmin != b.IsAdmin ||
		a.StatusNote != b.StatusNote ||
		a.LikeVer != b.LikeVer {
		return true
	}
	if (a.Current == nil) != (b.Current == nil) {
		return true
	}
	if a.Current != nil && !protocol.TrackEqual(*a.Current, *b.Current) {
		return true
	}
	if a.AccentColor != b.AccentColor ||
		a.UIFontWeight != b.UIFontWeight ||
		a.UIFontSize != b.UIFontSize ||
		a.NPLyricFontFamily != b.NPLyricFontFamily ||
		a.NPLyricFontWeight != b.NPLyricFontWeight ||
		a.NPLyricFontSize != b.NPLyricFontSize ||
		a.LyricsBackground != b.LyricsBackground ||
		!protocol.PlaySourceEqual(a.Source, b.Source) {
		return true
	}
	if (a.User == nil) != (b.User == nil) {
		return true
	}
	if a.User != nil && *a.User != *b.User {
		return true
	}
	return false
}

func shouldInvalidateSnapshot(prev, next protocol.PlayerSnapshot, winMode app.WindowMode, showNowPlaying bool, lastDrawPosMs int64, lastDrawSweep float64) bool {
	if next.Quitting {
		return true
	}
	if winMode == app.Minimized {
		return false
	}
	if snapshotStructuralChanged(prev, next) {
		return true
	}
	if !showNowPlaying {
		diff := next.PositionMs - lastDrawPosMs
		if diff < 0 {
			diff = -diff
		}
		return diff >= 500
	}
	hasYRC := next.ActiveLine >= 0 && next.ActiveLine < len(next.Lyrics) && len(next.Lyrics[next.ActiveLine].Words) > 0
	if hasYRC {
		return math.Abs(next.WordProgress-lastDrawSweep) >= 0.008 || (next.PositionMs/1000 != lastDrawPosMs/1000)
	}
	return next.PositionMs/1000 != lastDrawPosMs/1000
}

func (a *App) subscribeLoop(ctx context.Context) {
	a.refreshState()
	for {
		if ctx.Err() != nil {
			return
		}
		err := a.client.StreamEvents(ctx, func(s protocol.PlayerSnapshot) {
			a.applySnapshot(s)
		})
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			time.Sleep(200 * time.Millisecond)
			if _, dErr := config.LoadDaemonInfo(); dErr != nil {
				a.syncWindowState(true)
				os.Exit(0)
			}
			time.Sleep(300 * time.Millisecond)
		} else {
			time.Sleep(200 * time.Millisecond)
			if _, dErr := config.LoadDaemonInfo(); dErr != nil {
				a.syncWindowState(true)
				os.Exit(0)
			}
		}
	}
}

func (a *App) refreshState() {
	if a.client == nil {
		a.mu.Lock()
		a.autoRefreshInFlight = false
		a.mu.Unlock()
		return
	}
	go func() {
		defer func() {
			a.mu.Lock()
			a.autoRefreshInFlight = false
			a.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if s, err := a.client.State(ctx); err == nil {
			a.applySnapshotInternal(s, true)
		}
	}()
}

func (a *App) setError(msg string) {
	a.mu.Lock()
	a.asyncErr = msg
	a.mu.Unlock()
	a.invalidate()
	if msg != "" {
		go func(m string) {
			time.Sleep(4 * time.Second)
			a.mu.Lock()
			if a.asyncErr == m {
				a.asyncErr = ""
			}
			a.mu.Unlock()
			a.invalidate()
		}(msg)
	}
}

func (a *App) sendControl(req protocol.ControlRequest) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := a.client.Control(ctx, req); err != nil {
			a.setError(err.Error())
			return
		}
		switch req.Action {
		case "play_queue", "play_index", "play_orig_index", "play_next", "mode", "remove_queue_index", "clear_queue":
			if req.Action == "clear_queue" {
				a.mu.Lock()
				a.queueCleared = true
				a.snap.Queue = nil
				a.snap.QueueIndex = -1
				a.mu.Unlock()
			} else if req.Action != "mode" {
				a.mu.Lock()
				a.queueCleared = false
				a.mu.Unlock()
			}
			a.refreshState()
		}
	}()
}

func (a *App) sendVolume(vol float64) {
	a.volMu.Lock()
	a.volTarget = vol
	a.volDirty = true
	if a.volInFlight {
		a.volMu.Unlock()
		return
	}
	a.volInFlight = true
	a.volMu.Unlock()

	go func() {
		for {
			a.volMu.Lock()
			if !a.volDirty {
				a.volInFlight = false
				a.volMu.Unlock()
				return
			}
			target := a.volTarget
			a.volDirty = false
			a.volMu.Unlock()

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			err := a.client.Control(ctx, protocol.ControlRequest{
				Action: "volume",
				Volume: target,
			})
			cancel()
			if err != nil {
				a.setError(err.Error())
			}
		}
	}()
}

func (a *App) toggleTrackLike(trackID int64, nextLike bool) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := a.client.Control(ctx, protocol.ControlRequest{
			Action:  "like",
			TrackID: trackID,
			Liked:   &nextLike,
		}); err != nil {
			a.setError("操作失败: " + err.Error())
			return
		}
		a.mu.Lock()
		a.likedTracks = cloneTracksWithLikedID(a.likedTracks, trackID, nextLike)
		a.searchSongs = cloneTracksWithLikedID(a.searchSongs, trackID, nextLike)
		a.playlistTracks = cloneTracksWithLikedID(a.playlistTracks, trackID, nextLike)
		a.cloudTracks = cloneTracksWithLikedID(a.cloudTracks, trackID, nextLike)
		a.dailySongs = cloneTracksWithLikedID(a.dailySongs, trackID, nextLike)
		a.albumTracks = cloneTracksWithLikedID(a.albumTracks, trackID, nextLike)
		a.artistTracks = cloneTracksWithLikedID(a.artistTracks, trackID, nextLike)
		a.fmTracks = cloneTracksWithLikedID(a.fmTracks, trackID, nextLike)
		a.mu.Unlock()
		a.invalidate()
	}()
}

func (a *App) maybeSyncLikes(ver uint64) {
	if ver == 0 {
		return
	}
	a.mu.Lock()
	if ver == a.lastLikeVer || a.likeSyncing {
		a.mu.Unlock()
		return
	}
	a.likeSyncing = true
	a.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ids, err := a.client.LikedIDs(ctx)
		a.mu.Lock()
		a.likeSyncing = false
		if err != nil {
			a.mu.Unlock()
			return
		}
		a.lastLikeVer = ver
		likedSet := make(map[int64]bool, len(ids))
		for _, id := range ids {
			likedSet[id] = true
		}
		a.likedTracks = cloneTracksWithLikedSet(a.likedTracks, likedSet)
		a.searchSongs = cloneTracksWithLikedSet(a.searchSongs, likedSet)
		a.playlistTracks = cloneTracksWithLikedSet(a.playlistTracks, likedSet)
		a.cloudTracks = cloneTracksWithLikedSet(a.cloudTracks, likedSet)
		a.dailySongs = cloneTracksWithLikedSet(a.dailySongs, likedSet)
		a.albumTracks = cloneTracksWithLikedSet(a.albumTracks, likedSet)
		a.artistTracks = cloneTracksWithLikedSet(a.artistTracks, likedSet)
		a.fmTracks = cloneTracksWithLikedSet(a.fmTracks, likedSet)
		a.mu.Unlock()
		a.invalidate()
	}()
}

func cloneTracksWithLikedID(src []protocol.Track, id int64, liked bool) []protocol.Track {
	if len(src) == 0 {
		return src
	}
	changed := false
	for _, tr := range src {
		if tr.ID == id && tr.Liked != liked {
			changed = true
			break
		}
	}
	if !changed {
		return src
	}
	cp := make([]protocol.Track, len(src))
	copy(cp, src)
	for i := range cp {
		if cp[i].ID == id {
			cp[i].Liked = liked
		}
	}
	return cp
}

func cloneTracksWithLikedSet(src []protocol.Track, likedSet map[int64]bool) []protocol.Track {
	if len(src) == 0 {
		return src
	}
	changed := false
	for _, tr := range src {
		if tr.Liked != likedSet[tr.ID] {
			changed = true
			break
		}
	}
	if !changed {
		return src
	}
	cp := make([]protocol.Track, len(src))
	copy(cp, src)
	for i := range cp {
		cp[i].Liked = likedSet[cp[i].ID]
	}
	return cp
}

func (a *App) toggleMute() {
	now := time.Now()
	a.mu.Lock()
	cur := a.snap.Volume
	a.mu.Unlock()
	if a.volDragging || now.Before(a.volHoldUntil) {
		cur = float64(a.volFloat.Value)
	}
	var next float64
	if cur > 0.005 {
		a.preMuteVol = cur
		next = 0
	} else {
		next = a.preMuteVol
		if next <= 0.01 {
			next = 0.5
		}
	}
	a.volFloat.Value = float32(next)
	a.volHoldUntil = now.Add(450 * time.Millisecond)
	a.volLastSentAt = now
	a.volLastSentVal = float32(next)
	a.lastPtrActivity = now
	a.sendVolume(next)
}

func (a *App) adjustVolumeStep(delta float64) {
	now := time.Now()
	a.mu.Lock()
	base := a.snap.Volume
	a.mu.Unlock()
	if a.volDragging || now.Before(a.volHoldUntil) {
		base = float64(a.volFloat.Value)
	}
	next := math.Round((base+delta)*100) / 100
	if next < 0 {
		next = 0
	} else if next > 1 {
		next = 1
	}
	a.volFloat.Value = float32(next)
	a.volHoldUntil = now.Add(450 * time.Millisecond)
	a.volLastSentAt = now
	a.volLastSentVal = float32(next)
	a.lastPtrActivity = now
	a.sendVolume(next)
}

func (a *App) inferCurrentPlaySource() *protocol.PlaySource {
	a.mu.Lock()
	cur := a.currentEntryLocked()
	cat := a.exploreCategory
	sq := a.searchQuery
	pl := a.selectedPlaylist
	al := a.selectedAlbum
	ar := a.selectedArtist
	a.mu.Unlock()

	switch cur.kind {
	case routePlaylist:
		if cur.playlist != nil {
			cov := cur.playlist.CoverURL
			if cov == "" && pl != nil {
				cov = pl.CoverURL
			}
			return &protocol.PlaySource{Kind: "playlist", ID: cur.playlist.ID, Name: cur.playlist.Name, CoverURL: cov}
		}
		if pl != nil {
			return &protocol.PlaySource{Kind: "playlist", ID: pl.ID, Name: pl.Name, CoverURL: pl.CoverURL}
		}
	case routeAlbum:
		if cur.album != nil {
			cov := cur.album.PicURL
			if cov == "" && al != nil {
				cov = al.PicURL
			}
			return &protocol.PlaySource{Kind: "album", ID: cur.album.ID, Name: cur.album.Name, CoverURL: cov}
		}
		if al != nil {
			return &protocol.PlaySource{Kind: "album", ID: al.ID, Name: al.Name, CoverURL: al.PicURL}
		}
	case routeArtist:
		if cur.artist != nil {
			cov := cur.artist.PicURL
			if cov == "" && ar != nil {
				cov = ar.PicURL
			}
			return &protocol.PlaySource{Kind: "artist", ID: cur.artist.ID, Name: cur.artist.Name, CoverURL: cov}
		}
		if ar != nil {
			return &protocol.PlaySource{Kind: "artist", ID: ar.ID, Name: ar.Name, CoverURL: ar.PicURL}
		}
	case routeSearch:
		q := cur.query
		if q == "" {
			q = sq
		}
		return &protocol.PlaySource{Kind: "search", Name: q}
	case routeCloud:
		return &protocol.PlaySource{Kind: "cloud", Name: "音乐云盘"}
	case routeDaily:
		return &protocol.PlaySource{Kind: "daily", Name: "每日推荐"}
	case routeExplore:
		if cat == "排行榜" {
			return &protocol.PlaySource{Kind: "toplist", Name: "排行榜"}
		}
		return &protocol.PlaySource{Kind: "explore", Name: cat}
	case routeLibrary:
		if a.libFilter == 5 {
			return &protocol.PlaySource{Kind: "recent", Name: "最近播放"}
		}
		return &protocol.PlaySource{Kind: "playlist", Name: "音乐库"}
	}
	return nil
}

func (a *App) playQueue(tracks []protocol.Track, idx int) {
	a.playQueueWithSource(tracks, idx, a.inferCurrentPlaySource())
}

func (a *App) playQueueWithSource(tracks []protocol.Track, idx int, src *protocol.PlaySource) {
	if len(tracks) == 0 {
		return
	}
	cp := make([]protocol.Track, len(tracks))
	copy(cp, tracks)
	var srcCopy *protocol.PlaySource
	if src != nil && strings.TrimSpace(src.Kind) != "" {
		c := *src
		srcCopy = &c
	}
	randomStart := idx < 0
	a.mu.Lock()
	a.queueCleared = false
	a.snap.Source = srcCopy
	mode := a.snap.PlayMode
	if !randomStart && mode != "shuffle" {
		a.snap.Queue = cp
		a.snap.OrigQueue = cp
		a.snap.QueueIndex = idx
		a.snap.OrigQueueIndex = idx
	}
	a.mu.Unlock()
	a.sendControl(protocol.ControlRequest{
		Action:      "play_queue",
		Queue:       cp,
		Index:       idx,
		RandomStart: randomStart,
		Source:      srcCopy,
	})
}

func (a *App) openTrackMenu(target trackMenuTarget) {
	a.ctxMenu = &target
	a.ctxMenuPos = a.lastPtrPos
	a.ctxMenuAnim = 0
	if a.win != nil {
		a.invalidate()
	}
}

func (a *App) applyWinOptions(opts ...app.Option) {
	if a.winOptionHook != nil {
		a.winOptionHook(opts...)
		return
	}
	if a.win != nil {
		a.win.Option(opts...)
	}
}

func (a *App) performWindowAction(act system.Action) {
	if a.winPerformHook != nil {
		a.winPerformHook(act)
		return
	}
	if a.win != nil {
		a.win.Perform(act)
	}
}

func (a *App) minimizeWindow() {
	a.applyWinOptions(app.Minimized.Option())
}

func (a *App) toggleMaximizeWindow() {
	a.mu.Lock()
	curMode := a.winMode
	rw, rh := a.restoreW, a.restoreH
	a.mu.Unlock()
	if curMode == app.Fullscreen {
		a.toggleFullscreen()
		return
	}
	if a.win == nil && a.winOptionHook == nil {
		return
	}
	if rw < 860 {
		rw = 1120
	}
	if rh < 580 {
		rh = 740
	}
	if curMode == app.Maximized {
		a.applyWinOptions(app.Size(rw, rh))
	} else {
		a.applyWinOptions(app.Maximized.Option())
	}
}

func (a *App) setRecordingAction(action string) {
	was := a.recordingAction != ""
	now := action != ""
	if a.recordingAction == action {
		return
	}
	a.recordingAction = action
	if !was && now {
		en := true
		a.sendControl(protocol.ControlRequest{Action: "suspend_hotkeys", Enabled: &en})
	}
	if was && !now {
		en := false
		a.sendControl(protocol.ControlRequest{Action: "suspend_hotkeys", Enabled: &en})
	}
	a.invalidate()
}

func (a *App) unsuspendHotkeysSyncIfRecording() {
	if a.recordingAction == "" {
		return
	}
	a.recordingAction = ""
	if a.client != nil {
		en := false
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		_ = a.client.Control(ctx, protocol.ControlRequest{Action: "suspend_hotkeys", Enabled: &en})
		cancel()
	}
}

func (a *App) userToggleDesktopLyric() {
	a.mu.Lock()
	a.preFullscreenLyricSaved = false
	next := !a.snap.LyricEnabled
	a.snap.LyricEnabled = next
	a.mu.Unlock()
	a.sendControl(protocol.ControlRequest{
		Action:  "lyric_enabled",
		Enabled: &next,
	})
	a.invalidate()
}

func (a *App) toggleQualityMenu(downward bool, centerX int) {
	if a.qualityMenuOpen && a.qualityMenuDown == downward {
		a.qualityMenuOpen = false
	} else {
		a.qualityMenuOpen = true
		a.qualityMenuDown = downward
		a.qualityMenuCenterX = centerX
		a.qualityMenuAnim = 0
	}
	a.invalidate()
}

func (a *App) syncWindowState(forceSave bool) {
	a.mu.Lock()
	hwnd := a.hwnd
	a.mu.Unlock()

	if hwnd != 0 {
		if nx, ny, nw, nh, maximized, minimized, fullscreen, ok := platformQueryPlacement(hwnd); ok {
			a.mu.Lock()
			if !fullscreen {
				validNorm := nw > 0 && nh > 0 && nx > -30000 && ny > -30000
				if !maximized && !minimized && validNorm {
					a.winState = config.UIWindowState{
						HasPosition: true,
						X:           nx,
						Y:           ny,
						Width:       nw,
						Height:      nh,
						Maximized:   false,
					}
				} else if maximized {
					a.winState.Maximized = true
					if !a.winState.HasPosition && validNorm {
						a.winState.HasPosition = true
						a.winState.X = nx
						a.winState.Y = ny
						a.winState.Width = nw
						a.winState.Height = nh
					}
				} else if minimized {
					if !a.winState.HasPosition && validNorm {
						a.winState = config.UIWindowState{
							HasPosition: true,
							X:           nx,
							Y:           ny,
							Width:       nw,
							Height:      nh,
							Maximized:   maximized,
						}
					}
				}
			}
			a.mu.Unlock()
		}
	}

	var toSave config.UIWindowState
	shouldSave := false
	a.mu.Lock()
	if a.winState.HasPosition && (forceSave || a.winState != a.lastSavedWinState) {
		toSave = a.winState
		a.lastSavedWinState = toSave
		shouldSave = true
	}
	a.mu.Unlock()
	if shouldSave {
		_ = config.SaveUIWindowState(toSave)
	}
}

func (a *App) restoreFullscreenLyricIfNeeded(syncSend bool) {
	a.mu.Lock()
	if !a.preFullscreenLyricSaved {
		a.mu.Unlock()
		return
	}
	want := a.preFullscreenLyricEnabled
	wantLocked := a.preFullscreenLyricLocked
	a.preFullscreenLyricSaved = false
	if !want && !a.snap.LyricEnabled {
		a.mu.Unlock()
		return
	}
	a.snap.LyricEnabled = want
	a.snap.LyricLocked = wantLocked
	a.mu.Unlock()

	req := protocol.ControlRequest{
		Action:  "lyric_enabled",
		Enabled: &want,
		Locked:  &wantLocked,
	}
	if syncSend {
		if a.client != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			_ = a.client.Control(ctx, req)
			cancel()
		}
	} else {
		a.sendControl(req)
	}
	a.invalidate()
}

func (a *App) toggleFullscreen() {
	var disableLyricNow bool
	a.mu.Lock()
	curMode := a.winMode
	preMode := a.preFullscreenMode
	if curMode != app.Fullscreen {
		if curMode == app.Maximized {
			a.preFullscreenMode = app.Maximized
		} else {
			a.preFullscreenMode = app.Windowed
		}
		a.winMode = app.Fullscreen
		wasEnabled := a.snap.LyricEnabled
		if !a.preFullscreenLyricSaved {
			a.preFullscreenLyricEnabled = wasEnabled
			a.preFullscreenLyricLocked = a.snap.LyricLocked
			a.preFullscreenLyricSaved = true
		}
		if wasEnabled {
			a.snap.LyricEnabled = false
			disableLyricNow = true
		}
	} else {
		if preMode != app.Maximized {
			preMode = app.Windowed
		}
		a.winMode = preMode
	}
	a.mu.Unlock()
	a.lastPtrActivity = time.Now()

	if curMode != app.Fullscreen {
		if disableLyricNow {
			falseVal := false
			a.sendControl(protocol.ControlRequest{
				Action:  "lyric_enabled",
				Enabled: &falseVal,
			})
		}
	} else {
		a.restoreFullscreenLyricIfNeeded(false)
	}

	if a.win == nil && a.winOptionHook == nil {
		return
	}
	if curMode != app.Fullscreen {
		a.applyWinOptions(app.Fullscreen.Option())
	} else if preMode == app.Maximized {
		a.applyWinOptions(app.Maximized.Option())
	} else {
		a.applyWinOptions(app.Windowed.Option())
	}
}

func (a *App) closeWindow() {
	a.performWindowAction(system.ActionClose)
}

func (a *App) enterMiniMode() {
	a.unsuspendHotkeysSyncIfRecording()
	a.restoreFullscreenLyricIfNeeded(true)
	a.syncWindowState(true)
	if a.client != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		err := a.client.Control(ctx, protocol.ControlRequest{Action: "enter_mini_mode"})
		cancel()
		if err != nil {
			a.setError("进入迷你模式失败: " + err.Error())
			return
		}
	}
	a.performWindowAction(system.ActionClose)
}

func expApproach(cur *float32, target float32, dt, speed float64, eps float32) bool {
	if math.Abs(float64(target-*cur)) <= float64(eps) {
		*cur = target
		return false
	}
	alpha := float32(1 - math.Exp(-speed*dt))
	*cur += (target - *cur) * alpha
	if math.Abs(float64(target-*cur)) <= float64(eps) {
		*cur = target
		return false
	}
	return true
}

func stepAnim(cur *float32, target float32, dt, dur float64) bool {
	if math.Abs(float64(target-*cur)) < 0.002 {
		*cur = target
		return false
	}
	step := float32(dt / dur)
	if *cur < target {
		*cur += step
		if *cur > target {
			*cur = target
		}
	} else {
		*cur -= step
		if *cur < target {
			*cur = target
		}
	}
	return true
}

func easeOutCubic(t float32) float32 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	u := 1 - t
	return 1 - u*u*u
}

func easeOutQuart(t float32) float32 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	u := 1 - t
	return 1 - u*u*u*u
}

func easeOutQuint(t float32) float32 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	u := 1 - t
	return 1 - u*u*u*u*u
}

func (a *App) ensureHomeLoaded() {
	a.mu.Lock()
	skip := a.homeLoaded || a.homeLoading
	a.mu.Unlock()
	if skip {
		return
	}
	a.loadHome(false)
}

func (a *App) loadHome(force bool) {
	a.mu.Lock()
	if a.homeLoading && !force {
		a.mu.Unlock()
		return
	}
	a.homeLoading = true
	loggedIn := a.snap.User != nil && a.snap.User.UserID > 0
	a.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		var wg sync.WaitGroup
		var recPls, topPls []protocol.Playlist
		var daily, fm []protocol.Track
		var recErr error

		wg.Add(3)
		go func() {
			defer wg.Done()
			recPls, recErr = a.client.RecommendPlaylists(ctx)
		}()
		go func() {
			defer wg.Done()
			topPls, _ = a.client.Toplists(ctx)
		}()
		go func() {
			defer wg.Done()
			fm, _ = a.client.PersonalFM(ctx)
		}()
		if loggedIn {
			wg.Add(1)
			go func() {
				defer wg.Done()
				daily, _ = a.client.RecommendSongs(ctx)
			}()
		}
		wg.Wait()

		a.mu.Lock()
		if recErr == nil || len(recPls) > 0 {
			a.recommendPlaylists = recPls
		}
		if len(topPls) > 0 {
			a.toplists = topPls
		}
		if len(fm) > 0 {
			a.fmTracks = fm
			if a.fmIndex >= len(fm) {
				a.fmIndex = 0
			}
		}
		if len(daily) > 0 {
			a.dailySongs = daily
		}
		a.homeLoaded = true
		a.homeLoading = false
		a.mu.Unlock()
		a.invalidate()
	}()
}

func (a *App) playPersonalFM(advance bool) {
	a.mu.Lock()
	fm := append([]protocol.Track(nil), a.fmTracks...)
	idx := a.fmIndex
	if advance && len(fm) > 0 {
		idx++
	}
	if idx < len(fm) {
		a.fmIndex = idx
		a.mu.Unlock()
		a.playQueueWithSource(fm, idx, &protocol.PlaySource{Kind: "fm", Name: "私人 FM"})
		if idx >= len(fm)-1 {
			a.fetchMoreFM(false)
		}
		return
	}
	a.mu.Unlock()
	a.fetchMoreFM(true)
}

func (a *App) fetchMoreFM(playFirst bool) {
	a.mu.Lock()
	if a.fmLoading {
		a.mu.Unlock()
		return
	}
	a.fmLoading = true
	a.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		tracks, err := a.client.PersonalFM(ctx)
		a.mu.Lock()
		a.fmLoading = false
		if err != nil {
			a.mu.Unlock()
			if playFirst {
				a.setError("获取私人 FM 失败: " + err.Error())
			}
			return
		}
		if len(tracks) > 0 {
			a.fmTracks = tracks
			a.fmIndex = 0
		}
		a.mu.Unlock()
		if playFirst && len(tracks) > 0 {
			a.playQueueWithSource(tracks, 0, &protocol.PlaySource{Kind: "fm", Name: "私人 FM"})
		}
		a.invalidate()
	}()
}

func (a *App) ensureDailyLoaded() {
	a.mu.Lock()
	skip := len(a.dailySongs) > 0 || a.dailyLoading
	a.mu.Unlock()
	if skip {
		return
	}
	a.loadDaily(false)
}

func (a *App) loadDaily(playWhenReady bool) {
	a.mu.Lock()
	if a.dailyLoading {
		a.mu.Unlock()
		return
	}
	a.dailyLoading = true
	a.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		tracks, err := a.client.RecommendSongs(ctx)
		if err != nil {
			a.setError("获取每日推荐失败: " + err.Error())
		}
		a.mu.Lock()
		if err == nil {
			a.dailySongs = tracks
		}
		a.dailyLoading = false
		a.mu.Unlock()
		if playWhenReady && err == nil && len(tracks) > 0 {
			a.playQueueWithSource(tracks, -1, &protocol.PlaySource{Kind: "daily", Name: "每日推荐"})
		}
		a.invalidate()
	}()
}

func (a *App) ensureExploreLoaded() {
	a.mu.Lock()
	cat := a.exploreCategory
	if cat == "" {
		cat = "全部"
		a.exploreCategory = cat
	}
	skip := (a.exploreLoadedCat == cat && len(a.explorePlaylists) > 0) || a.exploreLoading
	a.mu.Unlock()
	if skip {
		return
	}
	a.loadExplore(cat)
}

func (a *App) loadExplore(cat string) {
	a.mu.Lock()
	a.exploreCategory = cat
	a.exploreLoading = true
	a.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var pls []protocol.Playlist
		var err error
		switch cat {
		case "推荐":
			pls, err = a.client.RecommendPlaylists(ctx)
		case "排行榜":
			pls, err = a.client.Toplists(ctx)
		default:
			pls, err = a.client.ExplorePlaylists(ctx, cat, 30, 0)
		}
		if err != nil {
			a.setError("加载发现歌单失败: " + err.Error())
		}
		a.mu.Lock()
		if a.exploreCategory == cat {
			if err == nil {
				a.explorePlaylists = pls
				a.exploreLoadedCat = cat
			}
			a.exploreLoading = false
		}
		a.mu.Unlock()
		a.invalidate()
	}()
}

func (a *App) ensureLikedLoaded() {
	a.mu.Lock()
	skip := a.likedLoaded || a.likedLoading
	a.mu.Unlock()
	if skip {
		return
	}
	a.loadLikedTracks(false)
}

func (a *App) loadLikedTracks(force bool) {
	a.mu.Lock()
	if a.likedLoading && !force {
		a.mu.Unlock()
		return
	}
	a.likedLoading = true
	a.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		pls, err := a.client.Playlists(ctx)
		if err != nil {
			a.mu.Lock()
			a.likedLoading = false
			a.mu.Unlock()
			a.setError("获取歌单失败: " + err.Error())
			a.invalidate()
			return
		}
		var liked []protocol.Track
		var tracksErr error
		if len(pls) > 0 {
			liked, tracksErr = a.client.PlaylistTracks(ctx, pls[0].ID)
			if tracksErr != nil {
				a.setError("加载红心歌曲失败: " + tracksErr.Error())
			}
		}
		a.mu.Lock()
		a.playlists = pls
		a.playlistsLoaded = true
		if tracksErr == nil {
			a.likedTracks = liked
			a.likedLoaded = true
		}
		a.likedLoading = false
		a.mu.Unlock()
		a.invalidate()
	}()
}

func (a *App) resetDetailSearchAndScroll() {
	a.pendingDetailScrollReset = true
	a.playlistSearchEditor.SetText("")
	a.playlistSearchQuery = ""
}

func (a *App) openPlaylistDetail(pl protocol.Playlist) {
	a.pendingSourceLocate = false
	a.pendingSourceRoute = routeHome
	a.pendingSourceTrackID = 0
	a.resetDetailSearchAndScroll()
	cp := pl
	a.loadPlaylistDetail(cp)
	a.navigateTo(navEntry{kind: routePlaylist, playlist: &cp})
}

func (a *App) openPlaylistDetailFromSource(pl protocol.Playlist) {
	a.resetDetailSearchAndScroll()
	cp := pl
	a.loadPlaylistDetail(cp)
	a.navigateTo(navEntry{kind: routePlaylist, playlist: &cp})
}

func (a *App) loadPlaylistDetail(pl protocol.Playlist) {
	p := pl
	a.mu.Lock()
	a.selectedPlaylist = &p
	a.playlistTrackLoading = true
	a.playlistTracks = nil
	a.playlistTrackIdx = nil
	a.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		res, err := a.client.PlaylistDetail(ctx, pl.ID)
		if err != nil {
			a.setError("加载歌单详情失败: " + err.Error())
		}
		var indices []pinyin.TrackIndex
		if err == nil {
			indices = buildPlaylistTrackIndices(res.Tracks)
		}
		a.mu.Lock()
		if a.selectedPlaylist != nil && a.selectedPlaylist.ID == pl.ID {
			if err == nil {
				merged := *a.selectedPlaylist
				if strings.TrimSpace(res.Playlist.Name) != "" {
					merged.Name = res.Playlist.Name
				}
				if strings.TrimSpace(res.Playlist.CoverURL) != "" {
					merged.CoverURL = res.Playlist.CoverURL
				}
				if strings.TrimSpace(res.Playlist.Creator) != "" {
					merged.Creator = res.Playlist.Creator
				}
				if res.Playlist.TrackCount > 0 {
					merged.TrackCount = res.Playlist.TrackCount
				} else if len(res.Tracks) > 0 && merged.TrackCount == 0 {
					merged.TrackCount = len(res.Tracks)
				}
				if res.Playlist.UserID > 0 {
					merged.UserID = res.Playlist.UserID
				}
				merged.Subscribed = res.Playlist.Subscribed
				if res.Playlist.SpecialType != 0 {
					merged.SpecialType = res.Playlist.SpecialType
				}
				a.selectedPlaylist = &merged
				for i := range a.navHistory {
					if a.navHistory[i].kind == routePlaylist && a.navHistory[i].playlist != nil && a.navHistory[i].playlist.ID == pl.ID {
						cp := merged
						a.navHistory[i].playlist = &cp
					}
				}
				a.playlistTracks = res.Tracks
				a.playlistTrackIdx = indices
			}
			a.playlistTrackLoading = false
		}
		a.mu.Unlock()
		a.invalidate()
	}()
}

func (a *App) openAlbumDetail(al protocol.Album) {
	a.pendingSourceLocate = false
	a.pendingSourceRoute = routeHome
	a.pendingSourceTrackID = 0
	a.resetDetailSearchAndScroll()
	cp := al
	a.loadAlbumDetail(cp)
	a.navigateTo(navEntry{kind: routeAlbum, album: &cp})
}

func (a *App) openAlbumDetailFromSource(al protocol.Album) {
	a.resetDetailSearchAndScroll()
	cp := al
	a.loadAlbumDetail(cp)
	a.navigateTo(navEntry{kind: routeAlbum, album: &cp})
}

func (a *App) loadAlbumDetail(al protocol.Album) {
	cp := al
	a.mu.Lock()
	a.selectedAlbum = &cp
	a.albumLoading = true
	a.albumTracks = nil
	a.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := a.client.AlbumDetail(ctx, al.ID)
		if err != nil {
			a.setError("加载专辑失败: " + err.Error())
		}
		a.mu.Lock()
		if a.selectedAlbum != nil && a.selectedAlbum.ID == al.ID {
			if err == nil {
				if res.Album.ID != 0 {
					a.selectedAlbum = &res.Album
				}
				a.albumTracks = res.Tracks
			}
			a.albumLoading = false
		}
		a.mu.Unlock()
		a.invalidate()
	}()
}

func (a *App) openArtistDetail(ar protocol.Artist) {
	a.pendingSourceLocate = false
	a.pendingSourceRoute = routeHome
	a.pendingSourceTrackID = 0
	a.resetDetailSearchAndScroll()
	cp := ar
	a.loadArtistDetail(cp)
	a.navigateTo(navEntry{kind: routeArtist, artist: &cp})
}

func (a *App) openArtistDetailFromSource(ar protocol.Artist) {
	a.resetDetailSearchAndScroll()
	cp := ar
	a.loadArtistDetail(cp)
	a.navigateTo(navEntry{kind: routeArtist, artist: &cp})
}

func (a *App) loadArtistDetail(ar protocol.Artist) {
	cp := ar
	a.mu.Lock()
	a.selectedArtist = &cp
	a.artistLoading = true
	a.artistTracks = nil
	a.artistAlbums = nil
	a.artistTab = 0
	a.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := a.client.ArtistDetail(ctx, ar.ID)
		if err != nil {
			a.setError("加载歌手失败: " + err.Error())
		}
		a.mu.Lock()
		if a.selectedArtist != nil && a.selectedArtist.ID == ar.ID {
			if err == nil {
				if res.Artist.ID != 0 {
					art := res.Artist
					if !art.Followed && a.subArtistsLoaded {
						for _, sa := range a.subArtists {
							if sa.ID == art.ID {
								art.Followed = true
								break
							}
						}
					}
					a.selectedArtist = &art
				}
				a.artistTracks = res.Tracks
				a.artistAlbums = res.Albums
			}
			a.artistLoading = false
		}
		a.mu.Unlock()
		a.invalidate()
	}()
}

func primaryArtistQuery(raw string) string {
	s := strings.TrimSpace(raw)
	for _, sep := range []string{" / ", "/", "、", ","} {
		if idx := strings.Index(s, sep); idx > 0 {
			s = strings.TrimSpace(s[:idx])
			break
		}
	}
	return s
}

func (a *App) openArtistFromTrack(tr protocol.Track, idx int) {
	if idx >= 0 && idx < len(tr.Artists) && tr.Artists[idx].ID > 0 {
		ar := tr.Artists[idx]
		a.openArtistDetail(protocol.Artist{ID: ar.ID, Name: ar.Name})
		return
	}
	a.openArtistByName(tr.Artist)
}

func (a *App) openAlbumFromTrack(tr protocol.Track) {
	if tr.AlbumID > 0 {
		a.openAlbumDetail(protocol.Album{
			ID:     tr.AlbumID,
			Name:   tr.Album,
			Artist: tr.Artist,
			PicURL: tr.PicURL,
		})
		return
	}
	a.openAlbumByName(tr.Album)
}

func (a *App) navigateToPlaySource(src *protocol.PlaySource) {
	if src == nil || strings.TrimSpace(src.Kind) == "" {
		return
	}
	a.mu.Lock()
	var curID int64
	if a.snap.Current != nil {
		curID = a.snap.Current.ID
	}
	a.mu.Unlock()

	switch strings.ToLower(strings.TrimSpace(src.Kind)) {
	case "playlist":
		if src.ID > 0 {
			pl := protocol.Playlist{ID: src.ID, Name: src.Name, CoverURL: src.CoverURL}
			a.mu.Lock()
			enrichFrom := func(list []protocol.Playlist) {
				for _, p := range list {
					if p.ID != src.ID {
						continue
					}
					if pl.CoverURL == "" {
						pl.CoverURL = p.CoverURL
					}
					if pl.Name == "" {
						pl.Name = p.Name
					}
					if pl.Creator == "" {
						pl.Creator = p.Creator
					}
					if pl.TrackCount == 0 {
						pl.TrackCount = p.TrackCount
					}
				}
			}
			enrichFrom(a.playlists)
			enrichFrom(a.recommendPlaylists)
			enrichFrom(a.toplists)
			enrichFrom(a.explorePlaylists)
			enrichFrom(a.searchPlaylists)
			a.mu.Unlock()
			a.pendingSourceLocate = true
			a.pendingSourceRoute = routePlaylist
			a.pendingSourceTrackID = curID
			a.openPlaylistDetailFromSource(pl)
		} else {
			a.navigateTo(navEntry{kind: routeLibrary})
		}
	case "album":
		if src.ID > 0 {
			a.pendingSourceLocate = true
			a.pendingSourceRoute = routeAlbum
			a.pendingSourceTrackID = curID
			a.openAlbumDetailFromSource(protocol.Album{ID: src.ID, Name: src.Name, PicURL: src.CoverURL})
		} else if src.Name != "" {
			a.pendingSourceLocate = true
			a.pendingSourceRoute = routeAlbum
			a.pendingSourceTrackID = curID
			a.openAlbumByName(src.Name)
		}
	case "artist":
		if src.ID > 0 {
			a.pendingSourceLocate = true
			a.pendingSourceRoute = routeArtist
			a.pendingSourceTrackID = curID
			a.openArtistDetailFromSource(protocol.Artist{ID: src.ID, Name: src.Name, PicURL: src.CoverURL})
		} else if src.Name != "" {
			a.pendingSourceLocate = true
			a.pendingSourceRoute = routeArtist
			a.pendingSourceTrackID = curID
			a.openArtistByName(src.Name)
		}
	case "search":
		if src.Name != "" {
			a.runSearchWithQuery(src.Name, 1)
		} else {
			a.navigateTo(navEntry{kind: routeSearch})
		}
	case "cloud":
		a.pendingSourceLocate = true
		a.pendingSourceRoute = routeCloud
		a.pendingSourceTrackID = curID
		a.navigateTo(navEntry{kind: routeCloud})
	case "daily":
		a.pendingSourceLocate = true
		a.pendingSourceRoute = routeDaily
		a.pendingSourceTrackID = curID
		a.navigateTo(navEntry{kind: routeDaily})
	case "toplist":
		a.mu.Lock()
		a.exploreCategory = "排行榜"
		a.mu.Unlock()
		a.navigateTo(navEntry{kind: routeExplore})
	case "explore":
		if src.Name != "" {
			a.mu.Lock()
			a.exploreCategory = src.Name
			a.mu.Unlock()
		}
		a.navigateTo(navEntry{kind: routeExplore})
	case "fm":
		a.navigateTo(navEntry{kind: routeHome})
	case "recent":
		a.libFilter = 5
		a.ensureRecentSongsLoaded()
		a.navigateTo(navEntry{kind: routeLibrary})
	case "intelligence":
		if len(a.playlists) > 0 {
			a.openPlaylistDetail(a.playlists[0])
		} else {
			a.navigateTo(navEntry{kind: routeLibrary})
		}
	}
}

func (a *App) ensureRecentSongsLoaded() {
	a.mu.Lock()
	skip := a.recentSongsLoaded || a.recentSongsLoading
	a.mu.Unlock()
	if skip {
		return
	}
	a.loadRecentSongs(false)
}

func (a *App) loadRecentSongs(force bool) {
	a.mu.Lock()
	if a.recentSongsLoading && !force {
		a.mu.Unlock()
		return
	}
	a.recentSongsLoading = true
	a.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		songs, err := a.client.RecentSongs(ctx, 100)
		a.mu.Lock()
		if err == nil {
			a.recentSongs = songs
			a.recentSongsLoaded = true
		}
		a.recentSongsLoading = false
		a.mu.Unlock()
		if err != nil {
			a.setError("获取最近播放失败: " + err.Error())
		}
		a.invalidate()
	}()
}

func (a *App) togglePlaylistSub(pl protocol.Playlist) {
	if pl.ID <= 0 {
		return
	}
	next := !pl.Subscribed
	a.mu.Lock()
	if a.selectedPlaylist != nil && a.selectedPlaylist.ID == pl.ID {
		cp := *a.selectedPlaylist
		cp.Subscribed = next
		a.selectedPlaylist = &cp
	}
	a.mu.Unlock()
	a.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := a.client.SubPlaylist(ctx, pl.ID, next); err != nil {
			a.setError("歌单收藏操作失败: " + err.Error())
			a.mu.Lock()
			if a.selectedPlaylist != nil && a.selectedPlaylist.ID == pl.ID {
				cp := *a.selectedPlaylist
				cp.Subscribed = !next
				a.selectedPlaylist = &cp
			}
			a.mu.Unlock()
			a.invalidate()
			return
		}
		a.loadLikedTracks(true)
	}()
}

func (a *App) startIntelligenceMode(pid, seedSongID int64) {
	if pid <= 0 || seedSongID <= 0 {
		return
	}
	a.mu.Lock()
	if a.heartModeLoading {
		a.mu.Unlock()
		return
	}
	a.heartModeLoading = true
	a.mu.Unlock()
	a.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		tracks, err := a.client.IntelligenceList(ctx, seedSongID, pid)
		a.mu.Lock()
		a.heartModeLoading = false
		a.mu.Unlock()
		if err != nil {
			a.setError("开启心动模式失败: " + err.Error())
			a.invalidate()
			return
		}
		if len(tracks) == 0 {
			a.setError("心动模式暂无推荐歌曲")
			a.invalidate()
			return
		}
		a.playQueueWithSource(tracks, 0, &protocol.PlaySource{Kind: "intelligence", ID: pid, Name: "心动模式"})
		a.invalidate()
	}()
}

func (a *App) trashFMTrack(songID int64) {
	if songID <= 0 {
		return
	}
	a.mu.Lock()
	var posSec int64
	if a.snap.Current != nil && a.snap.Current.ID == songID {
		posSec = a.snap.PositionMs / 1000
	}
	if len(a.fmTracks) > 0 {
		filtered := make([]protocol.Track, 0, len(a.fmTracks))
		curIdx := a.fmIndex
		removedBeforeOrAt := -1
		for i, tr := range a.fmTracks {
			if tr.ID == songID {
				removedBeforeOrAt = i
				continue
			}
			filtered = append(filtered, tr)
		}
		a.fmTracks = filtered
		if len(a.fmTracks) == 0 {
			a.fmIndex = 0
		} else if removedBeforeOrAt >= 0 && removedBeforeOrAt < curIdx {
			a.fmIndex = max(0, curIdx-1)
		} else if a.fmIndex >= len(a.fmTracks) {
			a.fmIndex = 0
		}
	}
	a.mu.Unlock()
	a.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := a.client.FMTrash(ctx, songID, posSec); err != nil {
			a.setError("移入垃圾桶失败: " + err.Error())
		}
	}()

	a.playPersonalFM(false)
}

func (a *App) ensureSubAlbumsLoaded() {
	a.mu.Lock()
	skip := a.subAlbumsLoaded || a.subAlbumsLoading
	a.mu.Unlock()
	if skip {
		return
	}
	a.loadSubAlbums(false)
}

func (a *App) loadSubAlbums(force bool) {
	a.mu.Lock()
	if a.subAlbumsLoading && !force {
		a.mu.Unlock()
		return
	}
	a.subAlbumsLoading = true
	a.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		albs, err := a.client.SubscribedAlbums(ctx)
		a.mu.Lock()
		if err == nil {
			a.subAlbums = albs
			a.subAlbumsLoaded = true
		}
		a.subAlbumsLoading = false
		a.mu.Unlock()
		if err != nil {
			a.setError("获取收藏专辑失败: " + err.Error())
		}
		a.invalidate()
	}()
}

func (a *App) toggleAlbumSub(al protocol.Album) {
	if al.ID <= 0 {
		return
	}
	next := !al.Subscribed
	a.mu.Lock()
	if a.selectedAlbum != nil && a.selectedAlbum.ID == al.ID {
		cp := *a.selectedAlbum
		cp.Subscribed = next
		a.selectedAlbum = &cp
	}
	a.subAlbumsLoaded = false
	a.mu.Unlock()
	a.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := a.client.SubAlbum(ctx, al.ID, next); err != nil {
			a.setError("专辑收藏操作失败: " + err.Error())
			a.mu.Lock()
			if a.selectedAlbum != nil && a.selectedAlbum.ID == al.ID {
				cp := *a.selectedAlbum
				cp.Subscribed = !next
				a.selectedAlbum = &cp
			}
			a.mu.Unlock()
			a.invalidate()
			return
		}
		a.loadSubAlbums(true)
	}()
}

func (a *App) ensureSubArtistsLoaded() {
	a.mu.Lock()
	skip := a.subArtistsLoaded || a.subArtistsLoading
	a.mu.Unlock()
	if skip {
		return
	}
	a.loadSubArtists(false)
}

func (a *App) loadSubArtists(force bool) {
	a.mu.Lock()
	if a.subArtistsLoading && !force {
		a.mu.Unlock()
		return
	}
	a.subArtistsLoading = true
	a.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		arts, err := a.client.SubscribedArtists(ctx)
		a.mu.Lock()
		if err == nil {
			a.subArtists = arts
			a.subArtistsLoaded = true
			if a.selectedArtist != nil {
				for _, sa := range arts {
					if sa.ID == a.selectedArtist.ID {
						cp := *a.selectedArtist
						cp.Followed = true
						a.selectedArtist = &cp
						break
					}
				}
			}
		}
		a.subArtistsLoading = false
		a.mu.Unlock()
		if err != nil {
			a.setError("获取关注歌手失败: " + err.Error())
		}
		a.invalidate()
	}()
}

func (a *App) toggleArtistFollow(ar protocol.Artist) {
	if ar.ID <= 0 {
		return
	}
	next := !ar.Followed
	a.mu.Lock()
	if a.selectedArtist != nil && a.selectedArtist.ID == ar.ID {
		cp := *a.selectedArtist
		cp.Followed = next
		a.selectedArtist = &cp
	}
	a.subArtistsLoaded = false
	a.mu.Unlock()
	a.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := a.client.SubArtist(ctx, ar.ID, next); err != nil {
			a.setError("关注操作失败: " + err.Error())
			a.mu.Lock()
			if a.selectedArtist != nil && a.selectedArtist.ID == ar.ID {
				cp := *a.selectedArtist
				cp.Followed = !next
				a.selectedArtist = &cp
			}
			a.mu.Unlock()
			a.invalidate()
			return
		}
		a.loadSubArtists(true)
	}()
}

func (a *App) openArtistByName(name string) {
	q := primaryArtistQuery(name)
	if q == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res, err := a.client.Search(ctx, q, 100, 5, 0)
		if err == nil && len(res.Artists) > 0 {
			chosen := res.Artists[0]
			for _, ar := range res.Artists {
				if strings.EqualFold(ar.Name, q) {
					chosen = ar
					break
				}
			}
			a.navigateToFromBG(navEntry{kind: routeArtist, artist: &chosen})
			return
		}
		a.navigateToFromBG(navEntry{kind: routeSearch, query: q, searchTy: 100})
	}()
}

func (a *App) openAlbumByName(name string) {
	q := strings.TrimSpace(name)
	if q == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res, err := a.client.Search(ctx, q, 10, 5, 0)
		if err == nil && len(res.Albums) > 0 {
			chosen := res.Albums[0]
			for _, al := range res.Albums {
				if strings.EqualFold(al.Name, q) {
					chosen = al
					break
				}
			}
			a.navigateToFromBG(navEntry{kind: routeAlbum, album: &chosen})
			return
		}
		a.navigateToFromBG(navEntry{kind: routeSearch, query: q, searchTy: 10})
	}()
}

func (a *App) navigateToFromBG(entry navEntry) {
	cp := entry
	a.mu.Lock()
	a.pendingNav = &cp
	a.mu.Unlock()
	a.invalidate()
}

func (a *App) ensureCloudLoaded() {
	a.mu.Lock()
	skip := a.cloudLoaded || a.cloudLoading
	a.mu.Unlock()
	if skip {
		return
	}
	a.loadCloud(true)
}

func (a *App) loadCloud(reset bool) {
	a.mu.Lock()
	if !reset && a.cloudLoading {
		a.mu.Unlock()
		return
	}
	if reset {
		a.cloudLoadSeq++
	}
	seq := a.cloudLoadSeq
	a.cloudLoading = true
	offset := 0
	if !reset {
		offset = len(a.cloudTracks)
	}
	a.mu.Unlock()

	go func() {
		const pageSize = 200
		const maxAutoPages = 50
		for page := 0; page < maxAutoPages; page++ {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			res, err := a.client.Cloud(ctx, pageSize, offset)
			cancel()

			a.mu.Lock()
			if seq != a.cloudLoadSeq {
				a.mu.Unlock()
				return
			}
			if err != nil {
				a.cloudLoading = false
				a.mu.Unlock()
				a.setError("加载云盘失败: " + err.Error())
				a.invalidate()
				return
			}
			if reset && page == 0 {
				a.cloudTracks = res.Tracks
				a.cloudTrackIdx = buildCloudTrackIndices(res.Tracks)
			} else if len(res.Tracks) > 0 {
				merged := make([]protocol.Track, len(a.cloudTracks)+len(res.Tracks))
				copy(merged, a.cloudTracks)
				copy(merged[len(a.cloudTracks):], res.Tracks)
				a.cloudTracks = merged
				mergedIdx := make([]pinyin.TrackIndex, len(a.cloudTrackIdx)+len(res.Tracks))
				copy(mergedIdx, a.cloudTrackIdx)
				copy(mergedIdx[len(a.cloudTrackIdx):], buildCloudTrackIndices(res.Tracks))
				a.cloudTrackIdx = mergedIdx
			}
			a.cloudTotal = res.Total
			a.cloudHasMore = res.HasMore && len(res.Tracks) > 0
			a.cloudLoaded = true
			hasMore := a.cloudHasMore
			offset = len(a.cloudTracks)
			if !hasMore {
				a.cloudLoading = false
			}
			a.mu.Unlock()
			a.invalidate()

			if !hasMore {
				return
			}
		}
		a.mu.Lock()
		if seq == a.cloudLoadSeq {
			a.cloudLoading = false
		}
		a.mu.Unlock()
		a.invalidate()
	}()
}

func (a *App) doSearch() {
	q := strings.TrimSpace(a.searchEditor.Text())
	if q == "" {
		return
	}
	a.runSearchWithQuery(q, a.searchType)
}

func (a *App) runSearchWithQuery(q string, typ int) {
	if typ == 0 {
		typ = 1
	}
	a.mu.Lock()
	a.searchQuery = q
	a.searchType = typ
	a.searchSeq++
	seq := a.searchSeq
	a.searchLoading = true
	a.mu.Unlock()

	a.navigateTo(navEntry{kind: routeSearch, query: q, searchTy: typ})

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := a.client.Search(ctx, q, typ, 40, 0)
		a.mu.Lock()
		if seq != a.searchSeq {
			a.mu.Unlock()
			return
		}
		if err == nil {
			switch typ {
			case 1000:
				a.searchPlaylists = res.Playlists
			case 10:
				a.searchAlbums = res.Albums
			case 100:
				a.searchArtists = res.Artists
			default:
				a.searchSongs = res.Songs
			}
		}
		a.searchLoading = false
		a.mu.Unlock()
		if err != nil {
			a.setError("搜索失败: " + err.Error())
		}
		a.invalidate()
	}()
}

func (a *App) openAddToPlaylist(tr protocol.Track) {
	a.ensureLikedLoaded()
	cp := tr
	a.addTargetTrack = &cp
}

func (a *App) manipulatePlaylist(op string, pid, trackID int64) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := a.client.ManipulatePlaylist(ctx, op, pid, trackID); err != nil {
			a.setError("歌单操作失败: " + err.Error())
			return
		}
		a.mu.Lock()
		var reopen *protocol.Playlist
		if a.selectedPlaylist != nil && a.selectedPlaylist.ID == pid {
			cp := *a.selectedPlaylist
			reopen = &cp
		}
		a.mu.Unlock()
		if reopen != nil {
			a.loadPlaylistDetail(*reopen)
		}
	}()
}

func (a *App) createPlaylist(name string, privacy bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	a.mu.Lock()
	if a.createPlSubmitting {
		a.mu.Unlock()
		return
	}
	a.createPlSubmitting = true
	a.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		_, err := a.client.CreatePlaylist(ctx, name, privacy)
		a.mu.Lock()
		a.createPlSubmitting = false
		if err == nil {
			a.createPlDone = true
		}
		a.mu.Unlock()
		if err != nil {
			a.setError("新建歌单失败: " + err.Error())
			return
		}
		a.loadLikedTracks(true)
		a.invalidate()
	}()
}

func (a *App) deletePlaylist(pid int64, goBackAfter bool) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if err := a.client.DeletePlaylist(ctx, pid); err != nil {
			a.setError("删除歌单失败: " + err.Error())
			return
		}
		a.loadLikedTracks(true)
		if goBackAfter {
			a.mu.Lock()
			if a.selectedPlaylist != nil && a.selectedPlaylist.ID == pid {
				a.selectedPlaylist = nil
				a.playlistTracks = nil
				a.playlistTrackIdx = nil
				a.pendingBack = true
			}
			a.mu.Unlock()
		}
		a.invalidate()
	}()
}

func (a *App) relaunchUI() {
	a.unsuspendHotkeysSyncIfRecording()
	a.restoreFullscreenLyricIfNeeded(true)
	a.syncWindowState(true)
	exe, err := os.Executable()
	if err != nil {
		a.setError(err.Error())
		return
	}
	proc, err := platformStartGUIProcess(exe)
	if err != nil {
		a.setError(err.Error())
		return
	}
	_ = proc.Release()
	os.Exit(0)
}

func (a *App) doLogout() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = a.client.Logout(ctx)
		a.mu.Lock()
		a.likedTracks = nil
		a.likedLoaded = false
		a.playlists = nil
		a.playlistsLoaded = false
		a.subAlbums = nil
		a.subAlbumsLoaded = false
		a.subArtists = nil
		a.subArtistsLoaded = false
		a.recentSongs = nil
		a.recentSongsLoaded = false
		a.recentSongsLoading = false
		a.selectedPlaylist = nil
		a.playlistTracks = nil
		a.playlistTrackIdx = nil
		a.cloudTracks = nil
		a.cloudTrackIdx = nil
		a.cloudTotal = 0
		a.cloudHasMore = false
		a.cloudLoading = false
		a.cloudLoaded = false
		a.cloudLoadSeq++
		a.pendingCloudSearchClear = true
		a.dailySongs = nil
		a.lastLikeVer = 0
		a.mu.Unlock()
		a.loadHome(true)
		a.invalidate()
	}()
}

func (a *App) resetSensitiveLoginEditors() {
	a.loginCaptchaEd = widget.Editor{
		SingleLine: true,
		Submit:     true,
		Filter:     "0123456789",
	}
	a.loginPasswordEd = widget.Editor{
		SingleLine: true,
		Submit:     true,
		Mask:       '•',
	}
}

func (a *App) initLoginModalWidgets() {
	if a.loginEditorsInit {
		return
	}
	a.loginEditorsInit = true
	a.loginModalList.List.Axis = layout.Vertical
	a.loginCountryEd.SingleLine = true
	a.loginCountryEd.Filter = "0123456789"
	if strings.TrimSpace(a.loginCountryEd.Text()) == "" {
		a.loginCountryEd.SetText("86")
	}
	a.loginPhoneEd.SingleLine = true
	a.loginPhoneEd.Filter = "0123456789"
	a.loginAccountEd.SingleLine = true
	a.resetSensitiveLoginEditors()
}

func defaultLoginTab(widthDp float32) int {
	if runtime.GOOS == "android" || (widthDp > 0 && widthDp < 600) {
		return loginTabCaptcha
	}
	return loginTabQR
}

func formatIPCError(err error) string {
	if err == nil {
		return ""
	}
	s := strings.TrimSpace(err.Error())
	for _, prefix := range []string{"http 400: ", "http 502: ", "http 500: ", "http 401: "} {
		if strings.HasPrefix(s, prefix) {
			s = strings.TrimSpace(strings.TrimPrefix(s, prefix))
			break
		}
	}
	return s
}

func (a *App) startQRModal() {
	a.initLoginModalWidgets()
	a.resetSensitiveLoginEditors()
	a.mu.Lock()
	oldCancel := a.qrCancel
	a.qrCancel = nil
	a.loginReqEpoch++
	a.pendingLoginClear = false
	wDp := a.lastFrameWidthDp
	if wDp <= 0 && a.frameRawSize.X > 0 {
		px := a.lastPxPerDp
		if px <= 0 {
			px = 1
		}
		wDp = float32(a.frameRawSize.X) / px
	}
	tab := defaultLoginTab(wDp)
	a.loginTab = tab
	a.qrVisible = true
	a.qrReady = false
	a.qrOp = paint.ImageOp{}
	a.qrStatus = ""
	a.loginSubmitting = false
	a.captchaSending = false
	a.loginErrMsg = ""
	a.loginInfoMsg = ""
	a.mu.Unlock()
	if oldCancel != nil {
		oldCancel()
	}
	if tab == loginTabQR {
		a.startQRPolling()
	}
	a.invalidate()
}

func (a *App) switchLoginTab(tab int) {
	if tab < loginTabCaptcha || tab > loginTabQR {
		tab = loginTabCaptcha
	}
	a.mu.Lock()
	if a.loginTab == tab && (tab != loginTabQR || a.qrCancel != nil || a.qrReady) {
		a.mu.Unlock()
		return
	}
	oldCancel := a.qrCancel
	if tab != loginTabQR {
		a.qrCancel = nil
		a.qrReady = false
		a.qrOp = paint.ImageOp{}
	}
	a.loginReqEpoch++
	a.loginTab = tab
	a.loginErrMsg = ""
	a.loginInfoMsg = ""
	a.mu.Unlock()
	if tab != loginTabQR && oldCancel != nil {
		oldCancel()
	}
	if tab == loginTabQR {
		a.startQRPolling()
	}
	a.invalidate()
}

func (a *App) startQRPolling() {
	a.mu.Lock()
	oldCancel := a.qrCancel
	ctx, cancel := context.WithCancel(context.Background())
	a.qrCancel = cancel
	a.qrReady = false
	a.qrOp = paint.ImageOp{}
	a.qrStatus = "正在获取二维码..."
	a.mu.Unlock()
	if oldCancel != nil {
		oldCancel()
	}

	go func() {
		startRes, err := a.client.QRStart(ctx)
		if err != nil {
			a.mu.Lock()
			if ctx.Err() == nil && a.qrCancel != nil && a.loginTab == loginTabQR {
				a.qrStatus = "获取二维码失败: " + formatIPCError(err)
			}
			a.mu.Unlock()
			a.invalidate()
			return
		}
		pngData, err := base64.StdEncoding.DecodeString(startRes.QRPNGBase64)
		if err == nil {
			if img, err := png.Decode(bytes.NewReader(pngData)); err == nil {
				a.mu.Lock()
				if ctx.Err() == nil && a.loginTab == loginTabQR {
					a.qrOp = paint.NewImageOp(img)
					a.qrReady = true
					a.qrStatus = "请使用网易云音乐 App 扫码登录"
				}
				a.mu.Unlock()
				a.invalidate()
			}
		}

		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				chkCtx, chkCancel := context.WithTimeout(ctx, 25*time.Second)
				chk, err := a.client.QRCheck(chkCtx, startRes.UniKey)
				chkCancel()
				if err != nil {
					if ctx.Err() != nil {
						return
					}
					continue
				}
				switch chk.Code {
				case 800:
					a.mu.Lock()
					if ctx.Err() == nil && a.loginTab == loginTabQR {
						a.qrStatus = "二维码已过期，请点击刷新"
					}
					a.mu.Unlock()
					a.invalidate()
					return
				case 801:
					a.mu.Lock()
					if ctx.Err() == nil && a.loginTab == loginTabQR {
						a.qrStatus = "等待扫码..."
					}
					a.mu.Unlock()
				case 802:
					a.mu.Lock()
					if ctx.Err() == nil && a.loginTab == loginTabQR {
						a.qrStatus = "扫码成功，请在手机上确认"
					}
					a.mu.Unlock()
					a.invalidate()
				case 803:
					if chk.Profile == nil {
						msg := "登录成功，但获取账号信息失败"
						if chk.Message != "" {
							msg += ": " + chk.Message
						}
						a.mu.Lock()
						if ctx.Err() == nil && a.loginTab == loginTabQR {
							a.qrStatus = msg
						}
						a.mu.Unlock()
						a.invalidate()
						return
					}
					a.completeLoginSuccess(chk.Profile)
					return
				}
			}
		}
	}()
}

func (a *App) completeLoginSuccess(prof *protocol.UserProfile) {
	a.mu.Lock()
	cancel := a.qrCancel
	a.qrCancel = nil
	a.qrVisible = false
	a.qrOp = paint.ImageOp{}
	a.qrReady = false
	a.qrStatus = ""
	a.loginSubmitting = false
	a.captchaSending = false
	a.loginErrMsg = ""
	a.loginInfoMsg = ""
	a.pendingLoginClear = true
	a.loginReqEpoch++
	if prof != nil && prof.UserID != 0 {
		a.snap.User = prof
	}
	a.likedLoaded = false
	a.playlistsLoaded = false
	a.cloudLoaded = false
	a.cloudTracks = nil
	a.cloudTrackIdx = nil
	a.cloudTotal = 0
	a.cloudHasMore = false
	a.cloudLoading = false
	a.cloudLoadSeq++
	a.pendingCloudSearchClear = true
	a.homeLoaded = false
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	a.ensureLikedLoaded()
	a.loadHome(true)
	a.invalidate()
}

func (a *App) sendLoginCaptcha() {
	phone := strings.TrimSpace(a.loginPhoneEd.Text())
	ctcode := strings.TrimSpace(a.loginCountryEd.Text())
	if ctcode == "" {
		ctcode = "86"
	}
	if phone == "" {
		a.mu.Lock()
		a.loginErrMsg = "请输入手机号"
		a.loginInfoMsg = ""
		a.mu.Unlock()
		a.invalidate()
		return
	}
	a.mu.Lock()
	if a.captchaSending || time.Now().Before(a.captchaCooldownUntil) {
		a.mu.Unlock()
		return
	}
	reqEpoch := a.loginReqEpoch
	a.captchaSending = true
	a.loginErrMsg = ""
	a.loginInfoMsg = ""
	a.mu.Unlock()
	a.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		err := a.client.SendCaptcha(ctx, protocol.CaptchaSendRequest{
			Phone:       phone,
			CountryCode: ctcode,
		})
		a.mu.Lock()
		if a.loginReqEpoch != reqEpoch {
			a.mu.Unlock()
			return
		}
		a.captchaSending = false
		if err != nil {
			a.loginErrMsg = formatIPCError(err)
			a.loginInfoMsg = ""
		} else {
			a.captchaCooldownUntil = time.Now().Add(60 * time.Second)
			a.loginErrMsg = ""
			a.loginInfoMsg = "验证码已发送，请注意查收短信"
		}
		a.mu.Unlock()
		a.invalidate()
	}()
}

func (a *App) submitDirectLogin() {
	a.mu.Lock()
	tab := a.loginTab
	if a.loginSubmitting {
		a.mu.Unlock()
		return
	}
	reqEpoch := a.loginReqEpoch
	a.mu.Unlock()

	ctcode := strings.TrimSpace(a.loginCountryEd.Text())
	if ctcode == "" {
		ctcode = "86"
	}

	switch tab {
	case loginTabCaptcha:
		phone := strings.TrimSpace(a.loginPhoneEd.Text())
		code := strings.TrimSpace(a.loginCaptchaEd.Text())
		if phone == "" {
			a.mu.Lock()
			a.loginErrMsg = "请输入手机号"
			a.loginInfoMsg = ""
			a.mu.Unlock()
			a.invalidate()
			return
		}
		if code == "" {
			a.mu.Lock()
			a.loginErrMsg = "请输入短信验证码"
			a.loginInfoMsg = ""
			a.mu.Unlock()
			a.invalidate()
			return
		}
		a.mu.Lock()
		a.loginSubmitting = true
		a.loginErrMsg = ""
		a.loginInfoMsg = ""
		a.mu.Unlock()
		a.invalidate()

		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			res, err := a.client.LoginCellphone(ctx, protocol.CellphoneLoginRequest{
				Phone:       phone,
				CountryCode: ctcode,
				Captcha:     code,
			})
			a.mu.Lock()
			if a.loginReqEpoch != reqEpoch {
				a.mu.Unlock()
				return
			}
			a.mu.Unlock()
			if err != nil || res.Profile == nil || res.Profile.UserID == 0 {
				msg := "验证码登录失败，请稍后重试"
				if err != nil {
					msg = formatIPCError(err)
				} else if res.Message != "" {
					msg = res.Message
				}
				a.mu.Lock()
				if a.loginReqEpoch == reqEpoch {
					a.loginSubmitting = false
					a.loginErrMsg = msg
					a.loginInfoMsg = ""
				}
				a.mu.Unlock()
				a.invalidate()
				return
			}
			a.completeLoginSuccess(res.Profile)
		}()
	case loginTabPassword:
		acc := strings.TrimSpace(a.loginAccountEd.Text())
		pwd := a.loginPasswordEd.Text()
		if acc == "" {
			a.mu.Lock()
			a.loginErrMsg = "请输入手机号或邮箱"
			a.loginInfoMsg = ""
			a.mu.Unlock()
			a.invalidate()
			return
		}
		if pwd == "" {
			a.mu.Lock()
			a.loginErrMsg = "请输入登录密码"
			a.loginInfoMsg = ""
			a.mu.Unlock()
			a.invalidate()
			return
		}
		a.mu.Lock()
		a.loginSubmitting = true
		a.loginErrMsg = ""
		a.loginInfoMsg = ""
		a.mu.Unlock()
		a.invalidate()

		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			res, err := a.client.LoginPassword(ctx, protocol.PasswordLoginRequest{
				Account:     acc,
				Password:    pwd,
				CountryCode: ctcode,
			})
			a.mu.Lock()
			if a.loginReqEpoch != reqEpoch {
				a.mu.Unlock()
				return
			}
			a.mu.Unlock()
			if err != nil || res.Profile == nil || res.Profile.UserID == 0 {
				msg := "密码登录失败，请检查账号或密码"
				if err != nil {
					msg = formatIPCError(err)
				} else if res.Message != "" {
					msg = res.Message
				}
				a.mu.Lock()
				if a.loginReqEpoch == reqEpoch {
					a.loginSubmitting = false
					a.loginErrMsg = msg
					a.loginInfoMsg = ""
				}
				a.mu.Unlock()
				a.invalidate()
				return
			}
			a.completeLoginSuccess(res.Profile)
		}()
	}
}

func (a *App) closeQRModal() {
	a.mu.Lock()
	cancel := a.qrCancel
	a.qrCancel = nil
	a.qrVisible = false
	a.qrOp = paint.ImageOp{}
	a.qrReady = false
	a.qrStatus = ""
	a.loginSubmitting = false
	a.captchaSending = false
	a.loginErrMsg = ""
	a.loginInfoMsg = ""
	a.pendingLoginClear = false
	a.loginReqEpoch++
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	a.resetSensitiveLoginEditors()
}

func (a *App) openFontPicker(curFamily, target string) {
	if target != "ui" && target != "np_lyric" {
		target = "lyric"
	}
	a.mu.Lock()
	a.fontPickerVisible = true
	a.fontPickerTarget = target
	a.fontCustomEditor.SetText(curFamily)
	needLoad := len(a.systemFonts) == 0 && !a.fontPickerLoading
	if needLoad {
		a.fontPickerLoading = true
	}
	a.filterFontsLocked()
	a.mu.Unlock()
	a.invalidate()
	if !needLoad {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		fonts, err := a.client.Fonts(ctx)
		a.mu.Lock()
		a.fontPickerLoading = false
		if err == nil && len(fonts) > 0 {
			a.systemFonts = fonts
			a.filterFontsLocked()
		}
		a.mu.Unlock()
		if err != nil {
			a.setError("获取系统字体失败: " + err.Error())
		}
		a.invalidate()
	}()
}

func (a *App) updateFontFilter(q string) {
	trimmed := strings.TrimSpace(q)
	a.mu.Lock()
	changed := a.fontSearchQuery != trimmed
	a.fontSearchQuery = trimmed
	if changed {
		a.filterFontsLocked()
	}
	a.mu.Unlock()
	if changed {
		a.invalidate()
	}
}

func (a *App) filterFontsLocked() {
	q := strings.ToLower(strings.TrimSpace(a.fontSearchQuery))
	if q == "" {
		a.filteredFonts = a.systemFonts
		return
	}
	out := make([]string, 0, len(a.systemFonts))
	for _, f := range a.systemFonts {
		if strings.Contains(strings.ToLower(f), q) {
			out = append(out, f)
		}
	}
	a.filteredFonts = out
}

func (a *App) sendLyricColor(target int, hexColor string) {
	req := protocol.ControlRequest{Action: "set_lyric_style"}
	switch target {
	case 0:
		req.LyricHighlightColor = hexColor
	case 1:
		req.LyricNormalColor = hexColor
	case 2:
		req.LyricSubColor = hexColor
	case 3:
		req.LyricOutlineColor = hexColor
	}
	a.sendControl(req)
}

func (a *App) browseCacheFolder(curDir string) {
	if !a.pickingFolder.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer a.pickingFolder.Store(false)
		chosen, ok := platformBrowseFolder("选择音频缓存目录", curDir)
		if !ok || strings.TrimSpace(chosen) == "" {
			return
		}
		a.sendControl(protocol.ControlRequest{
			Action:   "set_cache_config",
			CacheDir: chosen,
		})
	}()
}

func (a *App) applyCacheDirText(raw string) {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		a.setError("请输入有效的缓存目录")
		return
	}
	a.sendControl(protocol.ControlRequest{
		Action:   "set_cache_config",
		CacheDir: clean,
	})
}

func (a *App) applyCacheMaxText(raw string) {
	txt := strings.TrimSpace(raw)
	mb, err := strconv.ParseInt(txt, 10, 64)
	if err != nil || mb < -1 {
		a.setError(fmt.Sprintf("缓存上限格式无效: %q", txt))
		return
	}
	a.sendControl(protocol.ControlRequest{
		Action:     "set_cache_config",
		CacheMaxMB: &mb,
	})
}

func buildPlaylistTrackIndices(tracks []protocol.Track) []pinyin.TrackIndex {
	if len(tracks) == 0 {
		return nil
	}
	indices := make([]pinyin.TrackIndex, len(tracks))
	for i, tr := range tracks {
		indices[i] = pinyin.BuildTrackIndex(tr.Name, tr.Alias, tr.Artist, tr.Album)
	}
	return indices
}

func buildCloudTrackIndices(tracks []protocol.Track) []pinyin.TrackIndex {
	if len(tracks) == 0 {
		return nil
	}
	indices := make([]pinyin.TrackIndex, len(tracks))
	for i, tr := range tracks {
		alias := tr.Alias
		if fn := strings.TrimSpace(tr.FileName); fn != "" && !strings.EqualFold(fn, tr.Name) {
			if alias == "" {
				alias = fn
			} else {
				alias = alias + " " + fn
			}
		}
		indices[i] = pinyin.BuildTrackIndex(tr.Name, alias, tr.Artist, tr.Album)
	}
	return indices
}

func filterPlaylistTracks(tracks []protocol.Track, indices []pinyin.TrackIndex, query string) ([]protocol.Track, []int) {
	tokens := pinyin.ParseQueryTokens(query)
	if len(tokens) == 0 {
		return tracks, nil
	}
	if len(indices) != len(tracks) {
		indices = buildPlaylistTrackIndices(tracks)
	}
	filtered := make([]protocol.Track, 0, len(tracks))
	origIndices := make([]int, 0, len(tracks))
	for i, tr := range tracks {
		if pinyin.MatchTokens(indices[i], tokens) {
			filtered = append(filtered, tr)
			origIndices = append(origIndices, i)
		}
	}
	return filtered, origIndices
}

func (a *App) applyPendingSourceLocate(gtx layout.Context, v *frameView, list *widget.List, tracks []protocol.Track) {
	if !a.pendingSourceLocate || list == nil || v == nil {
		return
	}
	if a.pendingSourceRoute != routeHome && a.pendingSourceRoute != v.route {
		return
	}
	targetID := a.pendingSourceTrackID
	a.pendingSourceLocate = false
	a.pendingSourceRoute = routeHome
	a.pendingSourceTrackID = 0
	if targetID > 0 && len(tracks) > 0 {
		if idx := findTrackByID(tracks, targetID); idx >= 0 {
			list.List.Position = layout.Position{First: maxInt(0, idx-4), Offset: 0}
			a.locateFlashID = targetID
			a.locateFlashAnim = 1.0
			v.locateFlashID = targetID
			v.locateFlashAnim = 1.0
			a.widgetAnimating = true
			gtx.Execute(op.InvalidateCmd{})
			return
		}
	}
	list.List.Position = layout.Position{First: 0, Offset: 0}
	gtx.Execute(op.InvalidateCmd{})
}

func (a *App) checkForUpdates() {
	a.mu.Lock()
	if a.updateChecking {
		a.mu.Unlock()
		return
	}
	a.updateChecking = true
	a.updateErr = ""
	a.updateStatus = "正在检查 GitHub 最新版本..."
	a.mu.Unlock()
	a.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		isPortable := config.IsPortableMode()
		info, hasUpdate, err := updater.CheckLatest(ctx, config.AppVersion, isPortable, netease.InitialProxyURL())
		a.mu.Lock()
		a.updateChecking = false
		if err != nil {
			a.updateErr = "检查更新失败: " + err.Error()
			a.updateStatus = ""
		} else {
			prevTag := ""
			if a.updateRelease != nil {
				prevTag = a.updateRelease.TagName
			}
			a.updateRelease = info
			a.updateAvailable = hasUpdate
			if info.TagName != prevTag {
				a.updateDownloadedPath = ""
			}
			if hasUpdate {
				via := info.ViaProxy
				if via == "" {
					via = "直连"
				}
				a.updateStatus = fmt.Sprintf("发现新版本 %s (%s)", info.TagName, via)
			} else {
				a.updateStatus = fmt.Sprintf("已是最新版本 (v%s)", config.AppVersion)
			}
		}
		a.mu.Unlock()
		a.invalidate()
	}()
}

func (a *App) startUpdateDownload() {
	a.mu.Lock()
	if a.updateDownloading || a.updateRelease == nil || strings.TrimSpace(a.updateRelease.AssetURL) == "" {
		a.mu.Unlock()
		return
	}
	rel := *a.updateRelease
	ctx, cancel := context.WithCancel(context.Background())
	a.updateCancel = cancel
	a.updateDownloading = true
	a.updateErr = ""
	a.updateDownloadedPath = ""
	a.updateProgress = updater.DownloadProgress{Total: rel.AssetSize}
	a.updateStatus = "正在下载更新..."
	a.mu.Unlock()
	a.invalidate()

	go func() {
		defer cancel()
		path, err := updater.DownloadAsset(ctx, rel, netease.InitialProxyURL(), func(p updater.DownloadProgress) {
			a.mu.Lock()
			a.updateProgress = p
			a.mu.Unlock()
			a.invalidate()
		})
		a.mu.Lock()
		a.updateDownloading = false
		a.updateCancel = nil
		if err != nil {
			if ctx.Err() == context.Canceled {
				a.updateStatus = "已取消下载"
			} else {
				a.updateErr = "下载更新失败: " + err.Error()
				a.updateStatus = ""
			}
		} else {
			a.updateDownloadedPath = path
			if a.updateProgress.Total > 0 {
				a.updateProgress.Downloaded = a.updateProgress.Total
			}
			a.updateProgress.Percent = 100
			a.updateStatus = "下载完成，可立即更新"
		}
		a.mu.Unlock()
		a.invalidate()
	}()
}

func (a *App) cancelUpdateDownload() {
	a.mu.Lock()
	c := a.updateCancel
	a.mu.Unlock()
	if c != nil {
		c()
	}
}

func (a *App) applyDownloadedUpdate() {
	a.mu.Lock()
	if a.updateApplying {
		a.mu.Unlock()
		return
	}
	path := a.updateDownloadedPath
	if path == "" {
		a.mu.Unlock()
		return
	}
	a.updateApplying = true
	a.updateStatus = "正在应用更新..."
	a.mu.Unlock()
	a.invalidate()

	go func() {
		isPortable := config.IsPortableMode()
		a.applyingUpdate.Store(true)
		platformAllowForeground()
		err := updater.ApplyUpdate(path, isPortable, config.ExeDir(), func() {
			a.syncWindowState(true)
			if a.client != nil {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				_ = a.client.Control(ctx, protocol.ControlRequest{Action: "quit"})
				cancel()
			}
		})
		a.applyingUpdate.Store(false)
		a.mu.Lock()
		a.updateApplying = false
		if err != nil {
			a.updateStatus = ""
		} else {
			a.updateStatus = "已调起系统安装器，请按提示完成安装"
		}
		a.mu.Unlock()
		if err != nil {
			a.setError("启动更新失败: " + err.Error())
		}
		a.invalidate()
	}()
}
