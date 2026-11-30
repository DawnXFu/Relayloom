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
	sizes := []int{16, 24, 32, 48, 64, 256}
	var iconBlobs [][]byte
	for _, size := range sizes {
		img := renderIcon(size)
		if size == 256 {
			var buf bytes.Buffer
			if err := png.Encode(&buf, img); err != nil {
				panic(err)
			}
			iconBlobs = append(iconBlobs, buf.Bytes())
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
}

func renderIcon(size int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	// Rounded blue tile (#216fae) with crisp white 3-bar weave mark, super-sampled 4x.
	const ss = 4
	s := float64(size)
	pad := s * 0.0625
	radius := s * 0.22
	bars := [3][4]float64{
		{s * 0.24, s * 0.27, s * 0.76, s * 0.37},
		{s * 0.24, s * 0.45, s * 0.66, s * 0.55},
		{s * 0.24, s * 0.63, s * 0.56, s * 0.73},
	}
	barR := math.Max(0.5, s*0.03)
	bgR, bgG, bgB := 33.0, 111.0, 174.0

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var tileHits, barHits float64
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					px := float64(x) + (float64(sx)+0.5)/float64(ss)
					py := float64(y) + (float64(sy)+0.5)/float64(ss)
					if inRoundedRect(px, py, pad, pad, s-pad, s-pad, radius) {
						tileHits++
						for _, b := range bars {
							if inRoundedRect(px, py, b[0], b[1], b[2], b[3], barR) {
								barHits++
								break
							}
						}
					}
				}
			}
			samples := float64(ss * ss)
			if tileHits == 0 {
				continue
			}
			alpha := tileHits / samples
			barFrac := barHits / tileHits
			r := bgR*(1-barFrac) + 255.0*barFrac
			g := bgG*(1-barFrac) + 255.0*barFrac
			b := bgB*(1-barFrac) + 255.0*barFrac
			a := uint8(math.Round(alpha * 255.0))
			img.SetRGBA(x, y, color.RGBA{
				R: uint8(math.Round(r)),
				G: uint8(math.Round(g)),
				B: uint8(math.Round(b)),
				A: a,
			})
		}
	}
	return img
}

func inRoundedRect(px, py, x0, y0, x1, y1, r float64) bool {
	if px < x0 || px > x1 || py < y0 || py > y1 {
		return false
	}
	cx0, cy0 := x0+r, y0+r
	cx1, cy1 := x1-r, y1-r
	var dx, dy float64
	if px < cx0 {
		dx = cx0 - px
	} else if px > cx1 {
		dx = px - cx1
	}
	if py < cy0 {
		dy = cy0 - py
	} else if py > cy1 {
		dy = py - cy1
	}
	return dx*dx+dy*dy <= r*r
}

func encodeDIBIcon(img *image.RGBA) []byte {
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
			c := img.RGBAAt(x, y)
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
			if img.RGBAAt(x, y).A == 0 {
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
