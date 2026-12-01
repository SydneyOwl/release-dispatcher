package httpapi

import (
	"context"
	"errors"
	"os/exec"
	"regexp"
	"slices"
	"strings"
)

type apkAnalysis struct {
	Package      string   `json:"package,omitempty"`
	Label        string   `json:"label,omitempty"`
	VersionName  string   `json:"versionName,omitempty"`
	VersionCode  string   `json:"versionCode,omitempty"`
	MinSDK       string   `json:"minSdk,omitempty"`
	TargetSDK    string   `json:"targetSdk,omitempty"`
	ABIs         []string `json:"abis,omitempty"`
	Permissions  []string `json:"permissions,omitempty"`
	ManifestRead bool     `json:"manifestRead"`
	Signature    string   `json:"signature"`
	Certificates []string `json:"certificates,omitempty"`
}

var apkQuotedValue = regexp.MustCompile(`'([^'\r\n]+)'`)
var apkPermission = regexp.MustCompile(`^uses-permission(?:-sdk-[0-9]+)?: name='([^'\r\n]+)'`)

func inspectAPK(ctx context.Context, path string) *apkAnalysis {
	info := &apkAnalysis{Signature: "failed"}
	badging, err := runAPKTool(ctx, apkTool("UPDATE_AAPT", "aapt"), "dump", "badging", path)
	if err == nil {
		info.readBadging(badging)
	}
	signed, err := runAPKTool(ctx, apkTool("UPDATE_APKSIGNER", "apksigner"), "verify", "--print-certs", path)
	switch {
	case errors.Is(err, exec.ErrNotFound):
		info.Signature = "unavailable"
	case err == nil:
		info.Signature = "verified"
		for _, match := range apkSigner.FindAllStringSubmatch(signed, -1) {
			info.Certificates = append(info.Certificates, strings.ToLower(match[1]))
		}
		slices.Sort(info.Certificates)
		info.Certificates = slices.Compact(info.Certificates)
	}
	return info
}

func (info *apkAnalysis) readBadging(output string) {
	id := apkIdentity.FindStringSubmatch(output)
	if len(id) != 4 {
		return
	}
	info.ManifestRead = true
	info.Package, info.VersionCode, info.VersionName = id[1], id[2], id[3]
	for line := range strings.SplitSeq(output, "\n") {
		key, value, _ := strings.Cut(line, ":")
		switch key {
		case "application-label":
			info.Label = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(value), "'"), "'")
		case "sdkVersion":
			info.MinSDK = apkSingleValue(value)
		case "targetSdkVersion":
			info.TargetSDK = apkSingleValue(value)
		case "native-code":
			for _, match := range apkQuotedValue.FindAllStringSubmatch(value, -1) {
				info.ABIs = append(info.ABIs, match[1])
			}
		default:
			if match := apkPermission.FindStringSubmatch(line); match != nil {
				info.Permissions = append(info.Permissions, match[1])
			}
		}
	}
	slices.Sort(info.ABIs)
	info.ABIs = slices.Compact(info.ABIs)
	slices.Sort(info.Permissions)
	info.Permissions = slices.Compact(info.Permissions)
}

func apkSingleValue(value string) string {
	if match := apkQuotedValue.FindStringSubmatch(value); match != nil {
		return match[1]
	}
	return ""
}
