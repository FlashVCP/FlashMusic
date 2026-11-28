//go:build !windows

package mpv

import (
	"errors"
	"image"
)

type Format int32
type EventID int32
type EndFileReason int32

const (
	FormatNone      Format = 0
	FormatString    Format = 1
	FormatOSDString Format = 2
	FormatFlag      Format = 3
	FormatInt64     Format = 4
	FormatDouble    Format = 5

	EventNone            EventID = 0
	EventShutdown        EventID = 1
	EventEndFile         EventID = 7
	EventFileLoaded      EventID = 8
	EventPlaybackRestart EventID = 21
	EventPropertyChange  EventID = 22

	EndFileEOF   EndFileReason = 0
	EndFileStop  EndFileReason = 2
	EndFileQuit  EndFileReason = 3
	EndFileError EndFileReason = 4
)

type Event struct {
	ID            EventID
	Error         int32
	ReplyUserdata uint64
	EndReason     EndFileReason
	EndError      int32
	PropName      string
	PropFormat    Format
	PropBool      bool
	PropInt64     int64
	PropDouble    float64
	PropString    string
}

type Client struct{}
type RenderContext struct{}
type VideoInputHandler struct {
	OnClick       func()
	OnDoubleClick func()
	OnWheel       func(delta int)
}

func Init() error                                     { return errors.New("libmpv only supported on windows") }
func Available() bool                                 { return false }
func LibraryPath() string                             { return "" }
func ClientAPIVersion() (uint64, error)               { return 0, errors.New("unsupported") }
func New() (*Client, error)                           { return nil, errors.New("unsupported") }
func NewWithWID(uintptr) (*Client, error)             { return nil, errors.New("unsupported") }
func CreateVideoChildWindow(uintptr, VideoInputHandler) (uintptr, error) {
	return 0, errors.New("unsupported")
}
func PlaceVideoChildWindow(uintptr, uintptr, int, int, int, int, bool) {}
func ClientOrigin(uintptr) (int, int, bool)                             { return 0, 0, false }
func DestroyVideoChildWindow(uintptr)                         {}
func WindowScale(uintptr) float32                             { return 1 }
func (c *Client) SetOptionString(string, string) error { return errors.New("unsupported") }
func (c *Client) SetPropertyString(string, string) error { return errors.New("unsupported") }
func (c *Client) SetPropertyFlag(string, bool) error     { return errors.New("unsupported") }
func (c *Client) SetPropertyDouble(string, float64) error { return errors.New("unsupported") }
func (c *Client) SetPropertyInt64(string, int64) error   { return errors.New("unsupported") }
func (c *Client) GetPropertyDouble(string) (float64, error) { return 0, errors.New("unsupported") }
func (c *Client) GetPropertyFlag(string) (bool, error)   { return false, errors.New("unsupported") }
func (c *Client) GetPropertyInt64(string) (int64, error) { return 0, errors.New("unsupported") }
func (c *Client) GetPropertyString(string) (string, error) { return "", errors.New("unsupported") }
func (c *Client) ObserveProperty(string, uint64, Format) error { return errors.New("unsupported") }
func (c *Client) Command(...string) error               { return errors.New("unsupported") }
func (c *Client) CommandAsync(uint64, ...string) error  { return errors.New("unsupported") }
func (c *Client) WaitEvent(float64) Event               { return Event{ID: EventShutdown} }
func (c *Client) Close()                                {}
func (c *Client) CreateSWRenderContext(func()) (*RenderContext, error) {
	return nil, errors.New("unsupported")
}
func (rc *RenderContext) NeedsRender() bool           { return false }
func (rc *RenderContext) RenderSW(*image.RGBA) error  { return errors.New("unsupported") }
func (rc *RenderContext) Close()                      {}
