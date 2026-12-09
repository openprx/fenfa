package cli

import "testing"

func BenchmarkDetectArtifact(b *testing.B) {
	paths := []string{
		"dist/MyApp-v2.3.1-macos-arm64.dmg",
		"dist/MyApp-2.3.1-win-x64-setup.exe",
		"dist/MyApp-2.3.1-linux-amd64.AppImage",
		"dist/MyApp-2.3.1-android.apk",
		"dist/MyApp-2.3.1-ios.ipa",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = DetectArtifact(paths[i%len(paths)])
	}
}
