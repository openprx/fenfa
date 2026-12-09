package cli

import (
	"reflect"
	"strings"
	"testing"

	"github.com/openprx/fenfa/internal/client"
)

func TestSchemaMatchesCodeContracts(t *testing.T) {
	code, env, _, stderr := runCLI(t, "", "schema")
	if code != client.ExitOK || env["ok"] != true {
		t.Fatalf("fenfa schema failed: code=%d stderr=%s", code, stderr)
	}
	data := env["data"].(map[string]any)

	// 1. Exit codes must match internal/client constants.
	exitCodes := data["exit_codes"].(map[string]any)
	wantExits := map[string]int{
		"ok":              client.ExitOK,
		"general_error":   client.ExitGeneral,
		"invalid_usage":   client.ExitUsage,
		"auth_error":      client.ExitAuth,
		"not_found":       client.ExitNotFound,
		"server_error":    client.ExitServer,
		"partial_failure": client.ExitPartial,
	}
	for k, want := range wantExits {
		got, ok := exitCodes[k].(float64)
		if !ok || int(got) != want {
			t.Errorf("schema exit_codes[%q] = %v, want %d", k, exitCodes[k], want)
		}
	}

	// 2. Artifact detection rules must cover every SupportedExtensions entry.
	rulesRaw := data["artifact_detection"].([]any)
	seenExt := map[string]bool{}
	for _, r := range rulesRaw {
		m := r.(map[string]any)
		ext := m["extension"].(string)
		seenExt[ext] = true
		sample := DetectArtifact("app" + ext)
		if got, _ := m["installer_type"].(string); got != sample.InstallerType {
			t.Errorf("schema rule %s installer_type=%q, want %q", ext, got, sample.InstallerType)
		}
	}
	for _, ext := range SupportedExtensions {
		if !seenExt[ext] {
			t.Errorf("SupportedExtensions %q missing from fenfa schema artifact_detection", ext)
		}
	}

	// 3. Manifest schema fields must match ReleaseManifest and ManifestArtifact structs.
	manifest := data["manifest_schema"].(map[string]any)
	checkFields := func(label string, gotRaw []any, typ reflect.Type) {
		gotNames := map[string]bool{}
		for _, f := range gotRaw {
			gotNames[f.(map[string]any)["name"].(string)] = true
		}
		for i := 0; i < typ.NumField(); i++ {
			tag := strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
			if tag == "" || tag == "-" {
				continue
			}
			if !gotNames[tag] {
				t.Errorf("manifest_schema.%s missing struct field %q", label, tag)
			}
		}
	}
	checkFields("fields", manifest["fields"].([]any), reflect.TypeOf(ReleaseManifest{}))
	checkFields("artifact_fields", manifest["artifact_fields"].([]any), reflect.TypeOf(ManifestArtifact{}))

	// 4. All top-level commands dispatched in App.Run must be present in schema commands.
	cmds := data["commands"].([]any)
	seenTop := map[string]bool{}
	for _, c := range cmds {
		path := c.(map[string]any)["path"].(string)
		top := strings.Fields(path)[0]
		seenTop[top] = true
	}
	for _, top := range []string{"doctor", "auth", "product", "variant", "release", "device", "event", "settings", "skill"} {
		if !seenTop[top] {
			t.Errorf("top-level command %q missing from fenfa schema", top)
		}
	}
}

func TestGlobalFlagsInterspersedBeforeDoubleDash(t *testing.T) {
	code, env, _, stderr := runCLI(t, "", "version", "--json")
	if code != client.ExitOK || env["ok"] != true {
		t.Fatalf("version --json failed: code=%d stderr=%s", code, stderr)
	}
	code, env, _, stderr = runCLI(t, "", "--json", "version")
	if code != client.ExitOK || env["ok"] != true {
		t.Fatalf("--json version failed: code=%d stderr=%s", code, stderr)
	}
}
