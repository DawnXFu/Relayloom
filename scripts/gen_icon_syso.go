//go:build ignore

package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

func main() {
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
	syso := buildRsrcSyso(iconBlobs, groupBlob)
	out := filepath.Join("cmd", "relayloom", "rsrc_windows_amd64.syso")
	if err := os.WriteFile(out, syso, 0644); err != nil {
		panic(err)
	}

	trayPNG := encodePNG(downsampleNRGBA(src, 32))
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

type coffReloc struct {
	virtualAddress uint32
	symbolIndex    uint32
	relocType      uint16
}

func buildRsrcSyso(icons [][]byte, group []byte) []byte {
	n := len(icons)
	// Resource directory layout:
	// 1. Root dir: 16 + 2*8 = 32 bytes (Type 3 = RT_ICON, Type 14 = RT_GROUP_ICON)
	// 2. Type 3 dir: 16 + n*8 bytes (IDs 1..n)
	// 3. Type 14 dir: 16 + 1*8 = 24 bytes (ID 1)
	// 4. n+1 Language dirs (each 16 + 1*8 = 24 bytes, lang 0x0409)
	// 5. n+1 IMAGE_RESOURCE_DATA_ENTRY (each 16 bytes)
	// 6. Blobs (4-byte aligned)

	rootOff := uint32(0)
	type3Off := rootOff + 32
	type14Off := type3Off + uint32(16+n*8)
	langOff := type14Off + 24
	dataEntryBase := langOff + uint32((n+1)*24)
	blobBase := dataEntryBase + uint32((n+1)*16)

	blobs := append([][]byte{}, icons...)
	blobs = append(blobs, group)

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
	writeDirHeader(rootOff, 2)
	writeDirEntry(rootOff+16, 3, type3Off, true)  // RT_ICON
	writeDirEntry(rootOff+24, 14, type14Off, true) // RT_GROUP_ICON

	// Type 3 (RT_ICON)
	writeDirHeader(type3Off, uint16(n))
	for i := 0; i < n; i++ {
		writeDirEntry(type3Off+16+uint32(i*8), uint32(i+1), langOff+uint32(i*24), true)
	}

	// Type 14 (RT_GROUP_ICON)
	writeDirHeader(type14Off, 1)
	writeDirEntry(type14Off+16, 3, langOff+uint32(n*24), true)

	// Lang dirs & data entries + relocations
	var relocs []coffReloc
	for i := 0; i < n+1; i++ {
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
	binary.Write(&out, binary.LittleEndian, uint32(0))               // VirtualSize
	binary.Write(&out, binary.LittleEndian, uint32(0))               // VirtualAddress
	binary.Write(&out, binary.LittleEndian, totalRsrcSize)           // SizeOfRawData
	binary.Write(&out, binary.LittleEndian, rawDataOffset)           // PointerToRawData
	binary.Write(&out, binary.LittleEndian, relocOffset)             // PointerToRelocations
	binary.Write(&out, binary.LittleEndian, uint32(0))               // PointerToLinenumbers
	binary.Write(&out, binary.LittleEndian, uint16(len(relocs)))     // NumberOfRelocations
	binary.Write(&out, binary.LittleEndian, uint16(0))               // NumberOfLinenumbers
	binary.Write(&out, binary.LittleEndian, uint32(0x40000040))      // IMAGE_SCN_CNT_INITIALIZED_DATA | IMAGE_SCN_MEM_READ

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
