package handlers

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"compress/zlib"
	"crypto/sha1"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/avast/apkparser"
	"github.com/gin-gonic/gin"
	"github.com/iineva/bom/pkg/asset"
	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
	_ "golang.org/x/image/webp"
	"howett.net/plist"
)

const (
	maxArchiveMemberBytes = 16 << 20
	maxIconDim            = 4096
)

var (
	reAPKLauncherIcon = regexp.MustCompile(`^res/(mipmap|drawable)[^/]*/(ic_?launcher(?:_round|_foreground|_monochrome)?|launcher|appicon|icon)[^/]*\.(png|webp|jpg|jpeg)$`)
	reAPKAnyResImg    = regexp.MustCompile(`^res/(mipmap|drawable)[^/]*/[^/]*\.(png|webp|jpg|jpeg)$`)
	reAPKAdaptiveXML  = regexp.MustCompile(`^res/(mipmap|drawable)-anydpi-v26/[^/]+\.xml$`)
	reAPKLauncherVec  = regexp.MustCompile(`^res/(mipmap|drawable)[^/]*/(ic_?launcher(?:_round|_foreground|_monochrome)?|launcher|appicon|icon)[^/]*\.xml$`)
	reAPKRootImg      = regexp.MustCompile(`^res/[^/]+\.(png|jpg|jpeg|webp)$`)
	reAPKAssetImg     = regexp.MustCompile(`^assets/.*/(ic_?launcher[^/]*|appicon[^/]*|icon[^/]*|logo[^/]*)\.(png|jpg|jpeg|webp)$`)
)

func ParseAppInfo() gin.HandlerFunc {
	return func(c *gin.Context) {
		file, err := c.FormFile("app_file")
		if err != nil {
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "missing app_file")
			return
		}
		var result gin.H
		switch strings.ToLower(filepath.Ext(file.Filename)) {
		case ".apk":
			if src, e := file.Open(); e != nil {
				err = e
			} else if tmp, e := os.CreateTemp("", "upload-*.apk"); e != nil {
				src.Close()
				err = e
			} else {
				path := tmp.Name()
				_, err = io.Copy(tmp, src)
				src.Close()
				tmp.Close()
				if err == nil {
					result, err = parseAPKFromPath(path, file.Filename, file.Size)
				}
				_ = os.Remove(path)
			}
		case ".ipa":
			if src, e := file.Open(); e != nil {
				err = e
			} else {
				defer src.Close()
				if zr, ze := zip.NewReader(src, file.Size); ze != nil {
					err = fmt.Errorf("failed to read IPA: %w", ze)
				} else {
					result, err = parseIPAFromZip(zr, file.Filename, file.Size)
				}
			}
		default:
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "unsupported file type, must be .apk or .ipa")
			return
		}
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "PARSE_ERROR", err.Error())
			return
		}
		okJSON(c, http.StatusOK, result)
	}
}

func readZipLimited(f *zip.File, maxSize int64) []byte {
	if f == nil || f.UncompressedSize64 > uint64(maxSize) {
		return nil
	}
	rc, err := f.Open()
	if err != nil {
		return nil
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, maxSize+1))
	if err != nil || int64(len(data)) > maxSize {
		return nil
	}
	return data
}

func indexZipFiles(files []*zip.File) map[string]*zip.File {
	idx := make(map[string]*zip.File, len(files))
	for _, f := range files {
		idx[f.Name] = f
	}
	return idx
}

func normResBase(ref string) string {
	s := strings.TrimPrefix(strings.TrimSpace(ref), "@")
	if i := strings.LastIndex(s, "/"); i >= 0 {
		s = s[i+1:]
	}
	if i := strings.LastIndex(s, "."); i >= 0 {
		s = s[:i]
	}
	return strings.ToLower(s)
}

func parseAPKFromPath(path, origFilename string, fileSize int64) (gin.H, error) {
	var buf bytes.Buffer
	enc := xml.NewEncoder(&buf)
	if zipErr, _, manErr := apkparser.ParseApk(path, enc); zipErr != nil {
		return nil, fmt.Errorf("failed to open APK: %w", zipErr)
	} else if manErr != nil {
		return nil, fmt.Errorf("failed to parse AndroidManifest.xml: %w", manErr)
	}
	_ = enc.Flush()

	var man struct {
		Package     string `xml:"package,attr"`
		VersionName string `xml:"versionName,attr"`
		VersionCode int    `xml:"versionCode,attr"`
		UsesSDK     struct {
			MinSDK    string `xml:"minSdkVersion,attr"`
			TargetSDK string `xml:"targetSdkVersion,attr"`
		} `xml:"uses-sdk"`
		Application struct {
			Label     string `xml:"label,attr"`
			Icon      string `xml:"icon,attr"`
			RoundIcon string `xml:"roundIcon,attr"`
		} `xml:"application"`
	}
	if err := xml.Unmarshal(buf.Bytes(), &man); err != nil {
		return nil, err
	}
	appLabel := man.Application.Label
	if appLabel == "" && man.Package != "" {
		parts := strings.Split(man.Package, ".")
		if last := parts[len(parts)-1]; last != "" {
			appLabel = strings.ToUpper(last[:1]) + last[1:]
		}
	}
	res := gin.H{"platform": "android", "package_name": man.Package, "version_name": man.VersionName, "version_code": man.VersionCode, "app_name": appLabel, "file_size": fileSize, "file_name": origFilename}
	if man.UsesSDK.MinSDK != "" {
		res["min_sdk"] = "Android " + man.UsesSDK.MinSDK
	}
	if man.UsesSDK.TargetSDK != "" {
		res["target_sdk"] = "Android " + man.UsesSDK.TargetSDK
	}
	if zr, err := zip.OpenReader(path); err == nil {
		defer zr.Close()
		idx := indexZipFiles(zr.File)
		var table *apkparser.ResourceTable
		if t, err := apkparser.ParseResourceTable(bytes.NewReader(readZipLimited(idx["resources.arsc"], maxArchiveMemberBytes))); err == nil {
			table = t
		}
		iconRef := coalesceFirstNonEmpty(man.Application.Icon, man.Application.RoundIcon)
		if icon := coalesceFirstNonEmpty(extractAPKIconByRef(&zr.Reader, idx, table, iconRef), extractAPKIconHeuristicFromReader(&zr.Reader, idx, table)); icon != "" {
			res["icon_base64"] = icon
		}
	}
	return res, nil
}

func findBestAPKResImg(zr *zip.Reader, base string) *zip.File {
	var best *zip.File
	for _, f := range zr.File {
		low := strings.ToLower(f.Name)
		if !strings.HasPrefix(low, "res/mipmap") && !strings.HasPrefix(low, "res/drawable") {
			continue
		}
		file := filepath.Base(low)
		ext := filepath.Ext(file)
		if strings.TrimSuffix(file, ext) == base && (ext == ".png" || ext == ".webp" || ext == ".jpg" || ext == ".jpeg") && (best == nil || f.UncompressedSize64 > best.UncompressedSize64) {
			best = f
		}
	}
	return best
}

func extractAPKIconByRef(zr *zip.Reader, idx map[string]*zip.File, table *apkparser.ResourceTable, iconRef string) string {
	// The manifest parser resolves the icon to a file such as res/BW.xml. With
	// shortened resource names (aapt2 --shorten-resource-paths) that path is the
	// only way to find it.
	if f := idx[iconRef]; f != nil && strings.HasPrefix(iconRef, "res/") {
		if !strings.HasSuffix(strings.ToLower(iconRef), ".xml") {
			if s := imageToBase64(readZipLimited(f, maxArchiveMemberBytes)); s != "" {
				return s
			}
		} else if img := loadDrawableImage(zr, table, iconRef, 512, 0); img != nil {
			return encodePNGDataURL(img)
		}
	}
	base := normResBase(iconRef)
	if base == "" {
		return ""
	}
	if s := imageToBase64(readZipLimited(findBestAPKResImg(zr, base), maxArchiveMemberBytes)); s != "" {
		return s
	}
	return extractAPKIconFromAdaptiveXML(zr, idx, table, base)
}

// apkXML returns f as text XML. Built APKs store compiled XML, which is decoded
// with the resource table: references then read as res/ paths and colors as
// decimal ARGB.
func apkXML(f *zip.File, table *apkparser.ResourceTable) []byte {
	data := readZipLimited(f, maxArchiveMemberBytes)
	if len(data) < 2 || data[0] != 0x03 || data[1] != 0x00 {
		return data
	}
	var buf bytes.Buffer
	enc := xml.NewEncoder(&buf)
	if apkparser.ParseXml(bytes.NewReader(data), enc, table) != nil || enc.Flush() != nil {
		return nil
	}
	return buf.Bytes()
}

func extractAPKIconHeuristic(apkPath string) string {
	zr, err := zip.OpenReader(apkPath)
	if err != nil {
		return ""
	}
	defer zr.Close()
	return extractAPKIconHeuristicFromReader(&zr.Reader, indexZipFiles(zr.File), nil)
}

func bestSquareIconCandidate(files []*zip.File, re *regexp.Regexp, skipNinePatch bool) *zip.File {
	bestScore := -1.0
	var best *zip.File
	for _, f := range files {
		name := strings.ToLower(f.Name)
		if !re.MatchString(name) || (skipNinePatch && strings.HasSuffix(name, ".9.png")) || f.UncompressedSize64 > maxArchiveMemberBytes {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		cfg, _, err := image.DecodeConfig(io.LimitReader(rc, 64<<10))
		rc.Close()
		if err != nil || cfg.Width < 96 || cfg.Height < 96 || cfg.Width > maxIconDim || cfg.Height > maxIconDim {
			continue
		}
		score := float64(min(cfg.Width, cfg.Height))/float64(max(cfg.Width, cfg.Height))*0.7 + (1.0-math.Min(1.0, math.Abs(float64(max(cfg.Width, cfg.Height)-512))/512.0))*0.3
		if score > bestScore {
			bestScore, best = score, f
		}
	}
	return best
}

func extractAPKIconHeuristicFromReader(zr *zip.Reader, idx map[string]*zip.File, table *apkparser.ResourceTable) string {
	var bestLauncher, bestAny *zip.File
	for _, f := range zr.File {
		low := strings.ToLower(f.Name)
		if reAPKLauncherIcon.MatchString(low) && (bestLauncher == nil || f.UncompressedSize64 > bestLauncher.UncompressedSize64) {
			bestLauncher = f
		} else if bestLauncher == nil && reAPKAnyResImg.MatchString(low) && (bestAny == nil || f.UncompressedSize64 > bestAny.UncompressedSize64) {
			bestAny = f
		}
	}
	if best := bestLauncher; best != nil {
		return imageToBase64(readZipLimited(best, maxArchiveMemberBytes))
	}
	if bestAny != nil {
		return imageToBase64(readZipLimited(bestAny, maxArchiveMemberBytes))
	}
	for _, f := range zr.File {
		low := strings.ToLower(f.Name)
		if reAPKAdaptiveXML.MatchString(low) && bytes.Contains(apkXML(f, table), []byte("<adaptive-icon")) {
			if s := extractAPKIconFromAdaptiveXML(zr, idx, table, strings.TrimSuffix(filepath.Base(low), filepath.Ext(low))); s != "" {
				return s
			}
		}
		if reAPKLauncherVec.MatchString(low) {
			if data := apkXML(f, table); bytes.Contains(data, []byte("<vector")) {
				if img := renderVectorDrawableToImage(data, 512); img != nil {
					return encodePNGDataURL(img)
				}
			}
		}
	}
	if f := bestSquareIconCandidate(zr.File, reAPKRootImg, true); f != nil {
		return imageToBase64(readZipLimited(f, maxArchiveMemberBytes))
	}
	if f := bestSquareIconCandidate(zr.File, reAPKAssetImg, false); f != nil {
		return imageToBase64(readZipLimited(f, maxArchiveMemberBytes))
	}
	return ""
}

func parseIPAFromPath(path, origFilename string, fileSize int64) (gin.H, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read IPA: %w", err)
	}
	defer zr.Close()
	return parseIPAFromZip(&zr.Reader, origFilename, fileSize)
}

type ipaInfoPlist struct {
	BundleID    string `plist:"CFBundleIdentifier"`
	Version     string `plist:"CFBundleShortVersionString"`
	Build       string `plist:"CFBundleVersion"`
	DisplayName string `plist:"CFBundleDisplayName"`
	Name        string `plist:"CFBundleName"`
	MinOS       string `plist:"MinimumOSVersion"`
	IconName    string `plist:"CFBundleIconName"`
	Icons       struct {
		Primary struct {
			Name  string   `plist:"CFBundleIconName"`
			Files []string `plist:"CFBundleIconFiles"`
		} `plist:"CFBundlePrimaryIcon"`
	} `plist:"CFBundleIcons"`
}

func parseIPAFromZip(zr *zip.Reader, origFilename string, fileSize int64) (gin.H, error) {
	idx := indexZipFiles(zr.File)
	var plistFile *zip.File
	var appDir string
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "Payload/") && strings.HasSuffix(f.Name, ".app/Info.plist") && strings.Count(f.Name, "/") == 2 {
			plistFile, appDir = f, filepath.Dir(f.Name)
			break
		}
	}
	if plistFile == nil {
		return nil, fmt.Errorf("Info.plist not found")
	}
	plistData := readZipLimited(plistFile, maxArchiveMemberBytes)
	if plistData == nil {
		return nil, fmt.Errorf("Info.plist too large or unreadable")
	}
	var info ipaInfoPlist
	if _, err := plist.Unmarshal(plistData, &info); err != nil {
		return nil, fmt.Errorf("failed to parse Info.plist: %w", err)
	}
	res := gin.H{
		"platform": "ios", "bundle_id": info.BundleID, "version": info.Version, "build": info.Build,
		"app_name": coalesceFirstNonEmpty(info.DisplayName, info.Name), "min_os": "iOS " + info.MinOS,
		"file_size": fileSize, "file_name": origFilename,
	}
	if icon := coalesceFirstNonEmpty(extractIPAIconFromAssetsCar(idx, appDir, info), extractIPAIcon(zr, idx, appDir, info)); icon != "" {
		res["icon_base64"] = icon
	}
	if prof := parseMobileProvisionRaw(readZipLimited(idx[appDir+"/embedded.mobileprovision"], maxArchiveMemberBytes)); prof != nil {
		res["provisioning_profile"] = prof.toGinH()
	}
	return res, nil
}

func strFromMap(m map[string]any, key string) string { s, _ := m[key].(string); return s }

func extractAPKIconFromAdaptiveXML(zr *zip.Reader, idx map[string]*zip.File, table *apkparser.ResourceTable, base string) string {
	var xmlData []byte
	for _, d := range []string{"mipmap-anydpi-v26", "drawable-anydpi-v26", "mipmap-anydpi", "drawable-anydpi"} {
		if xmlData = apkXML(idx["res/"+d+"/"+base+".xml"], table); len(xmlData) > 0 {
			break
		}
	}
	if img := adaptiveIconImage(zr, table, xmlData, 512, 0); img != nil {
		return encodePNGDataURL(img)
	}
	return ""
}

// adaptiveIconImage composites an <adaptive-icon>'s background and foreground
// and crops to the 72x72dp middle of the 108x108dp layers that launchers show.
func adaptiveIconImage(zr *zip.Reader, table *apkparser.ResourceTable, xmlData []byte, outSize, depth int) image.Image {
	var ai struct {
		Background struct {
			Drawable string `xml:"drawable,attr"`
		} `xml:"background"`
		Foreground struct {
			Drawable string `xml:"drawable,attr"`
		} `xml:"foreground"`
	}
	if len(xmlData) == 0 || xml.Unmarshal(xmlData, &ai) != nil {
		return nil
	}
	bgVal, bgRef := strings.TrimSpace(ai.Background.Drawable), ""
	var bgFill *image.Uniform
	if hexCol, a := parseAndroidColor(bgVal); len(hexCol) != 7 {
		bgRef = bgVal
	} else {
		r, _ := strconv.ParseUint(hexCol[1:3], 16, 8)
		g, _ := strconv.ParseUint(hexCol[3:5], 16, 8)
		b, _ := strconv.ParseUint(hexCol[5:7], 16, 8)
		bgFill = &image.Uniform{C: color.NRGBA{R: uint8(r), G: uint8(g), B: uint8(b), A: uint8(a*255 + 0.5)}}
	}
	full := outSize * 3 / 2
	bgImg, fgImg := loadDrawableImage(zr, table, bgRef, full, depth), loadDrawableImage(zr, table, ai.Foreground.Drawable, full, depth)
	if fgImg == nil && bgImg == nil && bgFill == nil {
		return nil
	}
	canvas := image.NewRGBA(image.Rect(0, 0, full, full))
	if bgFill != nil {
		draw.Draw(canvas, canvas.Bounds(), bgFill, image.Point{}, draw.Src)
	}
	for _, img := range []image.Image{bgImg, fgImg} {
		if img != nil {
			draw.Draw(canvas, canvas.Bounds(), scaleImageToFit(img, full), image.Point{}, draw.Over)
		}
	}
	m := (full - outSize) / 2
	return canvas.SubImage(image.Rect(m, m, m+outSize, m+outSize))
}

// loadDrawableImage loads a drawable by reference (@mipmap/name) or by the
// res/ path compiled XML resolves it to.
func loadDrawableImage(zr *zip.Reader, table *apkparser.ResourceTable, ref string, size, depth int) image.Image {
	base := normResBase(ref)
	if depth > 2 || base == "" {
		return nil
	}
	var xmls []*zip.File
	if strings.HasPrefix(ref, "res/") {
		for _, f := range zr.File {
			if f.Name != ref {
				continue
			}
			if !strings.HasSuffix(strings.ToLower(ref), ".xml") {
				return decodeDrawable(readZipLimited(f, maxArchiveMemberBytes), size)
			}
			xmls = append(xmls, f)
		}
	} else {
		if img := decodeDrawable(readZipLimited(findBestAPKResImg(zr, base), maxArchiveMemberBytes), size); img != nil {
			return img
		}
		for _, f := range zr.File {
			if low := strings.ToLower(f.Name); (strings.HasPrefix(low, "res/mipmap") || strings.HasPrefix(low, "res/drawable")) && strings.HasSuffix(low, "/"+base+".xml") {
				xmls = append(xmls, f)
			}
		}
	}
	for _, f := range xmls {
		data := apkXML(f, table)
		if bytes.Contains(data, []byte("<adaptive-icon")) {
			if img := adaptiveIconImage(zr, table, data, size, depth+1); img != nil {
				return img
			}
		}
		if bytes.Contains(data, []byte("<vector")) {
			if img := renderVectorDrawableToImage(data, size); img != nil {
				return img
			}
		}
		for dec := xml.NewDecoder(bytes.NewReader(data)); ; {
			tok, err := dec.Token()
			if err != nil {
				break
			}
			if t, ok := tok.(xml.StartElement); ok {
				for _, a := range t.Attr {
					if (a.Name.Local == "src" || a.Name.Local == "drawable") && (strings.HasPrefix(a.Value, "@") || strings.HasPrefix(a.Value, "res/")) {
						if img := loadDrawableImage(zr, table, a.Value, size, depth+1); img != nil {
							return img
						}
					}
				}
			}
		}
	}
	return nil
}

func decodeDrawable(b []byte, size int) image.Image {
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(b)); err == nil && cfg.Width <= maxIconDim && cfg.Height <= maxIconDim {
		if img, _, err := image.Decode(bytes.NewReader(b)); err == nil {
			return scaleImageToFit(img, size)
		}
	}
	return nil
}

func renderVectorDrawableToImage(xmlData []byte, size int) image.Image {
	svg, ok := vectorDrawableToSVG(xmlData)
	if !ok {
		return nil
	}
	icon, err := oksvg.ReadIconStream(strings.NewReader(svg))
	if err != nil {
		return nil
	}
	icon.SetTarget(0, 0, float64(size), float64(size))
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	icon.Draw(rasterx.NewDasher(size, size, rasterx.NewScannerGV(size, size, img, img.Bounds())), 1.0)
	return img
}

func encodePNGDataURL(img image.Image) string {
	var out bytes.Buffer
	if png.Encode(&out, img) != nil {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(out.Bytes())
}

func scaleImageToFit(src image.Image, size int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	if src == nil || size <= 0 {
		return dst
	}
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw == 0 || sh == 0 {
		return dst
	}
	s := min(float64(size)/float64(sw), float64(size)/float64(sh))
	nw, nh := max(1, int(float64(sw)*s+0.5)), max(1, int(float64(sh)*s+0.5))
	offX, offY := (size-nw)/2, (size-nh)/2
	for y := 0; y < nh; y++ {
		for x := 0; x < nw; x++ {
			dst.Set(offX+x, offY+y, src.At(sb.Min.X+x*sw/nw, sb.Min.Y+y*sh/nh))
		}
	}
	return dst
}

type vectorPathXML struct {
	D           string `xml:"pathData,attr"`
	Fill        string `xml:"fillColor,attr"`
	FillAlpha   string `xml:"fillAlpha,attr"`
	Stroke      string `xml:"strokeColor,attr"`
	StrokeW     string `xml:"strokeWidth,attr"`
	StrokeAlpha string `xml:"strokeAlpha,attr"`
	FillType    string `xml:"fillType,attr"`
}
type vectorGroupXML struct {
	Paths  []vectorPathXML  `xml:"path"`
	Groups []vectorGroupXML `xml:"group"`
}

func collectVectorPaths(dst *[]vectorPathXML, ps []vectorPathXML, gs []vectorGroupXML) {
	for _, p := range ps {
		if p.D != "" {
			*dst = append(*dst, p)
		}
	}
	for _, g := range gs {
		collectVectorPaths(dst, g.Paths, g.Groups)
	}
}

func vectorDrawableToSVG(xmlData []byte) (string, bool) {
	var v struct {
		ViewportW float64          `xml:"viewportWidth,attr"`
		ViewportH float64          `xml:"viewportHeight,attr"`
		Paths     []vectorPathXML  `xml:"path"`
		Groups    []vectorGroupXML `xml:"group"`
	}
	if xml.Unmarshal(xmlData, &v) != nil {
		return "", false
	}
	if v.ViewportW <= 0 {
		v.ViewportW = 24
	}
	if v.ViewportH <= 0 {
		v.ViewportH = 24
	}
	var paths []vectorPathXML
	collectVectorPaths(&paths, v.Paths, v.Groups)
	if len(paths) == 0 {
		return "", false
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %g %g">`, v.ViewportW, v.ViewportH)
	for _, p := range paths {
		fill, fa := parseAndroidColor(p.Fill)
		if f, err := strconv.ParseFloat(p.FillAlpha, 64); err == nil {
			fa *= f
		}
		stroke, sa := parseAndroidColor(p.Stroke)
		if f, err := strconv.ParseFloat(p.StrokeAlpha, 64); err == nil {
			sa *= f
		}
		fmt.Fprintf(&b, `<path d="%s" fill="%s"`, xmlEscapeText(p.D), coalesceFirstNonEmpty(fill, "#000"))
		if fill != "" && fa < 1 {
			fmt.Fprintf(&b, ` fill-opacity="%0.3f"`, fa)
		}
		if stroke != "" {
			fmt.Fprintf(&b, ` stroke="%s"`, stroke)
		}
		if p.StrokeW != "" {
			fmt.Fprintf(&b, ` stroke-width="%s"`, xmlEscapeText(p.StrokeW))
		}
		if sa < 1 {
			fmt.Fprintf(&b, ` stroke-opacity="%0.3f"`, sa)
		}
		if strings.EqualFold(p.FillType, "evenOdd") || p.FillType == "1" {
			b.WriteString(` fill-rule="evenodd"`)
		}
		b.WriteString("/>")
	}
	b.WriteString("</svg>")
	return b.String(), true
}

// parseAndroidColor reads #RRGGBB, #AARRGGBB (or 0x...), or the signed
// decimal ARGB that compiled XML uses, as "#rrggbb" and an alpha in 0..1.
func parseAndroidColor(s string) (string, float64) {
	s = strings.ToLower(strings.TrimSpace(s))
	hex := strings.TrimPrefix(strings.TrimPrefix(s, "#"), "0x")
	var v uint64
	if hex != s && (len(hex) == 6 || len(hex) == 8) {
		n, err := strconv.ParseUint(hex, 16, 32)
		if err != nil {
			return "", 1
		}
		if v = n; len(hex) == 6 {
			v |= 0xff000000
		}
	} else if n, err := strconv.ParseInt(s, 10, 64); err == nil && hex == s {
		v = uint64(uint32(n))
	} else {
		return "", 1
	}
	return fmt.Sprintf("#%06x", v&0xffffff), float64(v>>24) / 255.0
}

func extractIPAIcon(zr *zip.Reader, idx map[string]*zip.File, appDir string, info ipaInfoPlist) string {
	var names []string
	for _, n := range info.Icons.Primary.Files {
		names = append(names, n+".png", n+"@2x.png", n+"@3x.png")
	}
	for _, n := range append(names, "AppIcon60x60@3x.png", "AppIcon60x60@2x.png", "AppIcon76x76@2x.png") {
		if s := imageToBase64(readZipLimited(idx[appDir+"/"+n], maxArchiveMemberBytes)); s != "" {
			return s
		}
	}
	var cands []*zip.File
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, appDir+"/") && strings.HasSuffix(strings.ToLower(f.Name), ".png") {
			if low := strings.ToLower(filepath.Base(f.Name)); strings.Contains(low, "appicon") || strings.HasPrefix(low, "icon") {
				cands = append(cands, f)
			}
		}
	}
	sort.Slice(cands, func(i, j int) bool { return len(cands[i].Name) < len(cands[j].Name) })
	for _, f := range cands {
		if s := imageToBase64(readZipLimited(f, maxArchiveMemberBytes)); s != "" {
			return s
		}
	}
	return ""
}

func extractIPAIconFromAssetsCar(idx map[string]*zip.File, appDir string, info ipaInfoPlist) string {
	data := readZipLimited(idx[appDir+"/Assets.car"], maxArchiveMemberBytes)
	if len(data) == 0 {
		return ""
	}
	ac, err := asset.NewWithReadSeeker(bytes.NewReader(data))
	if err != nil {
		return ""
	}
	cands := []string{info.IconName, info.Icons.Primary.Name}
	for _, s := range info.Icons.Primary.Files {
		cands = append(cands, strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(s, ".png"), "@2x"), "@3x"))
	}
	seen := map[string]struct{}{}
	for _, name := range append(cands, "AppIcon", "App-Icon", "AppIcon60x60", "AppIcon76x76", "AppIcon83.5x83.5") {
		if name = strings.TrimSpace(name); name != "" {
			if _, ok := seen[name]; !ok {
				seen[name] = struct{}{}
				if img, err := ac.Image(name); err == nil && img != nil {
					if s := encodePNGDataURL(img); s != "" {
						return s
					}
				}
			}
		}
	}
	return ""
}

// imageToBase64 returns b as a PNG data URL, or "" when it does not decode:
// a browser could not show it either. PNGs are kept as is; Apple's CgBI PNGs
// and other formats are re-encoded.
func imageToBase64(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	if isCgBI(b) {
		if img := decodeCgBI(b); img != nil {
			return encodePNGDataURL(img)
		}
		return ""
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxIconDim || cfg.Height > maxIconDim {
		return ""
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return ""
	}
	if format == "png" {
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b)
	}
	return encodePNGDataURL(img)
}

const pngSignature = "\x89PNG\r\n\x1a\n"

// isCgBI reports whether b is an Xcode-optimized PNG, whose first chunk is CgBI.
func isCgBI(b []byte) bool {
	return len(b) > 16 && string(b[:8]) == pngSignature && string(b[12:16]) == "CgBI"
}

// decodeCgBI decodes an Xcode-optimized PNG: image data compressed as raw
// deflate without a zlib header, and pixels stored as premultiplied BGRA. It
// rewrites the file as a standard PNG, decodes it, and swaps the channels back.
func decodeCgBI(b []byte) image.Image {
	var out, idat bytes.Buffer
	out.WriteString(pngSignature)
	chunk := func(typ string, data []byte) {
		var hdr [8]byte
		binary.BigEndian.PutUint32(hdr[:4], uint32(len(data)))
		copy(hdr[4:], typ)
		out.Write(hdr[:])
		out.Write(data)
		crc := crc32.NewIEEE()
		crc.Write(hdr[4:])
		crc.Write(data)
		out.Write(binary.BigEndian.AppendUint32(nil, crc.Sum32()))
	}
	limit := int64(0)
	for p := len(pngSignature); p+12 <= len(b); {
		n := int(binary.BigEndian.Uint32(b[p:]))
		if n < 0 || n > len(b)-p-12 {
			return nil
		}
		typ, data := string(b[p+4:p+8]), b[p+8:p+8+n]
		p += 12 + n
		switch typ {
		case "CgBI":
		case "IHDR":
			if n < 8 {
				return nil
			}
			w, h := int64(binary.BigEndian.Uint32(data)), int64(binary.BigEndian.Uint32(data[4:]))
			if w <= 0 || h <= 0 || w > maxIconDim || h > maxIconDim {
				return nil
			}
			limit = (w*8 + 1) * h
			chunk(typ, data)
		case "IDAT":
			idat.Write(data)
		case "IEND":
			raw, err := io.ReadAll(io.LimitReader(flate.NewReader(&idat), limit+1))
			if err != nil || int64(len(raw)) > limit {
				return nil
			}
			var z bytes.Buffer
			zw := zlib.NewWriter(&z)
			if _, err := zw.Write(raw); err != nil || zw.Close() != nil {
				return nil
			}
			chunk("IDAT", z.Bytes())
			chunk("IEND", nil)
			img, err := png.Decode(&out)
			if err != nil {
				return nil
			}
			switch m := img.(type) {
			case *image.NRGBA: // premultiplied BGRA, so the result is an RGBA
				rgba := image.NewRGBA(m.Rect)
				for i := 0; i+3 < len(m.Pix); i += 4 {
					rgba.Pix[i], rgba.Pix[i+1], rgba.Pix[i+2], rgba.Pix[i+3] = m.Pix[i+2], m.Pix[i+1], m.Pix[i], m.Pix[i+3]
				}
				return rgba
			case *image.RGBA: // opaque BGR
				for i := 0; i+3 < len(m.Pix); i += 4 {
					m.Pix[i], m.Pix[i+2] = m.Pix[i+2], m.Pix[i]
				}
				return m
			}
			return nil
		default:
			chunk(typ, data)
		}
	}
	return nil
}

type parsedProvision struct {
	UUID, Name, AppIDName, AppIDPrefix, TeamID, TeamName, BundleID, Platform, ProfileType string
	ProvisionsAllDevices                                                                  bool
	CreationDate, ExpirationDate                                                          time.Time
	Entitlements                                                                          map[string]any
	ProvisionedDevices                                                                    []string
	Certificates                                                                          []CertificateInfo
}

type rawProvisionPlist struct {
	UUID                  string         `plist:"UUID"`
	Name                  string         `plist:"Name"`
	AppIDName             string         `plist:"AppIDName"`
	AppIDPrefix           []string       `plist:"ApplicationIdentifierPrefix"`
	TeamID                []string       `plist:"TeamIdentifier"`
	TeamName              string         `plist:"TeamName"`
	Platform              []string       `plist:"Platform"`
	ProvisionsAllDevices  bool           `plist:"ProvisionsAllDevices"`
	CreationDate          time.Time      `plist:"CreationDate"`
	ExpirationDate        time.Time      `plist:"ExpirationDate"`
	Entitlements          map[string]any `plist:"Entitlements"`
	ProvisionedDevices    []string       `plist:"ProvisionedDevices"`
	DeveloperCertificates [][]byte       `plist:"DeveloperCertificates"`
}

func parseMobileProvisionRaw(raw []byte) *parsedProvision {
	plistData := extractPlistFromCMS(raw)
	if plistData == nil {
		return nil
	}
	var r rawProvisionPlist
	if _, err := plist.Unmarshal(plistData, &r); err != nil {
		return nil
	}
	p := &parsedProvision{
		UUID: r.UUID, Name: r.Name, AppIDName: r.AppIDName, TeamName: r.TeamName,
		Platform: strings.Join(r.Platform, ", "), ProvisionsAllDevices: r.ProvisionsAllDevices,
		CreationDate: r.CreationDate, ExpirationDate: r.ExpirationDate, Entitlements: r.Entitlements,
		ProvisionedDevices: r.ProvisionedDevices,
		ProfileType:        determineProfileTypeTyped(r.ProvisionsAllDevices, r.Entitlements, len(r.ProvisionedDevices)),
	}
	if len(r.TeamID) > 0 {
		p.TeamID = r.TeamID[0]
	}
	if len(r.AppIDPrefix) > 0 {
		p.AppIDPrefix = r.AppIDPrefix[0]
	}
	if appID, ok := r.Entitlements["application-identifier"].(string); ok {
		_, p.BundleID, _ = strings.Cut(appID, ".")
	}
	for _, der := range r.DeveloperCertificates {
		if cert, err := x509.ParseCertificate(der); err == nil {
			p.Certificates = append(p.Certificates, CertificateInfo{
				Name: cert.Subject.CommonName, SerialNumber: cert.SerialNumber.Text(16),
				SHA1: fmt.Sprintf("%X", sha1.Sum(der)), CreationDate: cert.NotBefore.Format(time.RFC3339), ExpiryDate: cert.NotAfter.Format(time.RFC3339),
			})
		}
	}
	return p
}

func (p *parsedProvision) toGinH() gin.H {
	res := gin.H{"profile_type": p.ProfileType, "provisions_all_devices": p.ProvisionsAllDevices}
	for k, v := range map[string]string{"uuid": p.UUID, "name": p.Name, "app_id_name": p.AppIDName, "team_name": p.TeamName, "team_id": p.TeamID, "app_id_prefix": p.AppIDPrefix, "platform": p.Platform, "bundle_id": p.BundleID} {
		if v != "" {
			res[k] = v
		}
	}
	if !p.CreationDate.IsZero() {
		res["creation_date"] = p.CreationDate
	}
	if !p.ExpirationDate.IsZero() {
		res["expiration_date"] = p.ExpirationDate
	}
	if p.Entitlements != nil {
		res["entitlements"] = p.Entitlements
	}
	if len(p.ProvisionedDevices) > 0 {
		res["provisioned_devices"], res["device_count"] = p.ProvisionedDevices, len(p.ProvisionedDevices)
	}
	if len(p.Certificates) > 0 {
		res["certificates"] = p.Certificates
	}
	return res
}

func extractPlistFromCMS(data []byte) []byte {
	start := bytes.Index(data, []byte("<?xml"))
	if start < 0 {
		return nil
	}
	if end := bytes.Index(data[start:], []byte("</plist>")); end >= 0 {
		return data[start : start+end+len("</plist>")]
	}
	return nil
}

func determineProfileTypeTyped(allDev bool, ent map[string]any, devCount int) string {
	switch {
	case allDev:
		return "enterprise"
	case func() bool { v, _ := ent["get-task-allow"].(bool); return v }():
		return "development"
	case devCount > 0:
		return "ad-hoc"
	case func() bool { v, _ := ent["beta-reports-active"].(bool); return v }():
		return "app-store"
	default:
		return "distribution"
	}
}

func determineProfileType(m map[string]any) string {
	allDev, _ := m["ProvisionsAllDevices"].(bool)
	ent, _ := m["Entitlements"].(map[string]any)
	devs, _ := m["ProvisionedDevices"].([]any)
	return determineProfileTypeTyped(allDev, ent, len(devs))
}

type CertificateInfo struct {
	Name         string `json:"name"`
	SerialNumber string `json:"serial_number"`
	SHA1         string `json:"sha1"`
	CreationDate string `json:"creation_date"`
	ExpiryDate   string `json:"expiry_date"`
}
