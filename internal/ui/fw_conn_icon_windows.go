//go:build windows

package ui

import (
	"image"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	connExtractIcon  = windows.NewLazySystemDLL("shell32.dll").NewProc("ExtractIconExW")
	connIconUser32   = windows.NewLazySystemDLL("user32.dll")
	connDrawIcon     = connIconUser32.NewProc("DrawIconEx")
	connDestroyIcon  = connIconUser32.NewProc("DestroyIcon")
	connIconGDI      = windows.NewLazySystemDLL("gdi32.dll")
	connCreateDC     = connIconGDI.NewProc("CreateCompatibleDC")
	connDeleteDC     = connIconGDI.NewProc("DeleteDC")
	connCreateDIB    = connIconGDI.NewProc("CreateDIBSection")
	connSelectObject = connIconGDI.NewProc("SelectObject")
	connDeleteObject = connIconGDI.NewProc("DeleteObject")
	connFlushGDI     = connIconGDI.NewProc("GdiFlush")
)

// 按 EXE 内的第一个图标组取默认图标，不启动程序，不调用文件关联处理器。
func readConnProgramIcon(path string) *image.RGBA {
	if !connIconLocalPath(path) {
		return nil
	}
	file, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil
	}
	root, err := windows.UTF16PtrFromString(path[:3])
	if err != nil {
		return nil
	}
	switch windows.GetDriveType(root) {
	case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE, windows.DRIVE_RAMDISK:
	default:
		return nil
	}
	var icon uintptr
	count, _, _ := connExtractIcon.Call(uintptr(unsafe.Pointer(file)), 0, uintptr(unsafe.Pointer(&icon)), 0, 1)
	if icon == 0 {
		return nil
	}
	defer connDestroyIcon.Call(icon)
	if count != 1 {
		return nil
	}

	// 内存 DC 和 GDI 批处理属于创建它们的线程。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dc, _, _ := connCreateDC.Call(0)
	if dc == 0 {
		return nil
	}
	defer connDeleteDC.Call(dc)
	const size = 32
	// BITMAPINFOHEADER，负高度指定从上到下的 BGRA 像素顺序。
	header := struct {
		Size                                                  uint32
		Width, Height                                         int32
		Planes, BitCount                                      uint16
		Compression, SizeImage, XPels, YPels, Used, Important uint32
	}{Size: 40, Width: size, Height: -2 * size, Planes: 1, BitCount: 32}
	var bits unsafe.Pointer
	dib, _, _ := connCreateDIB.Call(dc, uintptr(unsafe.Pointer(&header)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if dib == 0 {
		return nil
	}
	defer connDeleteObject.Call(dib)
	if bits == nil {
		return nil
	}
	old, _, _ := connSelectObject.Call(dc, dib)
	if old == 0 || old == ^uintptr(0) {
		return nil
	}
	defer connSelectObject.Call(dc, old)

	// 分别绘制到黑、白背景。两次颜色差给出透明度，同时兼容旧式掩码图标。
	const plane = size * size * 4
	pix := unsafe.Slice((*byte)(bits), plane*2)
	clear(pix[:plane])
	for i := plane; i < len(pix); i++ {
		pix[i] = 255
	}
	for _, y := range []uintptr{0, size} {
		if ok, _, _ := connDrawIcon.Call(dc, 0, y, icon, size, size, 0, 0, 3); ok == 0 {
			return nil
		}
	}
	if ok, _, _ := connFlushGDI.Call(); ok == 0 {
		return nil
	}
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for i := 0; i < plane; i += 4 {
		alpha := 255 - max(0, int(pix[plane+i])-int(pix[i]))
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = pix[i+2], pix[i+1], pix[i], byte(alpha)
	}
	return img
}
