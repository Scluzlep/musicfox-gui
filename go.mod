module github.com/Scluzlep/musicfox-gui

go 1.27.4

require (
	gioui.org v0.10.3
	github.com/buger/jsonparser v1.1.1
	github.com/go-musicfox/netease-music v1.7.0
	github.com/go-ole/go-ole v1.3.0
	github.com/go-text/typesetting v0.3.5
	github.com/godbus/dbus/v5 v5.2.2
	github.com/gopxl/beep/v2 v2.1.1
	github.com/saltosystems/winrt-go v0.1.4
	github.com/skip2/go-qrcode v0.0.0-20200617195104-da1b6568686e
	github.com/tc-hib/winres v0.3.1
	github.com/tphakala/go-aac v0.7.2
	github.com/tphakala/go-m4a v0.9.0
	golang.org/x/exp/shiny v0.0.0-20250408133849-7e4ce0ab07d0
	golang.org/x/image v0.26.0
	golang.org/x/sys v0.50.0
	golang.org/x/text v0.32.0
)

require (
	gioui.org/shader v1.0.9 // indirect
	github.com/cnsilvan/UnblockNeteaseMusic v0.0.0-20230310083816-92b59c95a366 // indirect
	github.com/ebitengine/oto/v3 v3.3.2 // indirect
	github.com/ebitengine/purego v0.8.0 // indirect
	github.com/forgoer/openssl v1.6.0 // indirect
	github.com/go-musicfox/requests v0.2.3 // indirect
	github.com/hajimehoshi/go-mp3 v0.3.4 // indirect
	github.com/icza/bitio v1.1.0 // indirect
	github.com/jfreymuth/oggvorbis v1.0.5 // indirect
	github.com/jfreymuth/vorbis v1.0.2 // indirect
	github.com/klauspost/compress v1.17.11 // indirect
	github.com/mewkiz/flac v1.0.12 // indirect
	github.com/mewkiz/pkg v0.0.0-20230226050401-4010bf0fec14 // indirect
	github.com/mitchellh/mapstructure v1.5.0 // indirect
	github.com/nfnt/resize v0.0.0-20180221191011-83c6a9932646 // indirect
	github.com/pkg/errors v0.9.1 // indirect
	github.com/tidwall/gjson v1.17.1 // indirect
	github.com/tidwall/match v1.1.1 // indirect
	github.com/tidwall/pretty v1.2.1 // indirect
	github.com/tphakala/simd v1.16.0 // indirect
	golang.org/x/crypto v0.46.0 // indirect
	golang.org/x/net v0.48.0 // indirect
)

replace (
	gioui.org => ./third_party/gioui
	github.com/cnsilvan/UnblockNeteaseMusic => github.com/go-musicfox/UnblockNeteaseMusic v0.1.7
	github.com/saltosystems/winrt-go => github.com/go-musicfox/winrt-go v0.1.4
)
