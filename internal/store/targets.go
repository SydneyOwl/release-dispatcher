package store

type ReleaseTarget struct {
	Platform, Architecture, AndroidABI string
}

var releaseTargets = map[string]ReleaseTarget{
	"kindle-voyage": {Platform: "kindle", Architecture: "armv7"},
	"android-arm64": {"android", "arm64", "arm64-v8a"},
	"android-arm":   {"android", "armv7", "armeabi-v7a"},
	"android-x64":   {"android", "x64", "x86_64"},
	"android-x86":   {"android", "x86", "x86"},
	"win-x64":       {Platform: "windows", Architecture: "x64"},
	"win-arm64":     {Platform: "windows", Architecture: "arm64"},
	"linux-x64":     {Platform: "linux", Architecture: "x64"},
	"linux-arm64":   {Platform: "linux", Architecture: "arm64"},
	"osx-x64":       {Platform: "macos", Architecture: "x64"},
	"osx-arm64":     {Platform: "macos", Architecture: "arm64"},
}

func LookupReleaseTarget(id string) (ReleaseTarget, bool) {
	target, ok := releaseTargets[id]
	return target, ok
}
