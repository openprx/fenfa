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
	"log"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/avast/apkparser"
	"howett.net/plist"

	"github.com/openprx/fenfa/internal/store"
)

type releaseSigningPolicy struct {
	Platform   string `json:"platform"`
	Identifier string `json:"identifier"`
	KeyAlias   string `json:"key_alias"`
}

// Each operator-owned policy names a single upload variant. Secrets are read
// from its mounted directory and never passed in command-line arguments.
func prepareSignedRelease(ctx context.Context, root, variantID, platform, filename string, settings store.SystemSettings) (bool, error) {
	if root == "" {
		return false, nil
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return false, errors.New("signing directory is invalid")
	}
	if _, err := os.Stat(root); err != nil {
		return false, errors.New("signing directory is unavailable")
	}
	dir := filepath.Join(root, variantID)
	raw, err := os.ReadFile(filepath.Join(dir, "policy.json"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, errors.New("could not read the variant signing policy")
	}
	var policy releaseSigningPolicy
	if err := json.Unmarshal(raw, &policy); err != nil || policy.Platform != platform {
		return false, errors.New("variant signing policy is invalid")
	}
	input, err := filepath.Abs(filename)
	if err != nil {
		return false, errors.New("installation package path is invalid")
	}
	work, err := os.MkdirTemp(filepath.Dir(input), ".signing-")
	if err != nil {
		return false, errors.New("could not create a private signing directory")
	}
	defer os.RemoveAll(work)
	ctx, cancel := context.WithTimeout(ctx, 25*time.Minute)
	defer cancel()

	output := filepath.Join(work, filepath.Base(input))
	var replace bool
	switch platform {
	case "android":
		replace, err = signAndroidRelease(ctx, work, dir, input, output, policy)
	case "ios":
		replace, err = signIOSRelease(ctx, work, dir, input, output, policy.Identifier)
	case "macos":
		replace, err = notarizeMacRelease(ctx, work, dir, input, output, settings)
	default:
		return false, errors.New("the variant platform does not support automatic signing")
	}
	if err != nil {
		return false, err
	}
	if replace {
		if err := os.Rename(output, input); err != nil {
			return false, errors.New("could not save the processed installation package")
		}
	}
	return platform == "macos", nil
}

func signAndroidRelease(ctx context.Context, work, dir, input, output string, policy releaseSigningPolicy) (bool, error) {
	var manifest bytes.Buffer
	encoder := xml.NewEncoder(&manifest)
	zipErr, _, manifestErr := apkparser.ParseApk(input, encoder)
	if zipErr != nil || manifestErr != nil || encoder.Flush() != nil {
		return false, errors.New("could not parse APK manifest")
	}
	var info struct {
		Package string `xml:"package,attr"`
	}
	if err := xml.Unmarshal(manifest.Bytes(), &info); err != nil || policy.Identifier == "" || info.Package != policy.Identifier {
		return false, errors.New("APK package name does not match the signing policy")
	}
	const apkSigner = "/opt/fenfa-signing/apksigner.jar"
	verify := []string{"-jar", apkSigner, "verify"}
	if err := runSigningTool(ctx, work, "java", append(verify, input)...); err == nil {
		return false, nil
	}
	unsigned, err := unsignedAPK(input)
	if err != nil || !unsigned {
		return false, errors.New("APK signature could not be verified; only unsigned APKs can be signed")
	}
	if policy.KeyAlias == "" {
		return false, errors.New("Android signing policy requires a key alias")
	}
	if err := runSigningTool(ctx, work, "java", "-jar", apkSigner, "sign",
		"--ks", filepath.Join(dir, "android.keystore"),
		"--ks-key-alias", policy.KeyAlias,
		"--ks-pass", "file:"+filepath.Join(dir, "store-password"),
		"--key-pass", "file:"+filepath.Join(dir, "key-password"),
		"--debuggable-apk-permitted", "false", "--v4-signing-enabled", "false",
		"--out", output, input); err != nil {
		return false, errors.New("Android signing failed; check the keystore, passwords, and APK")
	}
	if err := runSigningTool(ctx, work, "java", append(verify, output)...); err != nil {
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
	// Locate ZIP's end record and inspect the bytes directly before its central
	// directory. v2/v3 APK signatures have no META-INF signature files.
	tail := make([]byte, min(info.Size(), 22+65535))
	if _, err := f.ReadAt(tail, info.Size()-int64(len(tail))); err != nil {
		return false, err
	}
	for i := len(tail) - 22; i >= 0; i-- {
		if string(tail[i:i+4]) != "PK\x05\x06" || i+22+int(binary.LittleEndian.Uint16(tail[i+20:i+22])) != len(tail) {
			continue
		}
		offset := int64(binary.LittleEndian.Uint32(tail[i+16 : i+20]))
		if offset < 16 || offset >= info.Size() || offset == 0xffffffff {
			break
		}
		var magic [16]byte
		if _, err := f.ReadAt(magic[:], offset-16); err != nil {
			return false, err
		}
		return string(magic[:]) != "APK Sig Block 42", nil
	}
	return false, errors.New("could not determine APK signing state")
}

func signIOSRelease(ctx context.Context, work, dir, input, output, identifier string) (bool, error) {
	bundles, err := readIPABundles(input, identifier)
	if err != nil {
		return false, err
	}
	main := bundles[identifier]
	if len(main) == 0 {
		return false, errors.New("IPA has no embedded profile to identify its distribution type")
	}
	var current map[string]any
	if _, err := plist.Unmarshal(extractProvisionPlist(main), &current); err != nil {
		return false, errors.New("IPA embedded provisioning profile could not be read")
	}
	if determineProvisionProfileType(current) != "ad-hoc" {
		return false, nil
	}

	// Repackage the full identity and chain in private scratch space, so zsign
	// can read it without exposing the operator's password in process arguments.
	identity := filepath.Join(dir, "distribution.p12")
	password := "file:" + filepath.Join(dir, "password")
	bundlePath := filepath.Join(work, "distribution.pem")
	if err := runSigningTool(ctx, work, "openssl", "pkcs12", "-in", identity, "-passin", password, "-noenc", "-out", bundlePath); err != nil {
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
	if err := runSigningTool(ctx, work, "openssl", "pkcs12", "-export", "-in", bundlePath, "-passout", "pass:", "-out", key); err != nil {
		return false, errors.New("could not stage the iOS distribution identity")
	}
	if err := os.Remove(bundlePath); err != nil {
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
		profilePath := filepath.Join(dir, "profiles", id+".mobileprovision")
		profile, err := os.ReadFile(profilePath)
		if err != nil || !validAdHocProfile(profile, id, cert) {
			return false, fmt.Errorf("valid Ad Hoc profile matching the signing certificate is required for %s", id)
		}
		profiles[id] = profile
		args = append(args, "-m", profilePath)
	}
	args = append(args, "-o", output, input)
	if err := runSigningTool(ctx, work, "zsign", args...); err != nil {
		return false, errors.New("iOS re-signing failed; check profiles and bundled extensions")
	}
	signed, err := readIPABundles(output, identifier)
	if err != nil || len(bundles) != len(signed) {
		return false, errors.New("re-signed IPA bundle check failed")
	}
	for id, profile := range signed {
		if !bytes.Equal(profile, profiles[id]) {
			return false, fmt.Errorf("re-signed IPA did not embed the expected profile for %s", id)
		}
	}
	return true, nil
}

func signingLeaf(contents []byte) *x509.Certificate {
	for {
		block, rest := pem.Decode(contents)
		if block == nil {
			return nil
		}
		if block.Type == "CERTIFICATE" {
			if cert, err := x509.ParseCertificate(block.Bytes); err == nil && !cert.IsCA {
				return cert
			}
		}
		contents = rest
	}
}

func readIPABundles(filename, identifier string) (map[string][]byte, error) {
	zr, err := zip.OpenReader(filename)
	if err != nil {
		return nil, errors.New("could not open IPA")
	}
	defer zr.Close()
	files := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		member := strings.TrimSuffix(f.Name, "/")
		if member == "." || member == ".." || path.Clean(member) != member || strings.HasPrefix(member, "/") ||
			strings.HasPrefix(member, "../") || strings.ContainsAny(member, "\\:\x00") ||
			strings.TrimSpace(member) != member || f.Mode()&os.ModeSymlink != 0 {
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
		bundlePath := path.Dir(name)
		if !strings.HasSuffix(bundlePath, ".app") && !strings.HasSuffix(bundlePath, ".appex") {
			continue
		}
		var info struct {
			ID         string `plist:"CFBundleIdentifier"`
			Executable string `plist:"CFBundleExecutable"`
		}
		if _, err := plist.Unmarshal(readIPAMember(f), &info); err != nil ||
			info.ID == "" || info.ID != path.Base(info.ID) || strings.ContainsAny(info.ID, "\\:\x00") {
			return nil, errors.New("IPA contains invalid bundle metadata")
		}
		if _, duplicate := bundles[info.ID]; duplicate || info.Executable == "" ||
			info.Executable != path.Base(info.Executable) || files[bundlePath+"/"+info.Executable] == nil {
			return nil, errors.New("IPA contains invalid or duplicate app bundles")
		}
		if path.Dir(bundlePath) == "Payload" && strings.HasSuffix(bundlePath, ".app") {
			if main != "" {
				return nil, errors.New("IPA contains multiple main app bundles")
			}
			main = info.ID
		}
		bundles[info.ID] = readIPAMember(files[bundlePath+"/embedded.mobileprovision"])
	}
	if identifier == "" || main != identifier {
		return nil, errors.New("IPA bundle identifier does not match the signing policy")
	}
	return bundles, nil
}

func readIPAMember(file *zip.File) []byte {
	const maxSize = 5 << 20
	if file == nil || file.UncompressedSize64 > maxSize {
		return nil
	}
	r, err := file.Open()
	if err != nil {
		return nil
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, maxSize+1))
	if err != nil || len(data) > maxSize {
		return nil
	}
	return data
}

func validAdHocProfile(data []byte, identifier string, cert *x509.Certificate) bool {
	var profile map[string]any
	if _, err := plist.Unmarshal(extractProvisionPlist(data), &profile); err != nil {
		return false
	}
	if determineProvisionProfileType(profile) != "ad-hoc" {
		return false
	}
	expiration, _ := profile["ExpirationDate"].(time.Time)
	entitlements, _ := profile["Entitlements"].(map[string]any)
	appID, _ := entitlements["application-identifier"].(string)
	_, bundleID, _ := strings.Cut(appID, ".")
	if bundleID != identifier || !time.Now().Before(expiration) {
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

func notarizeMacRelease(ctx context.Context, work, dir, input, output string, settings store.SystemSettings) (bool, error) {
	ext := detectFileExt(input)
	staple := ext == ".dmg" || ext == ".pkg"
	if staple {
		if err := copyFile(input, output); err != nil {
			return false, errors.New("could not stage macOS installer for notarization")
		}
		if err := runSigningTool(ctx, work, "rcodesign", "staple", "-C", "/dev/null", output); err == nil {
			return true, nil
		}
		identity := filepath.Join(dir, "developer-id.p12")
		if _, err := os.Stat(identity); err == nil {
			if err := runSigningTool(ctx, work, "rcodesign", "sign", "-C", "/dev/null",
				"--p12-file", identity, "--p12-password-file", filepath.Join(dir, "password"), output); err != nil {
				return false, errors.New("could not sign the macOS installer with the configured Developer ID")
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return false, errors.New("could not read the macOS Developer ID identity")
		}
	} else {
		output = input
	}

	key, _ := pem.Decode([]byte(settings.ApplePrivateKey))
	if key == nil || settings.AppleKeyID == "" || settings.AppleIssuerID == "" {
		return false, errors.New("Apple Notary API credentials are not configured")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(key.Bytes)
	if privateKey, ok := parsed.(*ecdsa.PrivateKey); err != nil || !ok || privateKey.Params().BitSize != 256 {
		return false, errors.New("Apple Notary API key is invalid")
	}
	credentials, _ := json.Marshal(map[string]string{
		"issuer_id": settings.AppleIssuerID, "key_id": settings.AppleKeyID, "private_key": base64.StdEncoding.EncodeToString(key.Bytes),
	})
	credentialsPath := filepath.Join(work, "notary-key.json")
	if err := os.WriteFile(credentialsPath, credentials, 0o600); err != nil {
		return false, errors.New("could not stage notarization credentials")
	}
	args := []string{"notarize", "-C", "/dev/null", "--api-key-file", credentialsPath, "--wait", "--max-wait-seconds", "1200"}
	if staple {
		args = append(args, "--staple")
	}
	if err := runSigningTool(ctx, work, "rcodesign", append(args, output)...); err != nil {
		return false, errors.New("Apple notarization or stapling failed; check the Developer ID signatures and the Apple Notary history")
	}
	return staple, nil
}

func runSigningTool(ctx context.Context, work, tool string, args ...string) error {
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Dir = work
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + work, "TMPDIR=" + work, "LANG=C.UTF-8"}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		expectedProbe := (tool == "java" && args[2] == "verify") || (tool == "rcodesign" && args[0] == "staple")
		if !expectedProbe {
			log.Printf("[signing] %s failed: %v", tool, err)
		}
		return err
	}
	return nil
}
