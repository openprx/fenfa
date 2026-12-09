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
		member, ok := strings.CutPrefix(strings.TrimSuffix(line, "\r"), "Path = ")
		if ok && strings.HasSuffix(strings.ToLower(member), ".app/contents/info.plist") {
			plists = append(plists, member)
		}
	}
	// Prefer the distributable app over embedded helpers.
	slices.SortStableFunc(plists, func(a, b string) int {
		return strings.Count(a, "/") - strings.Count(b, "/")
	})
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
			switch strings.ToLower(path.Ext(icon)) {
			case ".icns", ".png":
			default:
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
	// Stream an exact member to stdout, leaving the volume and package untouched.
	return desktopIconCommand(ctx, nil, limit, "7zz", "x", "-so", "-bso0", "-bsp0", "-ssc", "-spd", "-sns-", "-i!"+member, "--", filename)
}

func icnsPNG(data []byte) []byte {
	if len(data) < 8 || string(data[:4]) != "icns" || int(binary.BigEndian.Uint32(data[4:8])) != len(data) {
		return nil
	}
	var best []byte
	bestPixels := 0
	for data = data[8:]; len(data) >= 8; {
		size := int(binary.BigEndian.Uint32(data[4:8]))
		if size < 8 || size > len(data) {
			return nil
		}
		candidate := data[8:size]
		if pixels := iconPNGPixels(candidate); pixels > bestPixels {
			if normalized := normalizeIconPNG(candidate); normalized != nil {
				best, bestPixels = normalized, pixels
			}
		}
		data = data[size:]
	}
	return best
}

func exeIcon(ctx context.Context, filename string) []byte {
	// RT_GROUP_ICON (14) assembles RT_ICON entries from the PE resource table into ICO.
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
		entry := ico[6+i*16 : 6+(i+1)*16]
		size := int(binary.LittleEndian.Uint32(entry[8:12]))
		offset := int(binary.LittleEndian.Uint32(entry[12:16]))
		if offset < 6+count*16 || offset > len(ico) || size <= 0 || size > len(ico)-offset {
			continue
		}
		width, height := int(entry[0]), int(entry[1])
		if width == 0 {
			width = 256
		}
		if height == 0 {
			height = 256
		}
		frames = append(frames, frame{entry, ico[offset : offset+size], width * height, int(binary.LittleEndian.Uint16(entry[6:8]))})
	}
	slices.SortStableFunc(frames, func(a, b frame) int {
		if a.pixels != b.pixels {
			return b.pixels - a.pixels
		}
		return b.bpp - a.bpp
	})
	for _, frame := range frames[:min(len(frames), 4)] {
		data := frame.data
		if !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
			// Legacy ICO frames are bitmaps. Wrap one frame for icotool to decode.
			single := []byte{0, 0, 1, 0, 1, 0}
			single = append(single, frame.entry...)
			binary.LittleEndian.PutUint32(single[18:22], 22)
			single = append(single, data...)
			data = desktopIconCommand(ctx, single, maxDesktopIconBytes, "icotool", "-x", "-o", "-", "-")
		}
		if result := normalizeIconPNG(data); result != nil {
			return result
		}
	}
	return nil
}

func iconPNGPixels(data []byte) int {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width > 1024 || cfg.Height > 1024 {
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
	if err := png.Encode(&out, img); err != nil {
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
