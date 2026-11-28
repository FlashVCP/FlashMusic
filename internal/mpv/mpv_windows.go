//go:build windows

package mpv

import (
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/windows"
)

type Format int32

const (
	FormatNone      Format = 0
	FormatString    Format = 1
	FormatOSDString Format = 2
	FormatFlag      Format = 3
	FormatInt64     Format = 4
	FormatDouble    Format = 5
)

type EventID int32

const (
	EventNone            EventID = 0
	EventShutdown        EventID = 1
	EventLogMessage      EventID = 2
	EventGetProperty     EventID = 3
	EventSetProperty     EventID = 4
	EventCommandReply    EventID = 5
	EventStartFile       EventID = 6
	EventEndFile         EventID = 7
	EventFileLoaded      EventID = 8
	EventIdle            EventID = 11
	EventTick            EventID = 14
	EventSeek            EventID = 20
	EventPlaybackRestart EventID = 21
	EventPropertyChange  EventID = 22
)

type EndFileReason int32

const (
	EndFileEOF      EndFileReason = 0
	EndFileStop     EndFileReason = 2
	EndFileQuit     EndFileReason = 3
	EndFileError    EndFileReason = 4
	EndFileRedirect EndFileReason = 5
)

const (
	renderParamInvalid   int32 = 0
	renderParamAPIType   int32 = 1
	renderParamSWSize    int32 = 17
	renderParamSWFormat  int32 = 18
	renderParamSWStride  int32 = 19
	renderParamSWPointer int32 = 20

	RenderUpdateFrame uint64 = 1
)

type rawEvent struct {
	EventID       int32
	Error         int32
	ReplyUserdata uint64
	Data          uintptr
}

type rawEventEndFile struct {
	Reason int32
	Error  int32
}

type rawEventProperty struct {
	Name   uintptr
	Format int32
	_      int32
	Data   uintptr
}

type renderParam struct {
	Type int32
	_    int32
	Data uintptr
}

// Event represents a decoded libmpv event.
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

var (
	loadOnce sync.Once
	loadErr  error
	libPath  string

	mpvClientAPIVersion func() uint64
	mpvErrorString      func(int32) uintptr
	mpvFree             func(uintptr)
	mpvCreate           func() uintptr
	mpvInitialize       func(uintptr) int32
	mpvTerminateDestroy func(uintptr)
	mpvSetOptionString  func(uintptr, *byte, *byte) int32
	mpvSetProperty      func(uintptr, *byte, int32, uintptr) int32
	mpvSetPropertyStr   func(uintptr, *byte, *byte) int32
	mpvGetProperty      func(uintptr, *byte, int32, uintptr) int32
	mpvGetPropertyStr   func(uintptr, *byte) uintptr
	mpvObserveProperty  func(uintptr, uint64, *byte, int32) int32
	mpvCommand          func(uintptr, **byte) int32
	mpvCommandAsync     func(uintptr, uint64, **byte) int32
	mpvWaitEvent        func(uintptr, float64) uintptr

	mpvRenderContextCreate            func(*uintptr, uintptr, *renderParam) int32
	mpvRenderContextSetUpdateCallback func(uintptr, uintptr, uintptr)
	mpvRenderContextUpdate            func(uintptr) uint64
	mpvRenderContextRender            func(uintptr, *renderParam) int32
	mpvRenderContextFree              func(uintptr)
)

func candidateDLLPaths() []string {
	var paths []string
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		paths = append(paths,
			filepath.Join(dir, "libmpv-2.dll"),
			filepath.Join(dir, "mpv-2.dll"),
		)
	}
	if wd, err := os.Getwd(); err == nil {
		paths = append(paths,
			filepath.Join(wd, "libmpv-2.dll"),
			filepath.Join(wd, "resources", "windows-amd64", "libmpv-2.dll"),
			filepath.Join(wd, "..", "..", "resources", "windows-amd64", "libmpv-2.dll"),
		)
	}
	paths = append(paths, "libmpv-2.dll", "mpv-2.dll")
	return paths
}

// Init loads libmpv-2.dll once and binds its C API symbols via purego.
func Init() error {
	loadOnce.Do(func() {
		var h windows.Handle
		var lastErr error
		for _, p := range candidateDLLPaths() {
			handle, err := windows.LoadLibrary(p)
			if err == nil {
				h = handle
				libPath = p
				break
			}
			lastErr = err
		}
		if h == 0 {
			loadErr = fmt.Errorf("libmpv-2.dll unavailable: %w", lastErr)
			return
		}
		lib := uintptr(h)
		purego.RegisterLibFunc(&mpvClientAPIVersion, lib, "mpv_client_api_version")
		purego.RegisterLibFunc(&mpvErrorString, lib, "mpv_error_string")
		purego.RegisterLibFunc(&mpvFree, lib, "mpv_free")
		purego.RegisterLibFunc(&mpvCreate, lib, "mpv_create")
		purego.RegisterLibFunc(&mpvInitialize, lib, "mpv_initialize")
		purego.RegisterLibFunc(&mpvTerminateDestroy, lib, "mpv_terminate_destroy")
		purego.RegisterLibFunc(&mpvSetOptionString, lib, "mpv_set_option_string")
		purego.RegisterLibFunc(&mpvSetProperty, lib, "mpv_set_property")
		purego.RegisterLibFunc(&mpvSetPropertyStr, lib, "mpv_set_property_string")
		purego.RegisterLibFunc(&mpvGetProperty, lib, "mpv_get_property")
		purego.RegisterLibFunc(&mpvGetPropertyStr, lib, "mpv_get_property_string")
		purego.RegisterLibFunc(&mpvObserveProperty, lib, "mpv_observe_property")
		purego.RegisterLibFunc(&mpvCommand, lib, "mpv_command")
		purego.RegisterLibFunc(&mpvCommandAsync, lib, "mpv_command_async")
		purego.RegisterLibFunc(&mpvWaitEvent, lib, "mpv_wait_event")

		purego.RegisterLibFunc(&mpvRenderContextCreate, lib, "mpv_render_context_create")
		purego.RegisterLibFunc(&mpvRenderContextSetUpdateCallback, lib, "mpv_render_context_set_update_callback")
		purego.RegisterLibFunc(&mpvRenderContextUpdate, lib, "mpv_render_context_update")
		purego.RegisterLibFunc(&mpvRenderContextRender, lib, "mpv_render_context_render")
		purego.RegisterLibFunc(&mpvRenderContextFree, lib, "mpv_render_context_free")
	})
	return loadErr
}

// Available reports whether libmpv-2.dll loaded cleanly.
func Available() bool {
	return Init() == nil
}

// LibraryPath returns the resolved DLL path after Init.
func LibraryPath() string {
	_ = Init()
	return libPath
}

// ClientAPIVersion returns the loaded libmpv client API version.
func ClientAPIVersion() (uint64, error) {
	if err := Init(); err != nil {
		return 0, err
	}
	return mpvClientAPIVersion(), nil
}

func errFromCode(code int32) error {
	if code >= 0 {
		return nil
	}
	return fmt.Errorf("mpv error %d: %s", code, cStrToGo(mpvErrorString(code)))
}

func cStr(s string) ([]byte, *byte) {
	b := make([]byte, len(s)+1)
	copy(b, s)
	return b, &b[0]
}

func cStrToGo(p uintptr) string {
	if p == 0 {
		return ""
	}
	var buf []byte
	for i := uintptr(0); i < 4096; i++ {
		b := *(*byte)(unsafe.Pointer(p + i))
		if b == 0 {
			break
		}
		buf = append(buf, b)
	}
	return string(buf)
}

// Client wraps a single mpv_handle.
type Client struct {
	mu     sync.Mutex
	handle uintptr
}

// New creates and initializes an offscreen libmpv client tuned for instant drama switching.
func New() (*Client, error) {
	return newClient(0)
}

// NewWithWID creates a hardware-accelerated zero-copy libmpv client embedded directly into a Windows HWND.
func NewWithWID(wid uintptr) (*Client, error) {
	return newClient(wid)
}

func newClient(wid uintptr) (*Client, error) {
	if err := Init(); err != nil {
		return nil, err
	}
	h := mpvCreate()
	if h == 0 {
		return nil, errors.New("mpv_create returned null")
	}
	c := &Client{handle: h}
	defaults := [][2]string{
		{"keep-open", "yes"},
		{"idle", "yes"},
		{"osc", "no"},
		{"osd-level", "0"},
		{"ytdl", "no"},
		{"cache", "yes"},
		{"demuxer-max-bytes", "134217728"},
		{"demuxer-readahead-secs", "120"},
		{"network-timeout", "20"},
		{"hr-seek", "yes"},
		{"tls-verify", "no"},
		{"demuxer-lavf-o", "seg_max_retry=3,strict=experimental,allowed_extensions=ALL,protocol_whitelist=[http,https,tcp,tls,crypto,data,file]"},
		{"user-agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"},
		{"audio-client-name", "FlashMusic"},
	}
	if wid != 0 {
		defaults = append(defaults,
			[2]string{"wid", fmt.Sprintf("%d", wid)},
			[2]string{"vo", "gpu"},
			[2]string{"hwdec", "d3d11va"},
			[2]string{"gpu-context", "d3d11"},
		)
	} else {
		defaults = append(defaults,
			[2]string{"vo", "libmpv"},
			[2]string{"hwdec", "auto-copy"},
			[2]string{"sws-scaler", "lanczos"},
			[2]string{"sws-fast", "no"},
		)
	}
	for _, kv := range defaults {
		if err := c.SetOptionString(kv[0], kv[1]); err != nil {
			mpvTerminateDestroy(h)
			return nil, err
		}
	}
	if code := mpvInitialize(h); code < 0 {
		mpvTerminateDestroy(h)
		return nil, errFromCode(code)
	}
	return c, nil
}

func (c *Client) SetOptionString(name, value string) error {
	nb, np := cStr(name)
	vb, vp := cStr(value)
	code := mpvSetOptionString(c.handle, np, vp)
	runtime.KeepAlive(nb)
	runtime.KeepAlive(vb)
	return errFromCode(code)
}

func (c *Client) SetPropertyString(name, value string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.handle == 0 {
		return errors.New("mpv client closed")
	}
	nb, np := cStr(name)
	vb, vp := cStr(value)
	code := mpvSetPropertyStr(c.handle, np, vp)
	runtime.KeepAlive(nb)
	runtime.KeepAlive(vb)
	return errFromCode(code)
}

func (c *Client) SetPropertyFlag(name string, value bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.handle == 0 {
		return errors.New("mpv client closed")
	}
	var v int32
	if value {
		v = 1
	}
	nb, np := cStr(name)
	code := mpvSetProperty(c.handle, np, int32(FormatFlag), uintptr(unsafe.Pointer(&v)))
	runtime.KeepAlive(nb)
	runtime.KeepAlive(v)
	return errFromCode(code)
}

func (c *Client) SetPropertyDouble(name string, value float64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.handle == 0 {
		return errors.New("mpv client closed")
	}
	nb, np := cStr(name)
	v := value
	code := mpvSetProperty(c.handle, np, int32(FormatDouble), uintptr(unsafe.Pointer(&v)))
	runtime.KeepAlive(nb)
	runtime.KeepAlive(v)
	return errFromCode(code)
}

func (c *Client) SetPropertyInt64(name string, value int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.handle == 0 {
		return errors.New("mpv client closed")
	}
	nb, np := cStr(name)
	v := value
	code := mpvSetProperty(c.handle, np, int32(FormatInt64), uintptr(unsafe.Pointer(&v)))
	runtime.KeepAlive(nb)
	runtime.KeepAlive(v)
	return errFromCode(code)
}

func (c *Client) GetPropertyDouble(name string) (float64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.handle == 0 {
		return 0, errors.New("mpv client closed")
	}
	var v float64
	nb, np := cStr(name)
	code := mpvGetProperty(c.handle, np, int32(FormatDouble), uintptr(unsafe.Pointer(&v)))
	runtime.KeepAlive(nb)
	return v, errFromCode(code)
}

func (c *Client) GetPropertyFlag(name string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.handle == 0 {
		return false, errors.New("mpv client closed")
	}
	var v int32
	nb, np := cStr(name)
	code := mpvGetProperty(c.handle, np, int32(FormatFlag), uintptr(unsafe.Pointer(&v)))
	runtime.KeepAlive(nb)
	return v != 0, errFromCode(code)
}

func (c *Client) GetPropertyInt64(name string) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.handle == 0 {
		return 0, errors.New("mpv client closed")
	}
	var v int64
	nb, np := cStr(name)
	code := mpvGetProperty(c.handle, np, int32(FormatInt64), uintptr(unsafe.Pointer(&v)))
	runtime.KeepAlive(nb)
	return v, errFromCode(code)
}

func (c *Client) GetPropertyString(name string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.handle == 0 {
		return "", errors.New("mpv client closed")
	}
	nb, np := cStr(name)
	p := mpvGetPropertyStr(c.handle, np)
	runtime.KeepAlive(nb)
	if p == 0 {
		return "", errors.New("mpv property unavailable")
	}
	s := cStrToGo(p)
	mpvFree(p)
	return s, nil
}

func (c *Client) ObserveProperty(name string, userdata uint64, format Format) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.handle == 0 {
		return errors.New("mpv client closed")
	}
	nb, np := cStr(name)
	code := mpvObserveProperty(c.handle, userdata, np, int32(format))
	runtime.KeepAlive(nb)
	return errFromCode(code)
}

func (c *Client) Command(args ...string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.handle == 0 {
		return errors.New("mpv client closed")
	}
	bufs := make([][]byte, len(args))
	ptrs := make([]*byte, len(args)+1)
	for i, a := range args {
		bufs[i], ptrs[i] = cStr(a)
	}
	code := mpvCommand(c.handle, &ptrs[0])
	runtime.KeepAlive(bufs)
	runtime.KeepAlive(ptrs)
	return errFromCode(code)
}

func (c *Client) CommandAsync(userdata uint64, args ...string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.handle == 0 {
		return errors.New("mpv client closed")
	}
	bufs := make([][]byte, len(args))
	ptrs := make([]*byte, len(args)+1)
	for i, a := range args {
		bufs[i], ptrs[i] = cStr(a)
	}
	code := mpvCommandAsync(c.handle, userdata, &ptrs[0])
	runtime.KeepAlive(bufs)
	runtime.KeepAlive(ptrs)
	return errFromCode(code)
}

// WaitEvent blocks up to timeoutSec for the next mpv event.
func (c *Client) WaitEvent(timeoutSec float64) Event {
	c.mu.Lock()
	h := c.handle
	c.mu.Unlock()
	if h == 0 {
		return Event{ID: EventShutdown}
	}
	ptr := mpvWaitEvent(h, timeoutSec)
	if ptr == 0 {
		return Event{ID: EventNone}
	}
	raw := (*rawEvent)(unsafe.Pointer(ptr))
	ev := Event{
		ID:            EventID(raw.EventID),
		Error:         raw.Error,
		ReplyUserdata: raw.ReplyUserdata,
	}
	switch ev.ID {
	case EventEndFile:
		if raw.Data != 0 {
			ef := (*rawEventEndFile)(unsafe.Pointer(raw.Data))
			ev.EndReason = EndFileReason(ef.Reason)
			ev.EndError = ef.Error
		}
	case EventPropertyChange:
		if raw.Data != 0 {
			ep := (*rawEventProperty)(unsafe.Pointer(raw.Data))
			ev.PropName = cStrToGo(ep.Name)
			ev.PropFormat = Format(ep.Format)
			if ep.Data != 0 {
				switch ev.PropFormat {
				case FormatFlag:
					ev.PropBool = *(*int32)(unsafe.Pointer(ep.Data)) != 0
				case FormatInt64:
					ev.PropInt64 = *(*int64)(unsafe.Pointer(ep.Data))
				case FormatDouble:
					ev.PropDouble = *(*float64)(unsafe.Pointer(ep.Data))
				case FormatString, FormatOSDString:
					strPtr := *(*uintptr)(unsafe.Pointer(ep.Data))
					ev.PropString = cStrToGo(strPtr)
				}
			}
		}
	}
	return ev
}

// Close destroys the mpv client.
func (c *Client) Close() {
	c.mu.Lock()
	h := c.handle
	c.handle = 0
	c.mu.Unlock()
	if h != 0 {
		mpvTerminateDestroy(h)
	}
}

// RenderContext renders decoded frames into an *image.RGBA buffer.
type RenderContext struct {
	mu      sync.Mutex
	ctx     uintptr
	cbPtr   uintptr
	onFrame func()
}

// CreateSWRenderContext creates a software render context targeting RGBA buffers.
func (c *Client) CreateSWRenderContext(onFrame func()) (*RenderContext, error) {
	c.mu.Lock()
	h := c.handle
	c.mu.Unlock()
	if h == 0 {
		return nil, errors.New("mpv client closed")
	}
	swBytes, swPtr := cStr("sw")
	params := []renderParam{
		{Type: renderParamAPIType, Data: uintptr(unsafe.Pointer(swPtr))},
		{Type: renderParamInvalid, Data: 0},
	}
	var rcHandle uintptr
	code := mpvRenderContextCreate(&rcHandle, h, &params[0])
	runtime.KeepAlive(swBytes)
	runtime.KeepAlive(params)
	if err := errFromCode(code); err != nil {
		return nil, err
	}
	rc := &RenderContext{ctx: rcHandle, onFrame: onFrame}
	if onFrame != nil {
		rc.cbPtr = purego.NewCallback(func(_ uintptr) uintptr {
			rc.onFrame()
			return 0
		})
		mpvRenderContextSetUpdateCallback(rcHandle, rc.cbPtr, 0)
	}
	return rc, nil
}

// NeedsRender checks whether libmpv has a new frame ready.
func (rc *RenderContext) NeedsRender() bool {
	rc.mu.Lock()
	ctx := rc.ctx
	rc.mu.Unlock()
	if ctx == 0 {
		return false
	}
	return mpvRenderContextUpdate(ctx)&RenderUpdateFrame != 0
}

// RenderSW renders the current frame into img (whose Pix must be 4*W*H RGBA).
func (rc *RenderContext) RenderSW(img *image.RGBA) error {
	if img == nil || img.Bounds().Empty() {
		return errors.New("empty target image")
	}
	rc.mu.Lock()
	ctx := rc.ctx
	rc.mu.Unlock()
	if ctx == 0 {
		return errors.New("render context closed")
	}
	w := int32(img.Bounds().Dx())
	h := int32(img.Bounds().Dy())
	size := [2]int32{w, h}
	stride := uintptr(img.Stride)
	fmtBytes, fmtPtr := cStr("rgba")
	params := []renderParam{
		{Type: renderParamSWSize, Data: uintptr(unsafe.Pointer(&size[0]))},
		{Type: renderParamSWFormat, Data: uintptr(unsafe.Pointer(fmtPtr))},
		{Type: renderParamSWStride, Data: uintptr(unsafe.Pointer(&stride))},
		{Type: renderParamSWPointer, Data: uintptr(unsafe.Pointer(&img.Pix[0]))},
		{Type: renderParamInvalid, Data: 0},
	}
	code := mpvRenderContextRender(ctx, &params[0])
	runtime.KeepAlive(size)
	runtime.KeepAlive(stride)
	runtime.KeepAlive(fmtBytes)
	runtime.KeepAlive(params)
	runtime.KeepAlive(img.Pix)
	return errFromCode(code)
}

// Close frees the render context.
func (rc *RenderContext) Close() {
	rc.mu.Lock()
	ctx := rc.ctx
	rc.ctx = 0
	rc.mu.Unlock()
	if ctx != 0 {
		mpvRenderContextSetUpdateCallback(ctx, 0, 0)
		mpvRenderContextFree(ctx)
	}
}
