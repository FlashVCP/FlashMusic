//go:build windows

package vcp

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"runtime"
	"syscall"
	"unsafe"
)

const (
	coinitMultithreaded   = 0x0
	clsctxInprocServer    = 0x1
	rpcEChangedMode       = 0x80010106
	wicDecodeMetadataCacheOnDemand = 0x0
)

type comGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	clsidWICImagingFactory = comGUID{0xcacaf262, 0x9370, 0x4615, [8]byte{0xa1, 0x3b, 0x9f, 0x55, 0x39, 0xda, 0x4c, 0x0a}}
	iidIWICImagingFactory  = comGUID{0xec5ec8a9, 0xc395, 0x4314, [8]byte{0x9c, 0x77, 0x54, 0xd7, 0xa9, 0x35, 0xff, 0x70}}
	guidWICPixel32bppRGBA  = comGUID{0xf5c7ad2d, 0x6a8d, 0x43dd, [8]byte{0xa7, 0xa8, 0xa2, 0x99, 0x35, 0x26, 0x1a, 0xe9}}

	modOle32                   = syscall.NewLazyDLL("ole32.dll")
	procCoInitializeEx         = modOle32.NewProc("CoInitializeEx")
	procCoUninitialize         = modOle32.NewProc("CoUninitialize")
	procCoCreateInstance       = modOle32.NewProc("CoCreateInstance")
	modWindowscodecs           = syscall.NewLazyDLL("windowscodecs.dll")
	procWICConvertBitmapSource = modWindowscodecs.NewProc("WICConvertBitmapSource")
)

func comVtblCall(obj uintptr, slot int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(unsafe.Pointer(obj))
	fn := *(*uintptr)(unsafe.Add(unsafe.Pointer(vtbl), uintptr(slot)*unsafe.Sizeof(uintptr(0))))
	callArgs := make([]uintptr, 0, len(args)+1)
	callArgs = append(callArgs, obj)
	callArgs = append(callArgs, args...)
	ret, _, _ := syscall.SyscallN(fn, callArgs...)
	return ret
}

func comRelease(obj uintptr) {
	if obj != 0 {
		_ = comVtblCall(obj, 2)
	}
}

func decodeHEIFToPNG(raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("empty image buffer")
	}
	if err := modOle32.Load(); err != nil {
		return nil, err
	}
	if err := modWindowscodecs.Load(); err != nil {
		return nil, err
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hr, _, _ := procCoInitializeEx.Call(0, coinitMultithreaded)
	if hr == 0 || hr == 1 {
		defer procCoUninitialize.Call()
	} else if uint32(hr) != rpcEChangedMode {
		return nil, fmt.Errorf("CoInitializeEx failed: 0x%08x", uint32(hr))
	}

	var factory uintptr
	hr, _, _ = procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidWICImagingFactory)),
		0,
		clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIWICImagingFactory)),
		uintptr(unsafe.Pointer(&factory)),
	)
	if int32(hr) < 0 || factory == 0 {
		return nil, fmt.Errorf("CoCreateInstance(WICImagingFactory) failed: 0x%08x", uint32(hr))
	}
	defer comRelease(factory)

	// IWICImagingFactory::CreateStream (vtable slot 14)
	var stream uintptr
	hr = comVtblCall(factory, 14, uintptr(unsafe.Pointer(&stream)))
	if int32(hr) < 0 || stream == 0 {
		return nil, fmt.Errorf("WIC CreateStream failed: 0x%08x", uint32(hr))
	}
	defer comRelease(stream)

	// IWICStream::InitializeFromMemory (vtable slot 16)
	hr = comVtblCall(stream, 16, uintptr(unsafe.Pointer(&raw[0])), uintptr(len(raw)))
	if int32(hr) < 0 {
		return nil, fmt.Errorf("WIC InitializeFromMemory failed: 0x%08x", uint32(hr))
	}
	defer runtime.KeepAlive(raw)

	// IWICImagingFactory::CreateDecoderFromStream (vtable slot 4)
	var decoder uintptr
	hr = comVtblCall(factory, 4, stream, 0, wicDecodeMetadataCacheOnDemand, uintptr(unsafe.Pointer(&decoder)))
	if int32(hr) < 0 || decoder == 0 {
		return nil, fmt.Errorf("WIC CreateDecoderFromStream failed: 0x%08x", uint32(hr))
	}
	defer comRelease(decoder)

	// IWICBitmapDecoder::GetFrame (vtable slot 13)
	var frame uintptr
	hr = comVtblCall(decoder, 13, 0, uintptr(unsafe.Pointer(&frame)))
	if int32(hr) < 0 || frame == 0 {
		return nil, fmt.Errorf("WIC GetFrame failed: 0x%08x", uint32(hr))
	}
	defer comRelease(frame)

	var rgbaSource uintptr
	hr, _, _ = procWICConvertBitmapSource.Call(
		uintptr(unsafe.Pointer(&guidWICPixel32bppRGBA)),
		frame,
		uintptr(unsafe.Pointer(&rgbaSource)),
	)
	if int32(hr) < 0 || rgbaSource == 0 {
		return nil, fmt.Errorf("WICConvertBitmapSource failed: 0x%08x", uint32(hr))
	}
	defer comRelease(rgbaSource)

	// IWICBitmapSource::GetSize (vtable slot 3)
	var w, h uint32
	hr = comVtblCall(rgbaSource, 3, uintptr(unsafe.Pointer(&w)), uintptr(unsafe.Pointer(&h)))
	if int32(hr) < 0 || w == 0 || h == 0 || w > 16384 || h > 16384 {
		return nil, fmt.Errorf("WIC GetSize invalid (%dx%d): 0x%08x", w, h, uint32(hr))
	}

	stride := w * 4
	bufSize := stride * h
	pix := make([]byte, bufSize)
	// IWICBitmapSource::CopyPixels (vtable slot 7)
	hr = comVtblCall(rgbaSource, 7, 0, uintptr(stride), uintptr(bufSize), uintptr(unsafe.Pointer(&pix[0])))
	if int32(hr) < 0 {
		return nil, fmt.Errorf("WIC CopyPixels failed: 0x%08x", uint32(hr))
	}

	img := &image.NRGBA{
		Pix:    pix,
		Stride: int(stride),
		Rect:   image.Rect(0, 0, int(w), int(h)),
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
