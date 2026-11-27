//go:build !windows

package smtc

type Callbacks struct {
	OnPlay  func()
	OnPause func()
	OnNext  func()
	OnPrev  func()
}

type Controller struct{}

func New(cb Callbacks) *Controller {
	return &Controller{}
}

func (c *Controller) UpdateTrack(id int64, title, artist, album, picURL string) {}

func (c *Controller) UpdatePlayback(playing bool, posMs, durMs int64) {}

func (c *Controller) Close() {}
