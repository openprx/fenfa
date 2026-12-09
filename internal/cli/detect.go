package cli

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/openprx/fenfa/internal/client"
)

type ArtifactSpec struct {
	FilePath      string `json:"file_path"`
	FileName      string `json:"file_name"`
	Platform      string `json:"platform"`
	Arch          string `json:"arch,omitempty"`
	InstallerType string `json:"installer_type,omitempty"`
	VariantID     string `json:"variant_id,omitempty"`
	DisplayName   string `json:"display_name,omitempty"`
	Identifier    string `json:"identifier,omitempty"`
	MinOS         string `json:"min_os,omitempty"`
	Version       string `json:"version,omitempty"`
	Build         int64  `json:"build,omitempty"`
	Channel       string `json:"channel,omitempty"`
	Changelog     string `json:"changelog,omitempty"`
	DetectedBy    string `json:"detected_by,omitempty"`
}

type ArtifactDetectionRule struct {
	Extension            string `json:"extension"`
	DefaultPlatform      string `json:"default_platform,omitempty"`
	PlatformFromFilename bool   `json:"platform_from_filename,omitempty"`
	InstallerType        string `json:"installer_type"`
	DefaultArch          string `json:"default_arch,omitempty"`
}

var (
	semverPattern       = regexp.MustCompile(`(?i)(?:^|[-_v\s])(\d+\.\d+\.\d+(?:-(?:alpha|beta|rc|canary|dev|nightly|pre|preview|snapshot)(?:[.-]?\d+)?)?)`)
	shortVerRegex       = regexp.MustCompile(`(?i)(?:^|[-_v\s])(\d+\.\d+)(?:[-_.\s]|$)`)
	SupportedExtensions = []string{".tar.gz", ".appimage", ".ipa", ".apk", ".dmg", ".pkg", ".exe", ".msi", ".deb", ".rpm", ".zip"}
	extRules            = map[string]ArtifactDetectionRule{
		".tar.gz":   {Extension: ".tar.gz", DefaultPlatform: "linux", PlatformFromFilename: true, InstallerType: "tar.gz"},
		".appimage": {Extension: ".appimage", DefaultPlatform: "linux", InstallerType: "appimage"},
		".ipa":      {Extension: ".ipa", DefaultPlatform: "ios", InstallerType: "ipa", DefaultArch: "arm64"},
		".apk":      {Extension: ".apk", DefaultPlatform: "android", InstallerType: "apk", DefaultArch: "arm64"},
		".dmg":      {Extension: ".dmg", DefaultPlatform: "macos", InstallerType: "dmg"},
		".pkg":      {Extension: ".pkg", DefaultPlatform: "macos", InstallerType: "pkg"},
		".exe":      {Extension: ".exe", DefaultPlatform: "windows", InstallerType: "exe"},
		".msi":      {Extension: ".msi", DefaultPlatform: "windows", InstallerType: "msi"},
		".deb":      {Extension: ".deb", DefaultPlatform: "linux", InstallerType: "deb"},
		".rpm":      {Extension: ".rpm", DefaultPlatform: "linux", InstallerType: "rpm"},
		".zip":      {Extension: ".zip", PlatformFromFilename: true, InstallerType: "zip"},
	}
	platformAliases = map[string]string{
		"ios": "ios", "iphone": "ios", "ipad": "ios", "iphoneos": "ios",
		"android": "android", "apk": "android", "macos": "macos", "mac": "macos", "darwin": "macos", "osx": "macos",
		"windows": "windows", "win": "windows", "win32": "windows", "win64": "windows", "linux": "linux",
	}
	archAliases = map[string]string{
		"arm64": "arm64", "aarch64": "arm64", "apple-silicon": "arm64", "apple_silicon": "arm64", "silicon": "arm64",
		"x86_64": "x86_64", "x64": "x86_64", "amd64": "x86_64", "intel": "x86_64", "win64": "x86_64",
		"universal": "universal", "fat": "universal", "all": "universal",
		"x86": "x86", "ia32": "x86", "i386": "x86", "386": "x86", "win32": "x86",
		"armv7": "armv7", "armhf": "armv7",
	}
)

func ArtifactDetectionRules() []ArtifactDetectionRule {
	rules := make([]ArtifactDetectionRule, 0, len(SupportedExtensions))
	for _, ext := range SupportedExtensions {
		rules = append(rules, extRules[ext])
	}
	return rules
}

func DetectFileExt(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, ext := range SupportedExtensions {
		if strings.HasSuffix(lower, ext) {
			return ext
		}
	}
	return strings.ToLower(filepath.Ext(lower))
}

func IsSupportedInstallerFile(name string) bool { _, ok := extRules[DetectFileExt(name)]; return ok }

func normalizeTokenHaystack(lower string) string {
	b := make([]byte, len(lower)+2)
	b[0], b[len(b)-1] = '_', '_'
	for i := 0; i < len(lower); i++ {
		if c := lower[i]; c == '-' || c == '.' || c == ' ' || c == '/' {
			b[i+1] = '_'
		} else {
			b[i+1] = c
		}
	}
	return string(b)
}

func matchTokenTable(padded string, groups []struct {
	val    string
	tokens []string
}) string {
	for _, g := range groups {
		for _, tok := range g.tokens {
			if strings.Contains(padded, tok) {
				return g.val
			}
		}
	}
	return ""
}

var (
	platformTokens = []struct {
		val    string
		tokens []string
	}{
		{"macos", []string{"_macos_", "_darwin_", "_osx_", "_mac_"}},
		{"windows", []string{"_windows_", "_win64_", "_win32_", "_win_"}},
		{"linux", []string{"_linux_", "_ubuntu_", "_debian_", "_fedora_"}},
		{"ios", []string{"_ios_", "_iphone_", "_ipad_"}},
		{"android", []string{"_android_"}},
	}
	archTokens = []struct {
		val    string
		tokens []string
	}{
		{"universal", []string{"_universal_"}},
		{"arm64", []string{"_arm64_", "_aarch64_", "_apple_silicon_", "_applesilicon_", "_arm64_v8a_"}},
		{"x86_64", []string{"_x86_64_", "_amd64_", "_x64_", "_intel_", "_win64_"}},
		{"armv7", []string{"_armeabi_v7a_", "_armv7_", "_armhf_"}},
		{"x86", []string{"_ia32_", "_i386_", "_win32_", "_x86_"}},
	}
)

func DetectArtifact(filePath string) ArtifactSpec {
	base := filepath.Base(filePath)
	ext := DetectFileExt(base)
	spec := ArtifactSpec{FilePath: filePath, FileName: base, DetectedBy: "filename"}
	if rule, ok := extRules[ext]; ok {
		spec.InstallerType = rule.InstallerType
		padded := normalizeTokenHaystack(strings.ToLower(base))
		if rule.PlatformFromFilename {
			spec.Platform = matchTokenTable(padded, platformTokens)
		}
		if spec.Platform == "" {
			spec.Platform = rule.DefaultPlatform
		}
		if ext == ".ipa" {
			spec.Arch = "arm64"
		} else if spec.Arch = matchTokenTable(padded, archTokens); spec.Arch == "" {
			spec.Arch = rule.DefaultArch
		}
	}
	stem := base
	if len(base) > len(ext) && strings.EqualFold(base[len(base)-len(ext):], ext) {
		stem = base[:len(base)-len(ext)]
	}
	if m := semverPattern.FindStringSubmatch(stem); len(m) > 1 {
		spec.Version = m[1]
	} else if m := shortVerRegex.FindStringSubmatch(stem); len(m) > 1 {
		spec.Version = m[1]
	}
	return spec
}

func ParseArtifactFlag(raw string) (ArtifactSpec, error) {
	eq := strings.Index(raw, "=")
	if eq <= 0 || strings.ContainsAny(raw[:eq], `/\`) {
		return DetectArtifact(raw), nil
	}
	lhs, path := strings.TrimSpace(raw[:eq]), strings.TrimSpace(raw[eq+1:])
	if path == "" {
		return ArtifactSpec{}, &UsageError{Code: "INVALID_ARTIFACT", Message: fmt.Sprintf("missing file path in --artifact %q", raw)}
	}
	spec := DetectArtifact(path)
	spec.DetectedBy = "explicit"
	parts := strings.Split(lhs, ":")
	if len(parts) > 3 {
		return ArtifactSpec{}, &UsageError{Code: "INVALID_ARTIFACT", Message: fmt.Sprintf("invalid artifact spec %q", raw)}
	}
	if spec.Platform = NormalizePlatform(parts[0]); spec.Platform == "" {
		return ArtifactSpec{}, &UsageError{Code: "INVALID_PLATFORM", Message: fmt.Sprintf("unsupported platform %q in --artifact %q", parts[0], raw)}
	}
	if len(parts) >= 2 && strings.TrimSpace(parts[1]) != "" {
		spec.Arch = NormalizeArch(parts[1])
	}
	if len(parts) == 3 && strings.TrimSpace(parts[2]) != "" {
		spec.InstallerType = strings.ToLower(strings.TrimSpace(parts[2]))
	}
	return spec, nil
}

func NormalizePlatform(raw string) string {
	return platformAliases[strings.ToLower(strings.TrimSpace(raw))]
}

func NormalizeArch(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if v, ok := archAliases[s]; ok {
		return v
	}
	return s
}

func MatchVariant(variants []client.Variant, spec ArtifactSpec) *client.Variant {
	wantPlat, wantArch, wantInst := NormalizePlatform(spec.Platform), NormalizeArch(spec.Arch), strings.ToLower(strings.TrimSpace(spec.InstallerType))
	var best *client.Variant
	bestScore := -1
	for i := range variants {
		v := &variants[i]
		vArch, vInst := NormalizeArch(v.Arch), strings.ToLower(strings.TrimSpace(v.InstallerType))
		if NormalizePlatform(v.Platform) != wantPlat ||
			(wantArch != "" && vArch != "" && wantArch != vArch) ||
			(wantInst != "" && vInst != "" && wantInst != vInst && wantPlat != "ios" && wantPlat != "android") {
			continue
		}
		score := 1
		if wantArch != "" && vArch == wantArch {
			score += 4
		} else if wantArch == "" && vArch == "" {
			score += 2
		}
		if wantInst != "" && vInst == wantInst {
			score += 2
		} else if wantInst == "" && vInst == "" {
			score += 1
		}
		if score > bestScore {
			bestScore, best = score, v
		}
	}
	return best
}

func DefaultVariantDisplayName(productName string, spec ArtifactSpec) string {
	platNames := map[string]string{"ios": "iOS", "android": "Android", "macos": "macOS", "windows": "Windows", "linux": "Linux"}
	parts := []string{firstNonEmpty(platNames[spec.Platform], spec.Platform)}
	switch {
	case spec.Arch == "arm64" && spec.Platform == "macos":
		parts = append(parts, "Apple Silicon")
	case spec.Arch == "arm64" && spec.Platform != "ios":
		parts = append(parts, "ARM64")
	case spec.Arch == "x86_64" && spec.Platform == "macos":
		parts = append(parts, "Intel")
	case spec.Arch == "x86_64":
		parts = append(parts, "x64")
	case spec.Arch == "universal":
		parts = append(parts, "Universal")
	case spec.Arch == "x86":
		parts = append(parts, "x86")
	}
	if spec.InstallerType != "" && spec.Platform == "linux" {
		parts = append(parts, strings.ToUpper(spec.InstallerType))
	}
	return strings.TrimSpace(productName + " " + strings.Join(parts, " "))
}
