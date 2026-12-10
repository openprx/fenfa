package handlers

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/avast/apkparser"
	"gorm.io/gorm"
	"howett.net/plist"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/store"
)

type releaseSigningPolicy struct {
	Platform   string `json:"platform"`
	Identifier string `json:"identifier"`
	KeyAlias   string `json:"key_alias"`
}

// signingSource is where a variant's signing policy and materials come from:
// the database (admin-managed, encrypted) or the legacy FENFA_SIGNING_DIR.
type signingSource struct {
	policy  releaseSigningPolicy
	dir     string
	secrets []store.SigningSecret
	fromDB  bool
}

// findSigningSource prefers a database policy and falls back to
// FENFA_SIGNING_DIR/<variant>/policy.json. A nil source means no signing.
func findSigningSource(db *gorm.DB, root, variantID, platform string) (*signingSource, error) {
	var p store.SigningPolicy
	if err := db.Where("variant_id = ?", variantID).Limit(1).Find(&p).Error; err != nil {
		return nil, errors.New("could not read the variant signing policy")
	}
	if p.VariantID != "" {
		src := &signingSource{policy: releaseSigningPolicy{Platform: platform, Identifier: p.Identifier, KeyAlias: p.KeyAlias}, fromDB: true}
		if err := db.Where("scope IN ?", []string{teamSigningScope, variantID}).Find(&src.secrets).Error; err != nil {
			return nil, errors.New("could not read the signing materials")
		}
		return src, nil
	}
	if root == "" {
		return nil, nil
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, errors.New("signing directory is invalid")
	}
	if _, err := os.Stat(root); err != nil {
		return nil, errors.New("signing directory is unavailable")
	}
	src := &signingSource{dir: filepath.Join(root, variantID)}
	raw, err := os.ReadFile(filepath.Join(src.dir, "policy.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("could not read the variant signing policy")
	}
	if err := json.Unmarshal(raw, &src.policy); err != nil || src.policy.Platform != platform {
		return nil, errors.New("variant signing policy is invalid")
	}
	return src, nil
}

// prepareSignedRelease signs filename in place when the variant has a signing
// policy; without one, a macOS package must already be notarized. It reports
// whether the file was processed (and may have changed) and whether it is notarized.
func prepareSignedRelease(ctx context.Context, db *gorm.DB, cfg *config.Config, variantID, platform, filename string, settings store.SystemSettings) (bool, bool, error) {
	src, err := findSigningSource(db, cfg.Server.SigningDir, variantID, platform)
	if err != nil {
		return false, false, err
	}
	if src == nil {
		if platform == "macos" {
			return true, true, requireNotarizedMac(ctx, filename)
		}
		return false, false, nil
	}
	policy, dir := src.policy, src.dir
	input, err := filepath.Abs(filename)
	if err != nil {
		return true, false, errors.New("installation package path is invalid")
	}
	work, err := os.MkdirTemp(filepath.Dir(input), ".signing-")
	if err != nil {
		return true, false, errors.New("could not create a private signing directory")
	}
	defer os.RemoveAll(work)
	if src.fromDB {
		dir = filepath.Join(work, "materials")
		if err := writeSigningMaterials(dir, cfg.Server.SecretKey, platform, src.secrets); err != nil {
			return true, false, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Minute)
	defer cancel()

	output := filepath.Join(work, filepath.Base(input))
	var replace bool
	switch platform {
	case "android":
		replace, err = signAndroidRelease(ctx, work, dir, input, output, policy)
	case "ios":
		var fetch func(string, *x509.Certificate, []byte) ([]byte, error)
		if src.fromDB {
			fetch = adHocProfileFetcher(db, cfg.Server.SecretKey, settings, variantID)
		}
		replace, err = signIOSRelease(ctx, work, dir, input, output, policy.Identifier, fetch)
	case "macos":
		replace, err = notarizeMacRelease(ctx, work, dir, input, output, settings)
	default:
		return true, false, errors.New("the variant platform does not support automatic signing")
	}
	if err != nil {
		return true, false, err
	}
	if replace {
		if err := os.Rename(output, input); err != nil {
			return true, false, errors.New("could not save the processed installation package")
		}
	}
	return true, platform == "macos", nil
}

func signAndroidRelease(ctx context.Context, work, dir, input, output string, policy releaseSigningPolicy) (bool, error) {
	var manifest bytes.Buffer
	enc := xml.NewEncoder(&manifest)
	zipErr, _, manErr := apkparser.ParseApk(input, enc)
	if zipErr != nil || manErr != nil || enc.Flush() != nil {
		return false, errors.New("could not parse APK manifest")
	}
	var info struct {
		Package string `xml:"package,attr"`
	}
	if xml.Unmarshal(manifest.Bytes(), &info) != nil || policy.Identifier == "" || info.Package != policy.Identifier {
		return false, errors.New("APK package name does not match the signing policy")
	}
	const apkSigner = "/opt/fenfa-signing/apksigner.jar"
	verify := []string{"-jar", apkSigner, "verify"}
	unsigned, err := unsignedAPK(input)
	if err != nil {
		return false, errors.New("APK signature could not be verified; only unsigned APKs can be signed")
	}
	if !unsigned {
		if runSigningTool(ctx, work, "java", append(verify, input)...) == nil {
			return false, nil
		}
		return false, errors.New("APK signature could not be verified; only unsigned APKs can be signed")
	}
	if policy.KeyAlias == "" {
		return false, errors.New("Android signing policy requires a key alias")
	}
	if runSigningTool(ctx, work, "java", "-jar", apkSigner, "sign",
		"--ks", filepath.Join(dir, "android.keystore"), "--ks-key-alias", policy.KeyAlias,
		"--ks-pass", "file:"+filepath.Join(dir, "store-password"), "--key-pass", "file:"+filepath.Join(dir, "key-password"),
		"--debuggable-apk-permitted", "false", "--v4-signing-enabled", "false", "--out", output, input) != nil {
		return false, errors.New("Android signing failed; check the keystore, passwords, and APK")
	}
	if runSigningTool(ctx, work, "java", append(verify, output)...) != nil {
		return false, errors.New("signed APK failed verification")
	}
	return true, nil
}

func unsignedAPK(filename string) (bool, error) {
	zr, err := zip.OpenReader(filename)
	if err != nil {
		return false, err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if name, ok := strings.CutPrefix(strings.ToUpper(f.Name), "META-INF/"); ok && !strings.Contains(name, "/") {
			switch path.Ext(name) {
			case ".SF", ".RSA", ".DSA", ".EC":
				return false, nil
			}
			if strings.HasPrefix(name, "SIG-") {
				return false, nil
			}
		}
	}
	f, err := os.Open(filename)
	if err != nil {
		return false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	tail := make([]byte, min(info.Size(), 22+65535))
	if _, err := f.ReadAt(tail, info.Size()-int64(len(tail))); err != nil {
		return false, err
	}
	for i := len(tail) - 22; i >= 0; i-- {
		if string(tail[i:i+4]) != "PK\x05\x06" || i+22+int(binary.LittleEndian.Uint16(tail[i+20:i+22])) != len(tail) {
			continue
		}
		off := int64(binary.LittleEndian.Uint32(tail[i+16 : i+20]))
		if off < 16 || off >= info.Size() || off == 0xffffffff {
			break
		}
		var magic [16]byte
		if _, err := f.ReadAt(magic[:], off-16); err != nil {
			return false, err
		}
		return string(magic[:]) != "APK Sig Block 42", nil
	}
	return false, errors.New("could not determine APK signing state")
}

// signIOSRelease re-signs Ad Hoc IPAs for Ad Hoc distribution; other builds
// are published as uploaded. fetchProfile is set only for database-managed
// signing, which also accepts unsigned and development IPAs, requires
// extensions under the bound bundle ID, and lets fetchProfile keep or replace
// each stored profile (nil when missing or invalid).
func signIOSRelease(ctx context.Context, work, dir, input, output, identifier string, fetchProfile func(string, *x509.Certificate, []byte) ([]byte, error)) (bool, error) {
	bundles, err := readIPABundles(input, identifier)
	if err != nil {
		return false, err
	}
	managed := fetchProfile != nil
	main := bundles[identifier]
	if len(main) == 0 && !managed {
		return false, errors.New("IPA has no embedded profile to identify its distribution type")
	}
	if len(main) > 0 {
		var current map[string]any
		if _, err := plist.Unmarshal(extractPlistFromCMS(main), &current); err != nil {
			return false, errors.New("IPA embedded provisioning profile could not be read")
		}
		if t := determineProfileType(current); t != "ad-hoc" && (!managed || t != "development") {
			return false, nil
		}
	}
	for id := range bundles {
		if managed && id != identifier && !strings.HasPrefix(id, identifier+".") {
			return false, fmt.Errorf("extension bundle ID %s is not under the signed bundle ID %s", id, identifier)
		}
	}
	bundlePath := filepath.Join(work, "distribution.pem")
	// A certificate Fenfa requested itself is staged as PEM, not p12.
	generated := filepath.Join(dir, "distribution.pem")
	if _, err := os.Stat(generated); managed && err == nil {
		bundlePath = generated
	} else if runSigningTool(ctx, work, "openssl", "pkcs12", "-in", filepath.Join(dir, "distribution.p12"),
		"-passin", "file:"+filepath.Join(dir, "password"), "-noenc", "-out", bundlePath) != nil {
		return false, errors.New("could not open the iOS distribution identity")
	}
	certPEM, err := os.ReadFile(bundlePath)
	if err != nil {
		return false, errors.New("could not read the iOS distribution certificate")
	}
	cert := signingLeaf(certPEM)
	if cert == nil || time.Now().Before(cert.NotBefore) || !time.Now().Before(cert.NotAfter) {
		return false, errors.New("iOS distribution certificate is invalid or expired")
	}
	key := filepath.Join(work, "distribution.p12")
	if runSigningTool(ctx, work, "openssl", "pkcs12", "-export", "-in", bundlePath, "-passout", "pass:", "-out", key) != nil {
		return false, errors.New("could not stage the iOS distribution identity")
	}
	if os.Remove(bundlePath) != nil {
		return false, errors.New("could not remove the temporary PEM identity")
	}
	ids := make([]string, 0, len(bundles))
	for id := range bundles {
		if id != identifier {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	ids = append([]string{identifier}, ids...)
	profiles := make(map[string][]byte, len(bundles))
	args := []string{"-k", key, "-t", work, "-z", "6"}
	for _, id := range ids {
		pPath := filepath.Join(dir, "profiles", id+".mobileprovision")
		prof, err := os.ReadFile(pPath)
		if managed {
			var current []byte
			if err == nil && validAdHocProfile(prof, id, cert) {
				current = prof
			}
			if prof, err = fetchProfile(id, cert, current); err != nil {
				return false, fmt.Errorf("could not create an Ad Hoc profile for %s: %w", id, err)
			}
			if !bytes.Equal(prof, current) {
				if err = os.WriteFile(pPath, prof, 0o600); err != nil {
					return false, errors.New("could not stage the Ad Hoc profile")
				}
			}
		}
		if err != nil || !validAdHocProfile(prof, id, cert) {
			return false, fmt.Errorf("valid Ad Hoc profile matching the signing certificate is required for %s", id)
		}
		profiles[id] = prof
		args = append(args, "-m", pPath)
	}
	if runSigningTool(ctx, work, "zsign", append(args, "-o", output, input)...) != nil {
		return false, errors.New("iOS re-signing failed; check profiles and bundled extensions")
	}
	signed, err := readIPABundles(output, identifier)
	if err != nil || len(bundles) != len(signed) {
		return false, errors.New("re-signed IPA bundle check failed")
	}
	for id, prof := range signed {
		if !bytes.Equal(prof, profiles[id]) {
			return false, fmt.Errorf("re-signed IPA did not embed the expected profile for %s", id)
		}
	}
	return true, nil
}

func signingLeaf(contents []byte) *x509.Certificate {
	for block, rest := pem.Decode(contents); block != nil; block, rest = pem.Decode(rest) {
		if block.Type == "CERTIFICATE" {
			if cert, err := x509.ParseCertificate(block.Bytes); err == nil && !cert.IsCA {
				return cert
			}
		}
	}
	return nil
}

func readIPABundles(filename, identifier string) (map[string][]byte, error) {
	zr, err := zip.OpenReader(filename)
	if err != nil {
		return nil, errors.New("could not open IPA")
	}
	defer zr.Close()
	files := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		m := strings.TrimSuffix(f.Name, "/")
		if m == "." || m == ".." || path.Clean(m) != m || strings.HasPrefix(m, "/") ||
			strings.HasPrefix(m, "../") || strings.ContainsAny(m, "\\:\x00") ||
			strings.TrimSpace(m) != m || f.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("IPA contains an unsupported archive entry")
		}
		if _, exists := files[f.Name]; exists {
			return nil, errors.New("IPA contains duplicate archive entries")
		}
		files[f.Name] = f
	}
	bundles := make(map[string][]byte)
	main := ""
	for name, f := range files {
		if !strings.HasPrefix(name, "Payload/") || path.Base(name) != "Info.plist" {
			continue
		}
		bp := path.Dir(name)
		if !strings.HasSuffix(bp, ".app") && !strings.HasSuffix(bp, ".appex") {
			continue
		}
		var info struct {
			ID         string `plist:"CFBundleIdentifier"`
			Executable string `plist:"CFBundleExecutable"`
		}
		if _, err := plist.Unmarshal(readZipLimited(f, 5<<20), &info); err != nil ||
			info.ID == "" || info.ID == "." || info.ID == ".." || info.ID != path.Base(info.ID) || strings.ContainsAny(info.ID, "\\:\x00") {
			return nil, errors.New("IPA contains invalid bundle metadata")
		}
		if _, dup := bundles[info.ID]; dup || info.Executable == "" || info.Executable != path.Base(info.Executable) || files[bp+"/"+info.Executable] == nil {
			return nil, errors.New("IPA contains invalid or duplicate app bundles")
		}
		if path.Dir(bp) == "Payload" && strings.HasSuffix(bp, ".app") {
			if main != "" {
				return nil, errors.New("IPA contains multiple main app bundles")
			}
			main = info.ID
		}
		bundles[info.ID] = readZipLimited(files[bp+"/embedded.mobileprovision"], 5<<20)
	}
	if identifier == "" || main != identifier {
		return nil, errors.New("IPA bundle identifier does not match the signing policy")
	}
	return bundles, nil
}

func validAdHocProfile(data []byte, identifier string, cert *x509.Certificate) bool {
	var profile map[string]any
	if _, err := plist.Unmarshal(extractPlistFromCMS(data), &profile); err != nil || determineProfileType(profile) != "ad-hoc" {
		return false
	}
	exp, _ := profile["ExpirationDate"].(time.Time)
	ent, _ := profile["Entitlements"].(map[string]any)
	appID, _ := ent["application-identifier"].(string)
	_, bid, _ := strings.Cut(appID, ".")
	if bid != identifier || !time.Now().Before(exp) {
		return false
	}
	certs, _ := profile["DeveloperCertificates"].([]any)
	for _, item := range certs {
		if der, ok := item.([]byte); ok && bytes.Equal(der, cert.Raw) {
			return true
		}
	}
	return false
}

// notarizeMacRelease notarizes and staples a dmg, pkg, or zipped .app. With a
// Developer ID identity configured, it first signs the dmg or pkg itself, or
// the app inside a zip (with the hardened runtime, keeping its entitlements).
func notarizeMacRelease(ctx context.Context, work, dir, input, output string, settings store.SystemSettings) (bool, error) {
	ext := detectFileExt(input)
	identity := filepath.Join(dir, "developer-id.p12")
	sign := []string{"sign", "-C", "/dev/null", "--p12-file", identity, "--p12-password-file", filepath.Join(dir, "password")}
	_, err := os.Stat(identity)
	hasIdentity := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, errors.New("could not read the macOS Developer ID identity")
	}
	target, app := output, ""
	if ext == ".zip" {
		if app, err = extractMacApp(input, filepath.Join(work, "app")); err != nil {
			return false, err
		}
		if hasIdentity && runSigningTool(ctx, work, "rcodesign", append(sign, "--for-notarization", app)...) != nil {
			return false, errors.New("could not sign the macOS app with the configured Developer ID")
		}
		target = app
	} else {
		if err := copyFile(input, output); err != nil {
			return false, errors.New("could not stage macOS installer for notarization")
		}
		if runSigningTool(ctx, work, "rcodesign", "staple", "-C", "/dev/null", output) == nil {
			return true, nil
		}
		if hasIdentity && runSigningTool(ctx, work, "rcodesign", append(sign, output)...) != nil {
			return false, errors.New("could not sign the macOS installer with the configured Developer ID")
		}
	}
	key, _ := pem.Decode([]byte(settings.ApplePrivateKey))
	if key == nil || settings.AppleKeyID == "" || settings.AppleIssuerID == "" {
		return false, errors.New("Apple Notary API credentials are not configured")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(key.Bytes)
	if pk, ok := parsed.(*ecdsa.PrivateKey); err != nil || !ok || pk.Params().BitSize != 256 {
		return false, errors.New("Apple Notary API key is invalid")
	}
	creds, _ := json.Marshal(map[string]string{
		"issuer_id": settings.AppleIssuerID, "key_id": settings.AppleKeyID, "private_key": base64.StdEncoding.EncodeToString(key.Bytes),
	})
	credsPath := filepath.Join(work, "notary-key.json")
	if os.WriteFile(credsPath, creds, 0o600) != nil {
		return false, errors.New("could not stage notarization credentials")
	}
	if runSigningTool(ctx, work, "rcodesign", "notarize", "-C", "/dev/null", "--api-key-file", credsPath,
		"--wait", "--max-wait-seconds", "1200", "--staple", target) != nil {
		return false, errors.New("Apple notarization or stapling failed; check the Developer ID signatures and the Apple Notary history")
	}
	if app != "" {
		if err := zipMacApp(app, output); err != nil {
			return false, errors.New("could not package the notarized macOS app")
		}
	}
	return true, nil
}

// errNotNotarized rejects a macOS package Apple has no notarization ticket for.
var errNotNotarized = errors.New("only notarized macOS packages are accepted: sign the dmg, pkg, or app itself with Developer ID, notarize and staple it (xcrun notarytool submit --wait, then xcrun stapler staple), or turn on automatic signing and notarization for this platform; if it is notarized, Apple may have been unreachable, so try again")

// requireNotarizedMac accepts a dmg, pkg, or zipped .app only if Apple holds a
// notarization ticket for it, which rcodesign staple looks up. A dmg or pkg is
// replaced by its stapled copy, so it also opens offline; a zip is kept as
// uploaded, since only the app inside can carry the ticket.
func requireNotarizedMac(ctx context.Context, filename string) error {
	input, err := filepath.Abs(filename)
	if err != nil {
		return errors.New("installation package path is invalid")
	}
	work, err := os.MkdirTemp(filepath.Dir(input), ".notary-check-")
	if err != nil {
		return errors.New("could not create a private working directory")
	}
	defer os.RemoveAll(work)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	target, isZip := filepath.Join(work, filepath.Base(input)), detectFileExt(input) == ".zip"
	if isZip {
		if target, err = extractMacApp(input, filepath.Join(work, "app")); err != nil {
			return err
		}
	} else if err := copyFile(input, target); err != nil {
		return errors.New("could not stage the macOS package")
	}
	if err := runSigningTool(ctx, work, "rcodesign", "staple", "-C", "/dev/null", target); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return errors.New("rcodesign is not installed, so notarization cannot be checked")
		}
		if ctx.Err() != nil {
			return errors.New("checking notarization with Apple timed out; try again")
		}
		return errNotNotarized
	}
	if !isZip && os.Rename(target, input) != nil {
		return errors.New("could not save the stapled macOS package")
	}
	return nil
}

// maxMacAppBytes caps the unpacked size of a zipped macOS app.
const maxMacAppBytes = 4 << 30

// extractMacApp unpacks a zip holding one top-level .app into dir and returns
// the app's path. AppleDouble files ("._*", __MACOSX/) are dropped: on a Mac
// they are extended attributes, and sealing them as files would break the
// signature once the zip is opened. Symlinks may only point down within their
// own directory, so nothing is written outside the app.
func extractMacApp(zipPath, dir string) (string, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", errors.New("could not open the macOS zip")
	}
	defer zr.Close()
	badEntry := errors.New("macOS zip contains an unsupported archive entry")
	app, left := "", int64(maxMacAppBytes)
	for _, f := range zr.File {
		name := strings.TrimSuffix(f.Name, "/")
		if name == "__MACOSX" || strings.HasPrefix(name, "__MACOSX/") || strings.HasPrefix(path.Base(name), "._") {
			continue
		}
		if name == "" || path.Clean(name) != name || path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") || strings.ContainsAny(name, "\\\x00") {
			return "", badEntry
		}
		top, _, _ := strings.Cut(name, "/")
		if !strings.HasSuffix(top, ".app") || (app != "" && top != app) {
			return "", errors.New("macOS zip must hold exactly one .app at its top level")
		}
		app = top
		dst := filepath.Join(dir, filepath.FromSlash(name))
		mode := f.Mode()
		if mode.IsDir() {
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return "", errors.New("could not unpack the macOS app")
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return "", errors.New("could not unpack the macOS app")
		}
		if mode&os.ModeSymlink != 0 {
			target := string(readZipLimited(f, 4096))
			if target == "" || path.IsAbs(target) || slices.Contains(strings.Split(target, "/"), "..") {
				return "", badEntry
			}
			if err := os.Symlink(target, dst); err != nil {
				return "", badEntry
			}
			continue
		}
		if !mode.IsRegular() {
			return "", badEntry
		}
		perm := os.FileMode(0o644)
		if mode&0o111 != 0 {
			perm = 0o755
		}
		n, err := extractZipFile(f, dst, perm, left)
		if err != nil {
			return "", err
		}
		left -= n
	}
	if app == "" {
		return "", errors.New("macOS zip must hold exactly one .app at its top level")
	}
	return filepath.Join(dir, app), nil
}

// extractZipFile writes one entry to a new file at dst, failing on duplicates
// or once more than limit bytes would be written.
func extractZipFile(f *zip.File, dst string, perm os.FileMode, limit int64) (int64, error) {
	rc, err := f.Open()
	if err != nil {
		return 0, errors.New("could not read the macOS zip")
	}
	defer rc.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return 0, errors.New("macOS zip contains an unsupported archive entry")
	}
	n, err := io.Copy(out, io.LimitReader(rc, limit+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return 0, errors.New("could not unpack the macOS app")
	}
	if n > limit {
		return 0, errors.New("macOS app is too large")
	}
	return n, nil
}

// zipMacApp archives app with the bundle at the top level, keeping symlinks
// and executable bits so Archive Utility restores it intact.
func zipMacApp(app, output string) error {
	out, err := os.Create(output)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(out)
	base := filepath.Dir(app)
	err = filepath.WalkDir(app, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		h, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(base, p)
		if err != nil {
			return err
		}
		h.Name = filepath.ToSlash(rel)
		switch {
		case d.IsDir():
			h.Name += "/"
			_, err = zw.CreateHeader(h)
			return err
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			w, err := zw.CreateHeader(h)
			if err != nil {
				return err
			}
			_, err = io.WriteString(w, target)
			return err
		}
		h.Method = zip.Deflate
		w, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(w, f)
		return err
	})
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

func runSigningTool(ctx context.Context, work, tool string, args ...string) error {
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Dir = work
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + work, "TMPDIR=" + work, "LANG=C.UTF-8"}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !((tool == "java" && len(args) > 2 && args[2] == "verify") || (tool == "rcodesign" && len(args) > 0 && args[0] == "staple")) {
			log.Printf("[signing] %s failed: %v", tool, err)
		}
		return err
	}
	return nil
}
