package handlers

import (
	"bytes"
	"context"
	"encoding/binary"
	"image/png"
	"io"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"howett.net/plist"
)

const maxDesktopIconBytes = 8 << 20

func desktopPackageIcon(ctx context.Context, filename, ext string) []byte {
	filename, err := filepath.Abs(filename)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	switch ext {
	case ".dmg":
		return dmgIcon(ctx, filename)
	case ".exe":
		return exeIcon(ctx, filename)
	default:
		return nil
	}
}

func dmgIcon(ctx context.Context, filename string) []byte {
	listing := desktopIconCommand(ctx, nil, 4<<20, "7zz", "l", "-slt", "-ba", "-sccUTF-8", "-sns-", "--", filename)
	var plists []string
	for line := range strings.SplitSeq(string(listing), "\n") {
		if m, ok := strings.CutPrefix(strings.TrimSuffix(line, "\r"), "Path = "); ok && strings.HasSuffix(strings.ToLower(m), ".app/contents/info.plist") {
			plists = append(plists, m)
		}
	}
	slices.SortStableFunc(plists, func(a, b string) int { return strings.Count(a, "/") - strings.Count(b, "/") })
	for _, member := range plists[:min(len(plists), 4)] {
		var info struct {
			IconFile string `plist:"CFBundleIconFile"`
			IconName string `plist:"CFBundleIconName"`
		}
		if _, err := plist.Unmarshal(readDMGMember(ctx, filename, member, 256<<10), &info); err != nil {
			continue
		}
		for _, icon := range []string{info.IconFile, info.IconName} {
			if icon == "" || icon != path.Base(icon) || icon == ".." {
				continue
			}
			if ext := strings.ToLower(path.Ext(icon)); ext != ".icns" && ext != ".png" {
				icon += ".icns"
			}
			data := readDMGMember(ctx, filename, path.Dir(member)+"/Resources/"+icon, maxDesktopIconBytes)
			if strings.EqualFold(path.Ext(icon), ".icns") {
				data = icnsPNG(data)
			} else {
				data = normalizeIconPNG(data)
			}
			if data != nil {
				return data
			}
		}
	}
	return nil
}

func readDMGMember(ctx context.Context, filename, member string, limit int64) []byte {
	return desktopIconCommand(ctx, nil, limit, "7zz", "x", "-so", "-bso0", "-bsp0", "-ssc", "-spd", "-sns-", "-i!"+member, "--", filename)
}

func icnsPNG(data []byte) []byte {
	if len(data) < 8 || string(data[:4]) != "icns" || int(binary.BigEndian.Uint32(data[4:8])) != len(data) {
		return nil
	}
	var bestCand []byte
	bestPixels := 0
	for data = data[8:]; len(data) >= 8; {
		size := int(binary.BigEndian.Uint32(data[4:8]))
		if size < 8 || size > len(data) {
			return nil
		}
		if px := iconPNGPixels(data[8:size]); px > bestPixels {
			bestCand, bestPixels = data[8:size], px
		}
		data = data[size:]
	}
	if bestCand == nil {
		return nil
	}
	return normalizeIconPNG(bestCand)
}

func exeIcon(ctx context.Context, filename string) []byte {
	ico := desktopIconCommand(ctx, nil, maxDesktopIconBytes, "wrestool", "-x", "-t", "14", "--", filename)
	if len(ico) < 6 || !bytes.Equal(ico[:4], []byte{0, 0, 1, 0}) {
		return nil
	}
	count := int(binary.LittleEndian.Uint16(ico[4:6]))
	if count == 0 || count > (len(ico)-6)/16 {
		return nil
	}
	type frame struct {
		entry, data []byte
		pixels, bpp int
	}
	var frames []frame
	for i := range count {
		e := ico[6+i*16 : 6+(i+1)*16]
		size, off := int(binary.LittleEndian.Uint32(e[8:12])), int(binary.LittleEndian.Uint32(e[12:16]))
		if off < 6+count*16 || off > len(ico) || size <= 0 || size > len(ico)-off {
			continue
		}
		w, h := int(e[0]), int(e[1])
		if w == 0 {
			w = 256
		}
		if h == 0 {
			h = 256
		}
		frames = append(frames, frame{e, ico[off : off+size], w * h, int(binary.LittleEndian.Uint16(e[6:8]))})
	}
	slices.SortStableFunc(frames, func(a, b frame) int {
		if a.pixels != b.pixels {
			return b.pixels - a.pixels
		}
		return b.bpp - a.bpp
	})
	for _, fr := range frames[:min(len(frames), 4)] {
		data := fr.data
		if !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
			single := append(append([]byte{0, 0, 1, 0, 1, 0}, fr.entry...), data...)
			binary.LittleEndian.PutUint32(single[18:22], 22)
			data = desktopIconCommand(ctx, single, maxDesktopIconBytes, "icotool", "-x", "-o", "-", "-")
		}
		if res := normalizeIconPNG(data); res != nil {
			return res
		}
	}
	return nil
}

func iconPNGPixels(data []byte) int {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 1024 || cfg.Height > 1024 {
		return 0
	}
	return cfg.Width * cfg.Height
}

func normalizeIconPNG(data []byte) []byte {
	if iconPNGPixels(data) == 0 {
		return nil
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	var out bytes.Buffer
	if png.Encode(&out, img) != nil {
		return nil
	}
	return out.Bytes()
}

func desktopIconCommand(ctx context.Context, input []byte, limit int64, tool string, args ...string) []byte {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool, args...)
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(stdout, limit+1))
	if err != nil || int64(len(data)) > limit {
		cancel()
	}
	if cmd.Wait() != nil || ctx.Err() != nil {
		return nil
	}
	return data
}
