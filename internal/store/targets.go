package store

type ReleaseTarget struct {
	Platform, Architecture, AndroidABI string
	ESPChipID                          uint16
}

var releaseTargets = map[string]ReleaseTarget{
	"kindle-voyage": {Platform: "kindle", Architecture: "armv7"},
	"android-arm64": {Platform: "android", Architecture: "arm64", AndroidABI: "arm64-v8a"},
	"android-arm":   {Platform: "android", Architecture: "armv7", AndroidABI: "armeabi-v7a"},
	"android-x64":   {Platform: "android", Architecture: "x64", AndroidABI: "x86_64"},
	"android-x86":   {Platform: "android", Architecture: "x86", AndroidABI: "x86"},
	"win-x64":       {Platform: "windows", Architecture: "x64"},
	"win-arm64":     {Platform: "windows", Architecture: "arm64"},
	"linux-x64":     {Platform: "linux", Architecture: "x64"},
	"linux-arm64":   {Platform: "linux", Architecture: "arm64"},
	"osx-x64":       {Platform: "macos", Architecture: "x64"},
	"osx-arm64":     {Platform: "macos", Architecture: "arm64"},
	"esp32":         {Platform: "esp32", Architecture: "esp32", ESPChipID: 0x0000},
	"esp32-s2":      {Platform: "esp32", Architecture: "esp32-s2", ESPChipID: 0x0002},
	"esp32-s3":      {Platform: "esp32", Architecture: "esp32-s3", ESPChipID: 0x0009},
	"esp32-c2":      {Platform: "esp32", Architecture: "esp32-c2", ESPChipID: 0x000c},
	"esp32-c3":      {Platform: "esp32", Architecture: "esp32-c3", ESPChipID: 0x0005},
	"esp32-c5":      {Platform: "esp32", Architecture: "esp32-c5", ESPChipID: 0x0017},
	"esp32-c6":      {Platform: "esp32", Architecture: "esp32-c6", ESPChipID: 0x000d},
	"esp32-c61":     {Platform: "esp32", Architecture: "esp32-c61", ESPChipID: 0x0014},
	"esp32-h2":      {Platform: "esp32", Architecture: "esp32-h2", ESPChipID: 0x0010},
	"esp32-p4":      {Platform: "esp32", Architecture: "esp32-p4", ESPChipID: 0x0012},
}

func LookupReleaseTarget(id string) (ReleaseTarget, bool) {
	target, ok := releaseTargets[id]
	return target, ok
}
