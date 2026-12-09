package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Значки программ для списков «Программы через VPN» и маршрутов: берутся из exe
// запущенного процесса (тот же значок, что в проводнике) и отдаются окну как data:image/png.

var (
	shell32            = windows.NewLazySystemDLL("shell32.dll")
	user32             = windows.NewLazySystemDLL("user32.dll")
	gdi32              = windows.NewLazySystemDLL("gdi32.dll")
	procSHGetFileInfoW = shell32.NewProc("SHGetFileInfoW")
	procGetIconInfo    = user32.NewProc("GetIconInfo")
	procDestroyIcon    = user32.NewProc("DestroyIcon")
	procGetDC          = user32.NewProc("GetDC")
	procReleaseDC      = user32.NewProc("ReleaseDC")
	procGetDIBits      = gdi32.NewProc("GetDIBits")
	procDeleteObject   = gdi32.NewProc("DeleteObject")
	procGetObjectW     = gdi32.NewProc("GetObjectW")
)

type shFileInfo struct {
	hIcon         windows.Handle
	iIcon         int32
	dwAttributes  uint32
	szDisplayName [260]uint16
	szTypeName    [80]uint16
}

type iconInfo struct {
	fIcon    int32
	xHotspot uint32
	yHotspot uint32
	hbmMask  windows.Handle
	hbmColor windows.Handle
}

type bitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

const (
	shgfiIcon      = 0x100
	shgfiLargeIcon = 0x0
)

type bitmap struct {
	bmType       int32
	bmWidth      int32
	bmHeight     int32
	bmWidthBytes int32
	bmPlanes     uint16
	bmBitsPixel  uint16
	bmBits       uintptr
}

// Кэш на время работы окна: ключ — имя exe в нижнем регистре, "" — значка нет.
var (
	iconMu    sync.Mutex
	iconCache = map[string]string{}
)

// appIcons — значки запущенных программ из names (имена exe, как в processes()).
// Программы, которые сейчас не запущены или без значка, в ответ не попадают.
func appIcons(names []string) map[string]string {
	out := map[string]string{}
	want := map[string]bool{}
	iconMu.Lock()
	for _, n := range names {
		k := strings.ToLower(n)
		if v, ok := iconCache[k]; ok {
			if v != "" {
				out[k] = v
			}
		} else {
			want[k] = true
		}
	}
	iconMu.Unlock()
	if len(want) == 0 {
		return out
	}
	paths := processPaths(want)
	iconMu.Lock()
	defer iconMu.Unlock()
	for k, path := range paths {
		v := iconPNG(path)
		iconCache[k] = v
		if v != "" {
			out[k] = v
		}
	}
	return out
}

// processPaths — полный путь exe для каждого запущенного процесса с именем из want.
func processPaths(want map[string]bool) map[string]string {
	out := map[string]string{}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return out
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		k := strings.ToLower(windows.UTF16ToString(e.ExeFile[:]))
		if !want[k] || out[k] != "" {
			continue
		}
		if p := processPath(e.ProcessID); p != "" {
			out[k] = p
		}
	}
	return out
}

// iconPNG — значок файла (большой, 32×32 при 100 % масштаба) как data:image/png;base64, "" если не вышло.
func iconPNG(path string) string {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	var fi shFileInfo
	r, _, _ := procSHGetFileInfoW.Call(uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&fi)), unsafe.Sizeof(fi), shgfiIcon|shgfiLargeIcon)
	if r == 0 || fi.hIcon == 0 {
		return ""
	}
	defer procDestroyIcon.Call(uintptr(fi.hIcon))
	img := iconImage(fi.hIcon)
	if img == nil {
		return ""
	}
	var buf bytes.Buffer
	if png.Encode(&buf, img) != nil {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func iconImage(h windows.Handle) *image.NRGBA {
	var ii iconInfo
	if r, _, _ := procGetIconInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&ii))); r == 0 {
		return nil
	}
	defer procDeleteObject.Call(uintptr(ii.hbmMask))
	if ii.hbmColor == 0 {
		return nil // одноцветный значок — оставляем букву
	}
	defer procDeleteObject.Call(uintptr(ii.hbmColor))
	var bm bitmap
	if r, _, _ := procGetObjectW.Call(uintptr(ii.hbmColor), unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm))); r == 0 || bm.bmWidth <= 0 || bm.bmWidth > 256 || bm.bmHeight != bm.bmWidth {
		return nil
	}
	w := int(bm.bmWidth)
	px := dibits(ii.hbmColor, w)
	if px == nil {
		return nil
	}
	hasAlpha := false
	for i := 3; i < len(px); i += 4 {
		if px[i] != 0 {
			hasAlpha = true
			break
		}
	}
	var mask []byte
	if !hasAlpha {
		mask = dibits(ii.hbmMask, w)
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, w))
	for i := 0; i < w*w; i++ {
		b, g, r, a := px[i*4], px[i*4+1], px[i*4+2], px[i*4+3]
		if !hasAlpha {
			a = 255
			if mask != nil && mask[i*4] != 0 { // в маске белое — прозрачно
				a = 0
			}
		}
		img.SetNRGBA(i%w, i/w, nrgba(r, g, b, a))
	}
	return img
}

// dibits — пиксели квадратной картинки w×w сверху вниз, по 4 байта BGRA.
func dibits(bm windows.Handle, w int) []byte {
	dc, _, _ := procGetDC.Call(0)
	if dc == 0 {
		return nil
	}
	defer procReleaseDC.Call(0, dc)
	bi := bitmapInfoHeader{biWidth: int32(w), biHeight: -int32(w), biPlanes: 1, biBitCount: 32}
	bi.biSize = uint32(unsafe.Sizeof(bi))
	// BITMAPINFO = заголовок + палитра; для 32 бит палитра не нужна, но место под неё оставим
	var info struct {
		h   bitmapInfoHeader
		pal [256]uint32
	}
	info.h = bi
	px := make([]byte, w*w*4)
	if r, _, _ := procGetDIBits.Call(dc, uintptr(bm), 0, uintptr(w), uintptr(unsafe.Pointer(&px[0])), uintptr(unsafe.Pointer(&info)), 0); r == 0 {
		return nil
	}
	return px
}

// Альфа в значках Windows прямая (не умноженная на цвет), как в .ico
func nrgba(r, g, b, a byte) color.NRGBA { return color.NRGBA{R: r, G: g, B: b, A: a} }
