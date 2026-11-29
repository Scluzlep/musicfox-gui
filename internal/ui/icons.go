package ui

import (
	"image"
	"image/color"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"golang.org/x/exp/shiny/materialdesign/icons"
)

type Icons struct {
	Search         *widget.Icon
	ChevronLeft    *widget.Icon
	ChevronRight   *widget.Icon
	Play           *widget.Icon
	Pause          *widget.Icon
	Prev           *widget.Icon
	Next           *widget.Icon
	Shuffle        *widget.Icon
	Repeat         *widget.Icon
	RepeatOne      *widget.Icon
	VolumeUp       *widget.Icon
	QueueMusic     *widget.Icon
	Favorite       *widget.Icon
	FavoriteBorder *widget.Icon
	Settings       *widget.Icon
	Lock           *widget.Icon
	LockOpen       *widget.Icon
	CloudQueue     *widget.Icon
	Add            *widget.Icon
	Clear          *widget.Icon
	ExpandLess     *widget.Icon
	ExpandMore     *widget.Icon
	ExitToApp      *widget.Icon
	Refresh        *widget.Icon
	Audiotrack     *widget.Icon
	Fullscreen     *widget.Icon
	FullscreenExit *widget.Icon
	VolumeOff      *widget.Icon
	VolumeDown     *widget.Icon
	Schedule       *widget.Icon
}

func mustNewIcon(data []byte) *widget.Icon {
	ic, err := widget.NewIcon(data)
	if err != nil {
		panic(err)
	}
	return ic
}

func NewIcons() *Icons {
	return &Icons{
		Search:         mustNewIcon(icons.ActionSearch),
		ChevronLeft:    mustNewIcon(icons.NavigationChevronLeft),
		ChevronRight:   mustNewIcon(icons.NavigationChevronRight),
		Play:           mustNewIcon(icons.AVPlayArrow),
		Pause:          mustNewIcon(icons.AVPause),
		Prev:           mustNewIcon(icons.AVSkipPrevious),
		Next:           mustNewIcon(icons.AVSkipNext),
		Shuffle:        mustNewIcon(icons.AVShuffle),
		Repeat:         mustNewIcon(icons.AVRepeat),
		RepeatOne:      mustNewIcon(icons.AVRepeatOne),
		VolumeUp:       mustNewIcon(icons.AVVolumeUp),
		QueueMusic:     mustNewIcon(icons.AVQueueMusic),
		Favorite:       mustNewIcon(icons.ActionFavorite),
		FavoriteBorder: mustNewIcon(icons.ActionFavoriteBorder),
		Settings:       mustNewIcon(icons.ActionSettings),
		Lock:           mustNewIcon(icons.ActionLock),
		LockOpen:       mustNewIcon(icons.ActionLockOpen),
		CloudQueue:     mustNewIcon(icons.FileCloudQueue),
		Add:            mustNewIcon(icons.ContentAdd),
		Clear:          mustNewIcon(icons.ContentClear),
		ExpandLess:     mustNewIcon(icons.NavigationExpandLess),
		ExpandMore:     mustNewIcon(icons.NavigationExpandMore),
		ExitToApp:      mustNewIcon(icons.ActionExitToApp),
		Refresh:        mustNewIcon(icons.NavigationRefresh),
		Audiotrack:     mustNewIcon(icons.ImageAudiotrack),
		Fullscreen:     mustNewIcon(icons.NavigationFullscreen),
		FullscreenExit: mustNewIcon(icons.NavigationFullscreenExit),
		VolumeOff:      mustNewIcon(icons.AVVolumeOff),
		VolumeDown:     mustNewIcon(icons.AVVolumeDown),
		Schedule:       mustNewIcon(icons.ActionSchedule),
	}
}

func drawIcon(gtx layout.Context, ic *widget.Icon, dp unit.Dp, col color.NRGBA) layout.Dimensions {
	if ic == nil {
		px := gtx.Dp(dp)
		return layout.Dimensions{Size: image.Pt(px, px)}
	}
	px := gtx.Dp(dp)
	if px < 1 {
		px = 1
	}
	gtx.Constraints = layout.Exact(image.Pt(px, px))
	return ic.Layout(gtx, col)
}
