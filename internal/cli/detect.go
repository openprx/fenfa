package cli

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/openprx/fenfa/internal/client"
)

// ArtifactSpec describes a build artifact to upload and its inferred or explicit target variant metadata.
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

var (
	semverPattern = regexp.MustCompile(`(?i)(?:^|[-_v\s])(\d+\.\d+\.\d+(?:-(?:alpha|beta|rc|canary|dev|nightly|pre|preview|snapshot)(?:[.-]?\d+)?)?)`)
	shortVerRegex = regexp.MustCompile(`(?i)(?:^|[-_v\s])(\d+\.\d+)(?:[-_.\s]|$)`)
)

// SupportedExtensions lists all installer extensions accepted by Fenfa.
var SupportedExtensions = []string{
	".tar.gz",
	".appimage",
	".ipa",
	".apk",
	".dmg",
	".pkg",
	".exe",
	".msi",
	".deb",
	".rpm",
	".zip",
}

// ArtifactDetectionRule describes how a supported file extension maps to platform and installer type.
type ArtifactDetectionRule struct {
	Extension            string `json:"extension"`
	DefaultPlatform      string `json:"default_platform,omitempty"`
	PlatformFromFilename bool   `json:"platform_from_filename,omitempty"`
	InstallerType        string `json:"installer_type"`
	DefaultArch          string `json:"default_arch,omitempty"`
}

// ArtifactDetectionRules returns the typed detection rules derived from SupportedExtensions and DetectArtifact.
func ArtifactDetectionRules() []ArtifactDetectionRule {
	rules := make([]ArtifactDetectionRule, 0, len(SupportedExtensions))
	for _, ext := range SupportedExtensions {
		sample := DetectArtifact("app" + ext)
		rules = append(rules, ArtifactDetectionRule{
			Extension:            ext,
			DefaultPlatform:      sample.Platform,
			PlatformFromFilename: ext == ".tar.gz" || ext == ".zip",
			InstallerType:        sample.InstallerType,
			DefaultArch:          sample.Arch,
		})
	}
	return rules
}

// DetectFileExt matches Fenfa server's extension detection rules.
func DetectFileExt(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, ext := range SupportedExtensions {
		if strings.HasSuffix(lower, ext) {
			return ext
		}
	}
	return strings.ToLower(filepath.Ext(lower))
}

// IsSupportedInstallerFile returns true if the filename has an extension Fenfa accepts.
func IsSupportedInstallerFile(name string) bool {
	ext := DetectFileExt(name)
	for _, candidate := range SupportedExtensions {
		if ext == candidate {
			return true
		}
	}
	return false
}

// DetectArtifact infers platform, arch, installer type, and best-effort version from a file path.
func DetectArtifact(filePath string) ArtifactSpec {
	base := filepath.Base(filePath)
	lower := strings.ToLower(base)
	ext := DetectFileExt(base)

	spec := ArtifactSpec{
		FilePath:   filePath,
		FileName:   base,
		DetectedBy: "filename",
	}

	switch ext {
	case ".ipa":
		spec.Platform = "ios"
		spec.InstallerType = "ipa"
		spec.Arch = "arm64"
	case ".apk":
		spec.Platform = "android"
		spec.InstallerType = "apk"
		spec.Arch = detectArchFromName(lower)
		if spec.Arch == "" {
			spec.Arch = "arm64"
		}
	case ".dmg":
		spec.Platform = "macos"
		spec.InstallerType = "dmg"
		spec.Arch = detectArchFromName(lower)
	case ".pkg":
		spec.Platform = "macos"
		spec.InstallerType = "pkg"
		spec.Arch = detectArchFromName(lower)
	case ".exe":
		spec.Platform = "windows"
		spec.InstallerType = "exe"
		spec.Arch = detectArchFromName(lower)
	case ".msi":
		spec.Platform = "windows"
		spec.InstallerType = "msi"
		spec.Arch = detectArchFromName(lower)
	case ".appimage":
		spec.Platform = "linux"
		spec.InstallerType = "appimage"
		spec.Arch = detectArchFromName(lower)
	case ".deb":
		spec.Platform = "linux"
		spec.InstallerType = "deb"
		spec.Arch = detectArchFromName(lower)
	case ".rpm":
		spec.Platform = "linux"
		spec.InstallerType = "rpm"
		spec.Arch = detectArchFromName(lower)
	case ".tar.gz":
		spec.Platform = detectPlatformFromName(lower)
		if spec.Platform == "" {
			spec.Platform = "linux"
		}
		spec.InstallerType = "tar.gz"
		spec.Arch = detectArchFromName(lower)
	case ".zip":
		spec.Platform = detectPlatformFromName(lower)
		spec.InstallerType = "zip"
		spec.Arch = detectArchFromName(lower)
	}

	if v := detectVersionFromName(strings.TrimSuffix(base, ext)); v != "" {
		spec.Version = v
	}

	return spec
}

// ParseArtifactFlag parses explicit artifact overrides in the format:
//
//	platform[:arch[:installer_type]]=path
//
// or bare path (delegating to DetectArtifact).
func ParseArtifactFlag(raw string) (ArtifactSpec, error) {
	eq := strings.Index(raw, "=")
	if eq <= 0 {
		return DetectArtifact(raw), nil
	}
	lhs := strings.TrimSpace(raw[:eq])
	path := strings.TrimSpace(raw[eq+1:])
	if path == "" {
		return ArtifactSpec{}, &UsageError{Code: "INVALID_ARTIFACT", Message: fmt.Sprintf("missing file path in --artifact %q", raw)}
	}
	spec := DetectArtifact(path)
	spec.DetectedBy = "explicit"

	parts := strings.Split(lhs, ":")
	if len(parts) > 3 {
		return ArtifactSpec{}, &UsageError{Code: "INVALID_ARTIFACT", Message: fmt.Sprintf("invalid artifact spec %q (expected platform[:arch[:installer_type]]=path)", raw)}
	}
	if p := NormalizePlatform(parts[0]); p != "" {
		spec.Platform = p
	} else {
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

// NormalizePlatform maps common aliases to Fenfa's canonical platform names.
func NormalizePlatform(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "ios", "iphone", "ipad", "iphoneos":
		return "ios"
	case "android", "apk":
		return "android"
	case "macos", "mac", "darwin", "osx":
		return "macos"
	case "windows", "win", "win32", "win64":
		return "windows"
	case "linux":
		return "linux"
	default:
		return ""
	}
}

// NormalizeArch maps common architecture aliases to canonical names.
func NormalizeArch(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return ""
	case "arm64", "aarch64", "apple-silicon", "apple_silicon", "silicon":
		return "arm64"
	case "x86_64", "x64", "amd64", "intel", "win64":
		return "x86_64"
	case "universal", "fat", "all":
		return "universal"
	case "x86", "ia32", "i386", "386", "win32":
		return "x86"
	case "armv7", "armhf":
		return "armv7"
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

func detectPlatformFromName(lower string) string {
	switch {
	case containsToken(lower, "macos", "darwin", "osx", "mac"):
		return "macos"
	case containsToken(lower, "windows", "win64", "win32", "win"):
		return "windows"
	case containsToken(lower, "linux", "ubuntu", "debian", "fedora"):
		return "linux"
	case containsToken(lower, "ios", "iphone", "ipad"):
		return "ios"
	case containsToken(lower, "android"):
		return "android"
	default:
		return ""
	}
}

func detectArchFromName(lower string) string {
	switch {
	case containsToken(lower, "universal"):
		return "universal"
	case containsToken(lower, "arm64", "aarch64", "apple-silicon", "applesilicon", "arm64-v8a"):
		return "arm64"
	case containsToken(lower, "x86_64", "amd64", "x64", "intel", "win64"):
		return "x86_64"
	case containsToken(lower, "armeabi-v7a", "armv7", "armhf"):
		return "armv7"
	case containsToken(lower, "ia32", "i386", "win32", "x86"):
		return "x86"
	default:
		return ""
	}
}

func detectVersionFromName(name string) string {
	if m := semverPattern.FindStringSubmatch(name); len(m) > 1 {
		return m[1]
	}
	if m := shortVerRegex.FindStringSubmatch(name); len(m) > 1 {
		return m[1]
	}
	return ""
}

func containsToken(haystack string, tokens ...string) bool {
	padded := "_" + strings.NewReplacer("-", "_", ".", "_", " ", "_", "/", "_").Replace(haystack) + "_"
	for _, tok := range tokens {
		norm := strings.NewReplacer("-", "_", ".", "_").Replace(tok)
		if strings.Contains(padded, "_"+norm+"_") {
			return true
		}
	}
	return false
}

// MatchVariant finds the best existing variant for an artifact spec.
func MatchVariant(variants []client.Variant, spec ArtifactSpec) *client.Variant {
	wantPlatform := NormalizePlatform(spec.Platform)
	wantArch := NormalizeArch(spec.Arch)
	wantInstaller := strings.ToLower(strings.TrimSpace(spec.InstallerType))

	var best *client.Variant
	bestScore := -1

	for i := range variants {
		v := &variants[i]
		if NormalizePlatform(v.Platform) != wantPlatform {
			continue
		}
		vArch := NormalizeArch(v.Arch)
		vInst := strings.ToLower(strings.TrimSpace(v.InstallerType))

		// Reject explicit conflicts
		if wantArch != "" && vArch != "" && wantArch != vArch {
			continue
		}
		if wantInstaller != "" && vInst != "" && wantInstaller != vInst {
			// On iOS/Android, installer_type is always ipa/apk; on desktop, .dmg vs .pkg or .deb vs .appimage are distinct variants.
			if wantPlatform != "ios" && wantPlatform != "android" {
				continue
			}
		}

		score := 1
		if wantArch != "" && vArch == wantArch {
			score += 4
		} else if wantArch == "" && vArch == "" {
			score += 2
		}
		if wantInstaller != "" && vInst == wantInstaller {
			score += 2
		} else if wantInstaller == "" && vInst == "" {
			score += 1
		}

		if score > bestScore {
			bestScore = score
			best = v
		}
	}
	return best
}

// DefaultVariantDisplayName produces a clean human-friendly label for auto-created variants.
func DefaultVariantDisplayName(productName string, spec ArtifactSpec) string {
	var parts []string
	switch spec.Platform {
	case "ios":
		parts = append(parts, "iOS")
	case "android":
		parts = append(parts, "Android")
	case "macos":
		parts = append(parts, "macOS")
	case "windows":
		parts = append(parts, "Windows")
	case "linux":
		parts = append(parts, "Linux")
	default:
		parts = append(parts, spec.Platform)
	}
	switch spec.Arch {
	case "arm64":
		if spec.Platform == "macos" {
			parts = append(parts, "Apple Silicon")
		} else if spec.Platform != "ios" {
			parts = append(parts, "ARM64")
		}
	case "x86_64":
		if spec.Platform == "macos" {
			parts = append(parts, "Intel")
		} else {
			parts = append(parts, "x64")
		}
	case "universal":
		parts = append(parts, "Universal")
	case "x86":
		parts = append(parts, "x86")
	}
	if spec.InstallerType != "" && spec.Platform == "linux" {
		parts = append(parts, strings.ToUpper(spec.InstallerType))
	}
	label := strings.Join(parts, " ")
	if productName != "" {
		return productName + " " + label
	}
	return label
}
