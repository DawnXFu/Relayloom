//go:build ignore

package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"
)

func main() {
	versionFlag := flag.String("version", "0.1.0.0", "4-part Windows file/product version (major.minor.patch.build)")
	installerAssetsFlag := flag.Bool("installer-assets", false, "also generate Windows installer icons and wizard BMPs under packaging/windows/assets")
	flag.Parse()

	src := loadMasterIcon(filepath.Join("assets", "icon.png"))

	sizes := []int{16, 24, 32, 48, 64, 256}
	var iconBlobs [][]byte
	for _, size := range sizes {
		img := downsampleNRGBA(src, size)
		if size == 256 {
			iconBlobs = append(iconBlobs, encodePNG(img))
		} else {
			iconBlobs = append(iconBlobs, encodeDIBIcon(img))
		}
	}
	groupBlob := encodeGroupIcon(sizes, iconBlobs)
	versionBlob := encodeVersionInfo(*versionFlag)
	manifestBlob := encodeManifest(*versionFlag)
	syso := buildRsrcSyso(iconBlobs, groupBlob, versionBlob, manifestBlob)
	out := filepath.Join("cmd", "relayloom", "rsrc_windows_amd64.syso")
	if err := os.WriteFile(out, syso, 0644); err != nil {
		panic(err)
	}

	trayMaster := trimAndPadSquare(src, 0.03)
	trayPNG := encodePNG(downsampleNRGBA(trayMaster, 32))
	if err := os.WriteFile(filepath.Join("cmd", "relayloom", "tray_icon.png"), trayPNG, 0644); err != nil {
		panic(err)
	}

	feAssetsDir := filepath.Join("frontend", "src", "assets")
	if err := os.MkdirAll(feAssetsDir, 0755); err != nil {
		panic(err)
	}
	logoPNG := encodePNG(downsampleNRGBA(src, 128))
	if err := os.WriteFile(filepath.Join(feAssetsDir, "logo.png"), logoPNG, 0644); err != nil {
		panic(err)
	}

	if *installerAssetsFlag {
		writeInstallerAssets(src, sizes, iconBlobs)
	}
}

func writeInstallerAssets(src *image.NRGBA, sizes []int, iconBlobs [][]byte) {
	dir := filepath.Join("packaging", "windows", "assets")
	if err := os.MkdirAll(dir, 0755); err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "relayloom.ico"), encodeICO(sizes, iconBlobs), 0644); err != nil {
		panic(err)
	}
	small := downsampleNRGBA(trimAndPadSquare(src, 0.08), 150)
	if err := os.WriteFile(filepath.Join(dir, "wizard-small.bmp"), encodeBMP32Premultiplied(small), 0644); err != nil {
		panic(err)
	}
	bannerLight := buildWizardBanner(src, 328, 628, lightBannerPalette)
	if err := os.WriteFile(filepath.Join(dir, "wizard-banner.bmp"), encodeBMP32Premultiplied(bannerLight), 0644); err != nil {
		panic(err)
	}
	bannerDark := buildWizardBanner(src, 328, 628, darkBannerPalette)
	if err := os.WriteFile(filepath.Join(dir, "wizard-banner-dark.bmp"), encodeBMP32Premultiplied(bannerDark), 0644); err != nil {
		panic(err)
	}
}

func encodeICO(sizes []int, blobs [][]byte) []byte {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(sizes)))
	offset := uint32(6 + len(sizes)*16)
	for i, size := range sizes {
		dim := uint8(size)
		if size >= 256 {
			dim = 0
		}
		buf.WriteByte(dim)
		buf.WriteByte(dim)
		buf.WriteByte(0)
		buf.WriteByte(0)
		_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
		_ = binary.Write(&buf, binary.LittleEndian, uint16(32))
		_ = binary.Write(&buf, binary.LittleEndian, uint32(len(blobs[i])))
		_ = binary.Write(&buf, binary.LittleEndian, offset)
		offset += uint32(len(blobs[i]))
	}
	for _, blob := range blobs {
		buf.Write(blob)
	}
	return buf.Bytes()
}

// encodeBMP32Premultiplied writes a 32-bit bottom-up BGRA BMP with premultiplied
// RGB channels so Inno Setup's WizardImageAlphaFormat=premultiplied blends
// transparent logos cleanly on both light and dark themes.
func encodeBMP32Premultiplied(img *image.NRGBA) []byte {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	pixelBytes := w * h * 4
	const fileHeaderSize = 14
	const infoHeaderSize = 40
	var buf bytes.Buffer
	buf.WriteString("BM")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(fileHeaderSize+infoHeaderSize+pixelBytes))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(fileHeaderSize+infoHeaderSize))

	_ = binary.Write(&buf, binary.LittleEndian, uint32(infoHeaderSize))
	_ = binary.Write(&buf, binary.LittleEndian, int32(w))
	_ = binary.Write(&buf, binary.LittleEndian, int32(h))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(32))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0)) // BI_RGB
	_ = binary.Write(&buf, binary.LittleEndian, uint32(pixelBytes))
	_ = binary.Write(&buf, binary.LittleEndian, int32(0))
	_ = binary.Write(&buf, binary.LittleEndian, int32(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))

	for y := h - 1; y >= 0; y-- {
		for x := 0; x < w; x++ {
			c := img.NRGBAAt(x, y)
			r := uint8((uint16(c.R)*uint16(c.A) + 127) / 255)
			g := uint8((uint16(c.G)*uint16(c.A) + 127) / 255)
			b := uint8((uint16(c.B)*uint16(c.A) + 127) / 255)
			buf.WriteByte(b)
			buf.WriteByte(g)
			buf.WriteByte(r)
			buf.WriteByte(c.A)
		}
	}
	return buf.Bytes()
}

type bannerPalette struct {
	top, bottom, accent, rightEdge, cardFill, cardBorder color.NRGBA
}

var (
	lightBannerPalette = bannerPalette{
		top:        color.NRGBA{R: 0xF4, G: 0xF7, B: 0xFB, A: 255},
		bottom:     color.NRGBA{R: 0xEA, G: 0xF0, B: 0xFC, A: 255},
		accent:     color.NRGBA{R: 0x12, G: 0x3C, B: 0xA3, A: 255},
		rightEdge:  color.NRGBA{R: 0xE2, G: 0xEA, B: 0xF2, A: 255},
		cardFill:   color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 255},
		cardBorder: color.NRGBA{R: 0xCF, G: 0xD9, B: 0xE5, A: 255},
	}
	darkBannerPalette = bannerPalette{
		top:        color.NRGBA{R: 0x11, G: 0x18, B: 0x24, A: 255},
		bottom:     color.NRGBA{R: 0x1D, G: 0x2A, B: 0x3D, A: 255},
		accent:     color.NRGBA{R: 0x8E, G: 0xAE, B: 0xFF, A: 255},
		rightEdge:  color.NRGBA{R: 0x2B, G: 0x3A, B: 0x50, A: 255},
		cardFill:   color.NRGBA{R: 0x18, G: 0x23, B: 0x33, A: 255},
		cardBorder: color.NRGBA{R: 0x3B, G: 0x4D, B: 0x66, A: 255},
	}
)

// buildWizardBanner renders a Clear Blue Workbench side banner matching
// tokens.ts (#F4F7FB/#111824 surfaces, #123CA3/#8EAEFF brand accents) with the
// Relayloom emblem centered inside a crisp card tile.
func buildWizardBanner(src *image.NRGBA, w, h int, p bannerPalette) *image.NRGBA {
	canvas := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		t := float64(y) / float64(h-1)
		bg := color.NRGBA{
			R: clampByte(float64(p.top.R)*(1-t) + float64(p.bottom.R)*t),
			G: clampByte(float64(p.top.G)*(1-t) + float64(p.bottom.G)*t),
			B: clampByte(float64(p.top.B)*(1-t) + float64(p.bottom.B)*t),
			A: 255,
		}
		if y < 8 {
			bg = p.accent
		}
		for x := 0; x < w; x++ {
			px := bg
			if x == w-1 && y >= 8 {
				px = p.rightEdge
			}
			canvas.SetNRGBA(x, y, px)
		}
	}

	// Centered rounded card tile holding the Relayloom mark.
	cardSize := 196
	cardRadius := 28.0
	cardX0 := (w - cardSize) / 2
	cardY0 := (h-cardSize)/2 - 24
	for y := cardY0 - 4; y < cardY0+cardSize+4; y++ {
		for x := cardX0 - 4; x < cardX0+cardSize+4; x++ {
			d := roundedBoxSDF(float64(x-cardX0)+0.5-float64(cardSize)/2, float64(y-cardY0)+0.5-float64(cardSize)/2, float64(cardSize)/2, cardRadius)
			if d <= 0.5 {
				bg := canvas.NRGBAAt(x, y)
				fg := p.cardFill
				if d > -1.2 {
					fg = p.cardBorder
				}
				cov := math.Max(0, math.Min(1, 0.5-d))
				canvas.SetNRGBA(x, y, blendPixel(bg, fg, cov))
			}
		}
	}

	markSize := 148
	mark := downsampleNRGBA(trimAndPadSquare(src, 0.04), markSize)
	mx0 := (w - markSize) / 2
	my0 := cardY0 + (cardSize-markSize)/2
	for y := 0; y < markSize; y++ {
		for x := 0; x < markSize; x++ {
			fg := mark.NRGBAAt(x, y)
			if fg.A == 0 {
				continue
			}
			bg := canvas.NRGBAAt(mx0+x, my0+y)
			canvas.SetNRGBA(mx0+x, my0+y, blendPixel(bg, fg, float64(fg.A)/255.0))
		}
	}
	return canvas
}

func roundedBoxSDF(px, py, half, radius float64) float64 {
	qx := math.Abs(px) - (half - radius)
	qy := math.Abs(py) - (half - radius)
	ox := math.Max(qx, 0)
	oy := math.Max(qy, 0)
	return math.Hypot(ox, oy) + math.Min(math.Max(qx, qy), 0) - radius
}

func blendPixel(bg, fg color.NRGBA, alpha float64) color.NRGBA {
	inv := 1.0 - alpha
	return color.NRGBA{
		R: clampByte(float64(bg.R)*inv + float64(fg.R)*alpha),
		G: clampByte(float64(bg.G)*inv + float64(fg.G)*alpha),
		B: clampByte(float64(bg.B)*inv + float64(fg.B)*alpha),
		A: 255,
	}
}

func loadMasterIcon(path string) *image.NRGBA {
	f, err := os.Open(path)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	decoded, err := png.Decode(f)
	if err != nil {
		panic(err)
	}
	b := decoded.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			out.Set(x, y, color.NRGBAModel.Convert(decoded.At(b.Min.X+x, b.Min.Y+y)))
		}
	}
	return out
}

func encodePNG(img image.Image) []byte {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// trimAndPadSquare crops transparent outer padding from the master icon so
// small 16px/32px Windows system tray slots render the mark at full visual
// weight alongside native tray icons.
func trimAndPadSquare(src *image.NRGBA, marginFraction float64) *image.NRGBA {
	b := src.Bounds()
	minX, minY := b.Max.X, b.Max.Y
	maxX, maxY := b.Min.X, b.Min.Y
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if src.NRGBAAt(x, y).A >= 8 {
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x > maxX {
					maxX = x
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if minX > maxX || minY > maxY {
		return src
	}
	w, h := maxX-minX+1, maxY-minY+1
	span := w
	if h > span {
		span = h
	}
	side := int(math.Round(float64(span) / (1 - 2*marginFraction)))
	if side < span {
		side = span
	}
	dst := image.NewNRGBA(image.Rect(0, 0, side, side))
	offX := (side - w) / 2
	offY := (side - h) / 2
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dst.SetNRGBA(offX+x, offY+y, src.NRGBAAt(minX+x, minY+y))
		}
	}
	return dst
}

// downsampleNRGBA performs exact area-averaging over premultiplied alpha so
// transparent edges stay crisp on both light and dark Windows taskbars.
func downsampleNRGBA(src *image.NRGBA, size int) *image.NRGBA {
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	scaleX := float64(sw) / float64(size)
	scaleY := float64(sh) / float64(size)

	for dy := 0; dy < size; dy++ {
		sy0 := float64(dy) * scaleY
		sy1 := float64(dy+1) * scaleY
		iy0 := int(math.Floor(sy0))
		iy1 := int(math.Ceil(sy1))
		if iy1 > sh {
			iy1 = sh
		}
		for dx := 0; dx < size; dx++ {
			sx0 := float64(dx) * scaleX
			sx1 := float64(dx+1) * scaleX
			ix0 := int(math.Floor(sx0))
			ix1 := int(math.Ceil(sx1))
			if ix1 > sw {
				ix1 = sw
			}

			var sumR, sumG, sumB, sumA, sumW float64
			for sy := iy0; sy < iy1; sy++ {
				wy := math.Min(float64(sy+1), sy1) - math.Max(float64(sy), sy0)
				if wy <= 0 {
					continue
				}
				for sx := ix0; sx < ix1; sx++ {
					wx := math.Min(float64(sx+1), sx1) - math.Max(float64(sx), sx0)
					if wx <= 0 {
						continue
					}
					w := wx * wy
					c := src.NRGBAAt(sx, sy)
					a := float64(c.A) / 255.0
					sumR += float64(c.R) * a * w
					sumG += float64(c.G) * a * w
					sumB += float64(c.B) * a * w
					sumA += a * w
					sumW += w
				}
			}
			if sumW <= 0 || sumA <= 1e-6 {
				continue
			}
			outA := sumA / sumW
			r := clampByte(sumR / sumA)
			g := clampByte(sumG / sumA)
			b := clampByte(sumB / sumA)
			a := clampByte(outA * 255.0)
			dst.SetNRGBA(dx, dy, color.NRGBA{R: r, G: g, B: b, A: a})
		}
	}
	return dst
}

func clampByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}

func encodeDIBIcon(img *image.NRGBA) []byte {
	w := img.Bounds().Dx()
	h := img.Bounds().Dy()
	andRowStride := ((w + 31) / 32) * 4
	xorSize := w * h * 4
	andSize := andRowStride * h

	var buf bytes.Buffer
	// BITMAPINFOHEADER (40 bytes)
	binary.Write(&buf, binary.LittleEndian, uint32(40))
	binary.Write(&buf, binary.LittleEndian, int32(w))
	binary.Write(&buf, binary.LittleEndian, int32(h*2))
	binary.Write(&buf, binary.LittleEndian, uint16(1))
	binary.Write(&buf, binary.LittleEndian, uint16(32))
	binary.Write(&buf, binary.LittleEndian, uint32(0))
	binary.Write(&buf, binary.LittleEndian, uint32(xorSize+andSize))
	binary.Write(&buf, binary.LittleEndian, int32(0))
	binary.Write(&buf, binary.LittleEndian, int32(0))
	binary.Write(&buf, binary.LittleEndian, uint32(0))
	binary.Write(&buf, binary.LittleEndian, uint32(0))

	// Bottom-up BGRA pixels
	for y := h - 1; y >= 0; y-- {
		for x := 0; x < w; x++ {
			c := img.NRGBAAt(x, y)
			buf.WriteByte(c.B)
			buf.WriteByte(c.G)
			buf.WriteByte(c.R)
			buf.WriteByte(c.A)
		}
	}
	// AND mask (1 for fully transparent pixels, 0 otherwise)
	for y := h - 1; y >= 0; y-- {
		row := make([]byte, andRowStride)
		for x := 0; x < w; x++ {
			if img.NRGBAAt(x, y).A == 0 {
				row[x/8] |= 1 << uint(7-(x%8))
			}
		}
		buf.Write(row)
	}
	return buf.Bytes()
}

func encodeGroupIcon(sizes []int, blobs [][]byte) []byte {
	var buf bytes.Buffer
	binary.Write(&buf, binary.LittleEndian, uint16(0)) // idReserved
	binary.Write(&buf, binary.LittleEndian, uint16(1)) // idType = ICO
	binary.Write(&buf, binary.LittleEndian, uint16(len(sizes)))
	for i, size := range sizes {
		dim := uint8(size)
		if size >= 256 {
			dim = 0
		}
		buf.WriteByte(dim)
		buf.WriteByte(dim)
		buf.WriteByte(0) // bColorCount
		buf.WriteByte(0) // bReserved
		binary.Write(&buf, binary.LittleEndian, uint16(1))
		binary.Write(&buf, binary.LittleEndian, uint16(32))
		binary.Write(&buf, binary.LittleEndian, uint32(len(blobs[i])))
		binary.Write(&buf, binary.LittleEndian, uint16(i+1))
	}
	return buf.Bytes()
}

func parseVersion4(v string) [4]uint16 {
	parts := strings.Split(strings.TrimSpace(v), ".")
	var out [4]uint16
	for i := 0; i < 4 && i < len(parts); i++ {
		n, err := strconv.ParseUint(parts[i], 10, 16)
		if err != nil {
			panic(fmt.Errorf("invalid version %q: %w", v, err))
		}
		out[i] = uint16(n)
	}
	return out
}

func encodeManifest(version string) []byte {
	v := parseVersion4(version)
	verStr := fmt.Sprintf("%d.%d.%d.%d", v[0], v[1], v[2], v[3])
	xml := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <assemblyIdentity version="%s" processorArchitecture="amd64" name="Relayloom" type="win32"/>
  <description>Relayloom Desktop Workbench</description>
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3">
    <security>
      <requestedPrivileges>
        <requestedExecutionLevel level="asInvoker" uiAccess="false"/>
      </requestedPrivileges>
    </security>
  </trustInfo>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1">
    <application>
      <supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/>
    </application>
  </compatibility>
  <application xmlns="urn:schemas-microsoft-com:asm.v3">
    <windowsSettings>
      <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true/pm</dpiAware>
      <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2</dpiAwareness>
    </windowsSettings>
  </application>
</assembly>
`, verStr)
	return []byte(xml)
}

func pad4(buf *bytes.Buffer) {
	for buf.Len()%4 != 0 {
		buf.WriteByte(0)
	}
}

func writeUTF16Z(buf *bytes.Buffer, s string) {
	for _, r := range utf16.Encode([]rune(s)) {
		_ = binary.Write(buf, binary.LittleEndian, r)
	}
	_ = binary.Write(buf, binary.LittleEndian, uint16(0))
}

func encodeVersionBlock(key string, wType uint16, value []byte, valueWords uint16, children ...[]byte) []byte {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))  // wLength placeholder
	_ = binary.Write(&buf, binary.LittleEndian, valueWords) // wValueLength
	_ = binary.Write(&buf, binary.LittleEndian, wType)      // wType (0=binary, 1=text)
	writeUTF16Z(&buf, key)
	if len(value) > 0 {
		pad4(&buf)
		buf.Write(value)
	}
	for _, child := range children {
		pad4(&buf)
		buf.Write(child)
	}
	out := buf.Bytes()
	binary.LittleEndian.PutUint16(out[0:2], uint16(len(out)))
	return out
}

func encodeVersionString(key, value string) []byte {
	var vbuf bytes.Buffer
	writeUTF16Z(&vbuf, value)
	words := uint16(vbuf.Len() / 2)
	return encodeVersionBlock(key, 1, vbuf.Bytes(), words)
}

func encodeVersionInfo(version string) []byte {
	v := parseVersion4(version)
	verStr := fmt.Sprintf("%d.%d.%d.%d", v[0], v[1], v[2], v[3])

	var fixed bytes.Buffer
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0xFEEF04BD))            // dwSignature
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00010000))            // dwStrucVersion
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(v[0])<<16|uint32(v[1])) // dwFileVersionMS
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(v[2])<<16|uint32(v[3])) // dwFileVersionLS
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(v[0])<<16|uint32(v[1])) // dwProductVersionMS
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(v[2])<<16|uint32(v[3])) // dwProductVersionLS
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x0000003F))            // dwFileFlagsMask
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00000000))            // dwFileFlags
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00040004))            // dwFileOS = VOS_NT_WINDOWS32
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00000001))            // dwFileType = VFT_APP
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00000000))            // dwFileSubtype
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00000000))            // dwFileDateMS
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00000000))            // dwFileDateLS

	entries := [][]byte{
		encodeVersionString("CompanyName", "Relayloom"),
		encodeVersionString("FileDescription", "Relayloom Desktop Workbench"),
		encodeVersionString("FileVersion", verStr),
		encodeVersionString("InternalName", "relayloom"),
		encodeVersionString("LegalCopyright", "Copyright (c) Relayloom Contributors (MPL-2.0)"),
		encodeVersionString("OriginalFilename", "relayloom.exe"),
		encodeVersionString("ProductName", "Relayloom"),
		encodeVersionString("ProductVersion", verStr),
	}
	stringTable := encodeVersionBlock("040904B0", 1, nil, 0, entries...)
	stringFileInfo := encodeVersionBlock("StringFileInfo", 1, nil, 0, stringTable)

	var trans bytes.Buffer
	_ = binary.Write(&trans, binary.LittleEndian, uint16(0x0409))
	_ = binary.Write(&trans, binary.LittleEndian, uint16(0x04B0))
	varEntry := encodeVersionBlock("Translation", 0, trans.Bytes(), uint16(trans.Len()))
	varFileInfo := encodeVersionBlock("VarFileInfo", 1, nil, 0, varEntry)

	return encodeVersionBlock("VS_VERSION_INFO", 0, fixed.Bytes(), uint16(fixed.Len()), stringFileInfo, varFileInfo)
}

type coffReloc struct {
	virtualAddress uint32
	symbolIndex    uint32
	relocType      uint16
}

func buildRsrcSyso(icons [][]byte, group, versionInfo, manifest []byte) []byte {
	n := len(icons)
	totalLeaves := n + 3
	// Resource directory layout (root type IDs MUST be ascending):
	// 1. Root dir: 16 + 4*8 = 48 bytes (Type 3=RT_ICON, 14=RT_GROUP_ICON, 16=RT_VERSION, 24=RT_MANIFEST)
	// 2. Type 3 dir: 16 + n*8 bytes (IDs 1..n)
	// 3. Type 14 dir: 16 + 1*8 = 24 bytes (ID 3)
	// 4. Type 16 dir: 16 + 1*8 = 24 bytes (ID 1)
	// 5. Type 24 dir: 16 + 1*8 = 24 bytes (ID 1)
	// 6. totalLeaves Language dirs (each 16 + 1*8 = 24 bytes, lang 0x0409)
	// 7. totalLeaves IMAGE_RESOURCE_DATA_ENTRY (each 16 bytes)
	// 8. Blobs (4-byte aligned)

	rootOff := uint32(0)
	type3Off := rootOff + 48
	type14Off := type3Off + uint32(16+n*8)
	type16Off := type14Off + 24
	type24Off := type16Off + 24
	langOff := type24Off + 24
	dataEntryBase := langOff + uint32(totalLeaves*24)
	blobBase := dataEntryBase + uint32(totalLeaves*16)

	blobs := append([][]byte{}, icons...)
	blobs = append(blobs, group, versionInfo, manifest)

	blobOffsets := make([]uint32, len(blobs))
	cur := blobBase
	for i, b := range blobs {
		blobOffsets[i] = cur
		cur += uint32((len(b) + 3) &^ 3)
	}
	totalRsrcSize := cur
	rsrc := make([]byte, totalRsrcSize)

	writeDirHeader := func(off uint32, idEntries uint16) {
		binary.LittleEndian.PutUint16(rsrc[off+14:], idEntries)
	}
	writeDirEntry := func(off, id, target uint32, isDir bool) {
		binary.LittleEndian.PutUint32(rsrc[off:], id)
		if isDir {
			target |= 0x80000000
		}
		binary.LittleEndian.PutUint32(rsrc[off+4:], target)
	}

	// Root
	writeDirHeader(rootOff, 4)
	writeDirEntry(rootOff+16, 3, type3Off, true)   // RT_ICON
	writeDirEntry(rootOff+24, 14, type14Off, true) // RT_GROUP_ICON
	writeDirEntry(rootOff+32, 16, type16Off, true) // RT_VERSION
	writeDirEntry(rootOff+40, 24, type24Off, true) // RT_MANIFEST

	// Type 3 (RT_ICON)
	writeDirHeader(type3Off, uint16(n))
	for i := 0; i < n; i++ {
		writeDirEntry(type3Off+16+uint32(i*8), uint32(i+1), langOff+uint32(i*24), true)
	}

	// Type 14 (RT_GROUP_ICON, ID 3)
	writeDirHeader(type14Off, 1)
	writeDirEntry(type14Off+16, 3, langOff+uint32(n*24), true)

	// Type 16 (RT_VERSION, ID 1)
	writeDirHeader(type16Off, 1)
	writeDirEntry(type16Off+16, 1, langOff+uint32((n+1)*24), true)

	// Type 24 (RT_MANIFEST, ID 1)
	writeDirHeader(type24Off, 1)
	writeDirEntry(type24Off+16, 1, langOff+uint32((n+2)*24), true)

	// Lang dirs & data entries + relocations
	var relocs []coffReloc
	for i := 0; i < totalLeaves; i++ {
		lOff := langOff + uint32(i*24)
		dOff := dataEntryBase + uint32(i*16)
		writeDirHeader(lOff, 1)
		writeDirEntry(lOff+16, 0x0409, dOff, false)

		binary.LittleEndian.PutUint32(rsrc[dOff:], blobOffsets[i])
		binary.LittleEndian.PutUint32(rsrc[dOff+4:], uint32(len(blobs[i])))
		copy(rsrc[blobOffsets[i]:], blobs[i])
		relocs = append(relocs, coffReloc{
			virtualAddress: dOff,
			symbolIndex:    0,
			relocType:      0x0003, // IMAGE_REL_AMD64_ADDR32NB
		})
	}

	// Assemble COFF object (.syso)
	var out bytes.Buffer
	const headerSize = 20
	const sectionHeaderSize = 40
	rawDataOffset := uint32(headerSize + sectionHeaderSize)
	relocOffset := rawDataOffset + totalRsrcSize
	symOffset := relocOffset + uint32(len(relocs)*10)

	// COFF File Header
	binary.Write(&out, binary.LittleEndian, uint16(0x8664)) // IMAGE_FILE_MACHINE_AMD64
	binary.Write(&out, binary.LittleEndian, uint16(1))      // NumberOfSections
	binary.Write(&out, binary.LittleEndian, uint32(0))      // TimeDateStamp
	binary.Write(&out, binary.LittleEndian, symOffset)      // PointerToSymbolTable
	binary.Write(&out, binary.LittleEndian, uint32(1))      // NumberOfSymbols
	binary.Write(&out, binary.LittleEndian, uint16(0))      // SizeOfOptionalHeader
	binary.Write(&out, binary.LittleEndian, uint16(0x0104)) // Characteristics

	// Section Header: .rsrc
	var name [8]byte
	copy(name[:], ".rsrc")
	out.Write(name[:])
	binary.Write(&out, binary.LittleEndian, uint32(0))           // VirtualSize
	binary.Write(&out, binary.LittleEndian, uint32(0))           // VirtualAddress
	binary.Write(&out, binary.LittleEndian, totalRsrcSize)       // SizeOfRawData
	binary.Write(&out, binary.LittleEndian, rawDataOffset)       // PointerToRawData
	binary.Write(&out, binary.LittleEndian, relocOffset)         // PointerToRelocations
	binary.Write(&out, binary.LittleEndian, uint32(0))           // PointerToLinenumbers
	binary.Write(&out, binary.LittleEndian, uint16(len(relocs))) // NumberOfRelocations
	binary.Write(&out, binary.LittleEndian, uint16(0))           // NumberOfLinenumbers
	binary.Write(&out, binary.LittleEndian, uint32(0x40000040))  // IMAGE_SCN_CNT_INITIALIZED_DATA | IMAGE_SCN_MEM_READ

	// Section Data
	out.Write(rsrc)

	// Relocations (10 bytes each)
	for _, rel := range relocs {
		binary.Write(&out, binary.LittleEndian, rel.virtualAddress)
		binary.Write(&out, binary.LittleEndian, rel.symbolIndex)
		binary.Write(&out, binary.LittleEndian, rel.relocType)
	}

	// Symbol Table (18 bytes)
	out.Write(name[:])
	binary.Write(&out, binary.LittleEndian, uint32(0)) // Value
	binary.Write(&out, binary.LittleEndian, int16(1))  // SectionNumber (1-based)
	binary.Write(&out, binary.LittleEndian, uint16(0)) // Type
	out.WriteByte(3)                                   // StorageClass = IMAGE_SYM_CLASS_STATIC
	out.WriteByte(0)                                   // NumberOfAuxSymbols

	// String table size (4 bytes)
	binary.Write(&out, binary.LittleEndian, uint32(4))
	return out.Bytes()
}
