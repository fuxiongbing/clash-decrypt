//go:build ignore

package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"unicode/utf16"
)

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func loadMasterIcon(path string) *image.NRGBA {
	f, err := os.Open(path)
	if err != nil {
		panic(err)
	}
	defer func() { _ = f.Close() }()
	src, err := png.Decode(f)
	if err != nil {
		panic(err)
	}
	b := src.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			out.Set(x, y, color.NRGBAModel.Convert(src.At(b.Min.X+x, b.Min.Y+y)))
		}
	}
	return out
}

func centerCropSquare(src *image.NRGBA, padRatio float64) *image.NRGBA {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	minX, minY, maxX, maxY := w, h, -1, -1
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if src.NRGBAAt(x, y).A > 8 {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if maxX < minX || maxY < minY {
		return src
	}
	bw := maxX - minX + 1
	bh := maxY - minY + 1
	side := bw
	if bh > side {
		side = bh
	}
	pad := int(math.Round(float64(side) * padRatio))
	canvas := side + pad*2
	dst := image.NewNRGBA(image.Rect(0, 0, canvas, canvas))
	offX := (canvas - bw) / 2
	offY := (canvas - bh) / 2
	for y := 0; y < bh; y++ {
		for x := 0; x < bw; x++ {
			dst.SetNRGBA(offX+x, offY+y, src.NRGBAAt(minX+x, minY+y))
		}
	}
	return dst
}

func downscaleArea(src *image.NRGBA, size int) *image.NRGBA {
	sw := float64(src.Bounds().Dx())
	sh := float64(src.Bounds().Dy())
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	scaleX := sw / float64(size)
	scaleY := sh / float64(size)

	for y := 0; y < size; y++ {
		y0 := float64(y) * scaleY
		y1 := float64(y+1) * scaleY
		iy0 := int(math.Floor(y0))
		iy1 := int(math.Ceil(y1))
		if iy1 > src.Bounds().Dy() {
			iy1 = src.Bounds().Dy()
		}
		for x := 0; x < size; x++ {
			x0 := float64(x) * scaleX
			x1 := float64(x+1) * scaleX
			ix0 := int(math.Floor(x0))
			ix1 := int(math.Ceil(x1))
			if ix1 > src.Bounds().Dx() {
				ix1 = src.Bounds().Dx()
			}
			var sumR, sumG, sumB, sumA, sumW float64
			for sy := iy0; sy < iy1; sy++ {
				wy := math.Min(float64(sy+1), y1) - math.Max(float64(sy), y0)
				if wy <= 0 {
					continue
				}
				for sx := ix0; sx < ix1; sx++ {
					wx := math.Min(float64(sx+1), x1) - math.Max(float64(sx), x0)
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
			if sumW > 0 && sumA > 0 {
				outA := sumA / sumW
				outR := math.Round(sumR / sumA)
				outG := math.Round(sumG / sumA)
				outB := math.Round(sumB / sumA)
				dst.SetNRGBA(x, y, color.NRGBA{
					R: uint8(clamp01(outR/255.0) * 255.0),
					G: uint8(clamp01(outG/255.0) * 255.0),
					B: uint8(clamp01(outB/255.0) * 255.0),
					A: uint8(math.Round(clamp01(outA) * 255.0)),
				})
			}
		}
	}
	return dst
}

type iconEntry struct {
	size int
	data []byte
}

func buildICO(entries []iconEntry) []byte {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(entries)))

	offset := uint32(6 + 16*len(entries))
	for _, e := range entries {
		dim := byte(e.size)
		if e.size >= 256 {
			dim = 0
		}
		buf.WriteByte(dim)
		buf.WriteByte(dim)
		buf.WriteByte(0)
		buf.WriteByte(0)
		_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
		_ = binary.Write(&buf, binary.LittleEndian, uint16(32))
		_ = binary.Write(&buf, binary.LittleEndian, uint32(len(e.data)))
		_ = binary.Write(&buf, binary.LittleEndian, offset)
		offset += uint32(len(e.data))
	}
	for _, e := range entries {
		buf.Write(e.data)
	}
	return buf.Bytes()
}

func buildGroupIconData(entries []iconEntry) []byte {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(entries)))
	for i, e := range entries {
		dim := byte(e.size)
		if e.size >= 256 {
			dim = 0
		}
		buf.WriteByte(dim)
		buf.WriteByte(dim)
		buf.WriteByte(0)
		buf.WriteByte(0)
		_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
		_ = binary.Write(&buf, binary.LittleEndian, uint16(32))
		_ = binary.Write(&buf, binary.LittleEndian, uint32(len(e.data)))
		_ = binary.Write(&buf, binary.LittleEndian, uint16(i+1))
	}
	return buf.Bytes()
}

func utf16NullBytes(s string) []byte {
	u := utf16.Encode([]rune(s))
	u = append(u, 0)
	var b bytes.Buffer
	for _, c := range u {
		_ = binary.Write(&b, binary.LittleEndian, c)
	}
	return b.Bytes()
}

func pad4Buf(b *bytes.Buffer) {
	for b.Len()%4 != 0 {
		b.WriteByte(0)
	}
}

func buildVersionNode(key string, wType uint16, wValueLen uint16, value []byte, children [][]byte) []byte {
	var b bytes.Buffer
	// Reserve 6-byte header: wLength, wValueLength, wType
	b.Write(make([]byte, 6))
	b.Write(utf16NullBytes(key))
	if len(value) > 0 || len(children) > 0 {
		pad4Buf(&b)
	}
	if len(value) > 0 {
		b.Write(value)
		if len(children) > 0 {
			pad4Buf(&b)
		}
	}
	for i, child := range children {
		b.Write(child)
		if i+1 < len(children) {
			pad4Buf(&b)
		}
	}
	out := b.Bytes()
	binary.LittleEndian.PutUint16(out[0:2], uint16(len(out)))
	binary.LittleEndian.PutUint16(out[2:4], wValueLen)
	binary.LittleEndian.PutUint16(out[4:6], wType)
	return out
}

func buildVersionInfo() []byte {
	// VS_FIXEDFILEINFO (52 bytes)
	var fixed bytes.Buffer
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0xFEEF04BD)) // dwSignature
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00010000)) // dwStrucVersion
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00010000)) // dwFileVersionMS (1.0)
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00000000)) // dwFileVersionLS (.0.0)
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00010000)) // dwProductVersionMS (1.0)
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00000000)) // dwProductVersionLS (.0.0)
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x0000003F)) // dwFileFlagsMask
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00000000)) // dwFileFlags
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00040004)) // dwFileOS (VOS_NT_WINDOWS32)
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00000001)) // dwFileType (VFT_APP)
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00000000)) // dwFileSubtype
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00000000)) // dwFileDateMS
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00000000)) // dwFileDateLS

	kvPairs := [][2]string{
		{"CompanyName", "Clash订阅解密"},
		{"FileDescription", "Clash 订阅解密中转工具"},
		{"FileVersion", "1.0.0.0"},
		{"InternalName", "clash-sub-relay"},
		{"LegalCopyright", "Copyright (C) 2026"},
		{"OriginalFilename", "Clash订阅解密.exe"},
		{"ProductName", "Clash 订阅解密中转工具"},
		{"ProductVersion", "1.0.0"},
	}
	strNodes := make([][]byte, 0, len(kvPairs))
	for _, kv := range kvPairs {
		valBytes := utf16NullBytes(kv[1])
		// wValueLength for String (wType=1) is number of UTF-16 words including null terminator
		strNodes = append(strNodes, buildVersionNode(kv[0], 1, uint16(len(valBytes)/2), valBytes, nil))
	}

	// 0804 = zh-CN, 04B0 = Unicode (1200)
	stringTable := buildVersionNode("080404B0", 1, 0, nil, strNodes)
	stringFileInfo := buildVersionNode("StringFileInfo", 1, 0, nil, [][]byte{stringTable})

	var trans bytes.Buffer
	_ = binary.Write(&trans, binary.LittleEndian, uint16(0x0804)) // zh-CN
	_ = binary.Write(&trans, binary.LittleEndian, uint16(0x04B0)) // UTF-16LE
	varNode := buildVersionNode("Translation", 0, uint16(trans.Len()), trans.Bytes(), nil)
	varFileInfo := buildVersionNode("VarFileInfo", 1, 0, nil, [][]byte{varNode})

	return buildVersionNode("VS_VERSION_INFO", 0, uint16(fixed.Len()), fixed.Bytes(), [][]byte{stringFileInfo, varFileInfo})
}

const appManifestXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <assemblyIdentity
    version="1.0.0.0"
    processorArchitecture="amd64"
    name="ClashSubRelay.LocalDecryptor"
    type="win32"
  />
  <description>Clash 订阅解密中转工具</description>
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
      <supportedOS Id="{1f676c76-80e1-4239-95bb-83d0f6d0da78}"/>
      <supportedOS Id="{4a2f28e3-53b9-4441-ba9c-d69d4a4a6e38}"/>
      <supportedOS Id="{35138b9a-5d96-4fbd-8e2d-a2440225f93a}"/>
    </application>
  </compatibility>
  <application xmlns="urn:schemas-microsoft-com:asm.v3">
    <windowsSettings>
      <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true/pm</dpiAware>
      <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2</dpiAwareness>
      <activeCodePage xmlns="http://schemas.microsoft.com/SMI/2019/WindowsSettings">UTF-8</activeCodePage>
    </windowsSettings>
  </application>
</assembly>
`

func align4(n uint32) uint32 {
	return (n + 3) &^ 3
}

type rsrcTypeGroup struct {
	typeID uint32
	langID uint32
	items  [][]byte // resource IDs 1..len(items)
}

// buildRsrcSYSO builds a Windows x64 COFF .syso with sorted RT_ICON, RT_GROUP_ICON, RT_VERSION, RT_MANIFEST.
func buildRsrcSYSO(groups []rsrcTypeGroup) []byte {
	numTypes := len(groups)
	totalLeaves := 0
	for _, g := range groups {
		totalLeaves += len(g.items)
	}

	// Calculate directory offsets:
	// 1) Root dir: 16 + numTypes*8
	// 2) Per-type name dirs: for each group, 16 + len(items)*8
	// 3) Per-leaf language dirs: totalLeaves * 24
	// 4) Per-leaf data entries: totalLeaves * 16
	// 5) Raw payloads (each 4-byte aligned)

	offTypeDir := make([]uint32, numTypes)
	cur := uint32(16 + numTypes*8)
	for i, g := range groups {
		offTypeDir[i] = cur
		cur += uint32(16 + len(g.items)*8)
	}
	offLangBase := cur
	offDataEntryBase := offLangBase + uint32(totalLeaves)*24
	offPayloadsBase := offDataEntryBase + uint32(totalLeaves)*16

	payloadOffsets := make([]uint32, 0, totalLeaves)
	payloads := make([][]byte, 0, totalLeaves)
	langIDs := make([]uint32, 0, totalLeaves)
	cur = offPayloadsBase
	for _, g := range groups {
		for _, item := range g.items {
			payloadOffsets = append(payloadOffsets, cur)
			payloads = append(payloads, item)
			langIDs = append(langIDs, g.langID)
			cur = align4(cur + uint32(len(item)))
		}
	}
	rsrcSize := cur

	rsrc := bytes.NewBuffer(make([]byte, 0, rsrcSize))
	writeDirHeader := func(numID uint16) {
		_ = binary.Write(rsrc, binary.LittleEndian, uint32(0))
		_ = binary.Write(rsrc, binary.LittleEndian, uint32(0))
		_ = binary.Write(rsrc, binary.LittleEndian, uint16(0))
		_ = binary.Write(rsrc, binary.LittleEndian, uint16(0))
		_ = binary.Write(rsrc, binary.LittleEndian, uint16(0))
		_ = binary.Write(rsrc, binary.LittleEndian, numID)
	}
	writeDirEntry := func(id uint32, offset uint32, isSubdir bool) {
		_ = binary.Write(rsrc, binary.LittleEndian, id)
		if isSubdir {
			offset |= 0x80000000
		}
		_ = binary.Write(rsrc, binary.LittleEndian, offset)
	}

	// 1) Root dir
	writeDirHeader(uint16(numTypes))
	for i, g := range groups {
		writeDirEntry(g.typeID, offTypeDir[i], true)
	}

	// 2) Type name dirs
	leafIdx := 0
	for _, g := range groups {
		writeDirHeader(uint16(len(g.items)))
		for j := range g.items {
			writeDirEntry(uint32(j+1), offLangBase+uint32(leafIdx)*24, true)
			leafIdx++
		}
	}

	// 3) Language dirs
	for i := 0; i < totalLeaves; i++ {
		writeDirHeader(1)
		writeDirEntry(langIDs[i], offDataEntryBase+uint32(i)*16, false)
	}

	// 4) Data entries + relocation offsets
	relocOffsets := make([]uint32, totalLeaves)
	for i := 0; i < totalLeaves; i++ {
		relocOffsets[i] = uint32(rsrc.Len())
		_ = binary.Write(rsrc, binary.LittleEndian, payloadOffsets[i])
		_ = binary.Write(rsrc, binary.LittleEndian, uint32(len(payloads[i])))
		_ = binary.Write(rsrc, binary.LittleEndian, uint32(0))
		_ = binary.Write(rsrc, binary.LittleEndian, uint32(0))
	}

	// 5) Payloads
	for i := 0; i < totalLeaves; i++ {
		rsrc.Write(payloads[i])
		for rsrc.Len()%4 != 0 {
			rsrc.WriteByte(0)
		}
	}

	rsrcBytes := rsrc.Bytes()
	ptrRawData := uint32(20 + 40)
	ptrRelocs := ptrRawData + uint32(len(rsrcBytes))
	ptrSymTab := ptrRelocs + uint32(totalLeaves)*10

	var coff bytes.Buffer
	_ = binary.Write(&coff, binary.LittleEndian, uint16(0x8664))
	_ = binary.Write(&coff, binary.LittleEndian, uint16(1))
	_ = binary.Write(&coff, binary.LittleEndian, uint32(0))
	_ = binary.Write(&coff, binary.LittleEndian, ptrSymTab)
	_ = binary.Write(&coff, binary.LittleEndian, uint32(1))
	_ = binary.Write(&coff, binary.LittleEndian, uint16(0))
	_ = binary.Write(&coff, binary.LittleEndian, uint16(0))

	coff.Write([]byte{'.', 'r', 's', 'r', 'c', 0, 0, 0})
	_ = binary.Write(&coff, binary.LittleEndian, uint32(0))
	_ = binary.Write(&coff, binary.LittleEndian, uint32(0))
	_ = binary.Write(&coff, binary.LittleEndian, uint32(len(rsrcBytes)))
	_ = binary.Write(&coff, binary.LittleEndian, ptrRawData)
	_ = binary.Write(&coff, binary.LittleEndian, ptrRelocs)
	_ = binary.Write(&coff, binary.LittleEndian, uint32(0))
	_ = binary.Write(&coff, binary.LittleEndian, uint16(totalLeaves))
	_ = binary.Write(&coff, binary.LittleEndian, uint16(0))
	_ = binary.Write(&coff, binary.LittleEndian, uint32(0x40000040))

	coff.Write(rsrcBytes)

	for _, off := range relocOffsets {
		_ = binary.Write(&coff, binary.LittleEndian, off)
		_ = binary.Write(&coff, binary.LittleEndian, uint32(0))
		_ = binary.Write(&coff, binary.LittleEndian, uint16(0x0003)) // IMAGE_REL_AMD64_ADDR32NB
	}

	coff.Write([]byte{'.', 'r', 's', 'r', 'c', 0, 0, 0})
	_ = binary.Write(&coff, binary.LittleEndian, uint32(0))
	_ = binary.Write(&coff, binary.LittleEndian, int16(1))
	_ = binary.Write(&coff, binary.LittleEndian, uint16(0))
	coff.WriteByte(3)
	coff.WriteByte(0)

	_ = binary.Write(&coff, binary.LittleEndian, uint32(4))
	return coff.Bytes()
}

func main() {
	master := centerCropSquare(loadMasterIcon("icon_master.png"), 0.01)
	// Include all standard Windows DPI tray/shell icon sizes (100%..300% scaling),
	// encoded as PNG (same as Clash Verge) so Windows WIC renders crisp anti-aliased icons
	// across System Tray, Win11 Task Manager (WinUI), and Explorer without DIB/AND-mask artifacts.
	sizes := []int{16, 20, 24, 28, 32, 40, 48, 64, 256}
	entries := make([]iconEntry, 0, len(sizes))
	iconItems := make([][]byte, 0, len(sizes))
	for _, sz := range sizes {
		img := downscaleArea(master, sz)
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			panic(err)
		}
		data := buf.Bytes()
		entries = append(entries, iconEntry{size: sz, data: data})
		iconItems = append(iconItems, data)
	}

	ico := buildICO(entries)
	if err := os.WriteFile("app.ico", ico, 0644); err != nil {
		panic(err)
	}

	groups := []rsrcTypeGroup{
		{typeID: 3, langID: 0x0409, items: iconItems},                                  // RT_ICON
		{typeID: 14, langID: 0x0409, items: [][]byte{buildGroupIconData(entries)}},     // RT_GROUP_ICON
		{typeID: 16, langID: 0x0804, items: [][]byte{buildVersionInfo()}},              // RT_VERSION
		{typeID: 24, langID: 0x0409, items: [][]byte{[]byte(appManifestXML)}},          // RT_MANIFEST
	}

	syso := buildRsrcSYSO(groups)
	if err := os.WriteFile("rsrc_windows_amd64.syso", syso, 0644); err != nil {
		panic(err)
	}
	fmt.Printf("Generated app.ico (%d bytes) and rsrc_windows_amd64.syso (%d bytes) with RT_ICON + RT_GROUP_ICON + RT_VERSION + RT_MANIFEST\n", len(ico), len(syso))
}
