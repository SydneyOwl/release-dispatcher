package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func validateKindle(data []byte, tag string, public []byte) error {
	elfError := issue(400, "invalid_elf", "产物必须是静态链接的 32 位小端 ARM ELF。")
	if len(data) < 52 || string(data[:7]) != "\x7fELF\x01\x01\x01" ||
		binary.LittleEndian.Uint16(data[16:]) != 2 || binary.LittleEndian.Uint16(data[18:]) != 40 ||
		binary.LittleEndian.Uint32(data[20:]) != 1 || binary.LittleEndian.Uint16(data[40:]) != 52 {
		return elfError
	}
	entry := uint64(binary.LittleEndian.Uint32(data[24:]) &^ 1)
	offset := uint64(binary.LittleEndian.Uint32(data[28:]))
	count := uint64(binary.LittleEndian.Uint16(data[44:]))
	if offset < 52 || binary.LittleEndian.Uint16(data[42:]) != 32 || count == 0 || count > 64 || offset+count*32 > uint64(len(data)) {
		return elfError
	}
	executable := false
	for i := uint64(0); i < count; i++ {
		segment := data[offset+i*32 : offset+(i+1)*32]
		switch binary.LittleEndian.Uint32(segment) {
		case 2, 3:
			return elfError
		case 1:
			start := uint64(binary.LittleEndian.Uint32(segment[4:]))
			address := uint64(binary.LittleEndian.Uint32(segment[8:]))
			fileSize := uint64(binary.LittleEndian.Uint32(segment[16:]))
			memorySize := uint64(binary.LittleEndian.Uint32(segment[20:]))
			if fileSize > memorySize || start+fileSize > uint64(len(data)) {
				return elfError
			}
			if binary.LittleEndian.Uint32(segment[24:])&1 != 0 && entry >= address && entry < address+fileSize {
				executable = true
			}
		}
	}
	if !executable {
		return elfError
	}
	marker := []byte("OWLKVOYAGE-OTA-V1\x00")
	identity := append([]byte("OWLKVOYAGE-OTA-V1\x00"+tag+"\x00"), public...)
	offsetIdentity := bytes.Index(data, marker)
	if offsetIdentity == -1 || !bytes.HasPrefix(data[offsetIdentity:], identity) {
		return issue(400, "wrong_kindle_identity", "产物须内置此 Tag 和当前项目公钥。")
	}
	return nil
}

var apkIdentity = regexp.MustCompile(`(?m)^package: name='([^']+)' versionCode='([0-9]+)' versionName='([^']*)'`)
var apkSigner = regexp.MustCompile(`(?m)^Signer #[0-9]+ certificate SHA-256 digest: ([0-9a-fA-F]{64})\r?$`)

func validateAPK(ctx context.Context, path string, p project, v release, abi string) error {
	invalidAPK := issue(400, "invalid_apk", "请选择有效的 Android APK。")
	archive, err := zip.OpenReader(path)
	if err != nil {
		return invalidAPK
	}
	valid := safeAPKArchive(archive.File)
	archive.Close()
	if !valid {
		return invalidAPK
	}
	badging, err := runAPKTool(ctx, apkTool("UPDATE_AAPT", "aapt"), "dump", "badging", path)
	if errors.Is(err, exec.ErrNotFound) {
		return issue(503, "apk_tool_unavailable", "服务未配置 APK 校验工具。")
	}
	if err != nil {
		return invalidAPK
	}
	id := apkIdentity.FindStringSubmatch(badging)
	// aapt reports every architecture included by the APK, including universal builds.
	hasABI := false
	for line := range strings.SplitSeq(badging, "\n") {
		if strings.HasPrefix(line, "native-code:") && strings.Contains(line, "'"+abi+"'") {
			hasABI = true
			break
		}
	}
	switch {
	case len(id) != 4:
		return issue(400, "wrong_apk_identity", "无法读取 APK 的包名和版本信息。")
	case id[1] != p.APKPackage:
		return issue(400, "wrong_apk_identity", fmt.Sprintf("APK 包名为 %s，项目要求 %s。", id[1], p.APKPackage))
	case !hasABI:
		return issue(400, "wrong_apk_identity", fmt.Sprintf("APK 必须包含 %s 原生库。", abi))
	case id[3] != strings.TrimPrefix(v.Tag, "v"):
		return issue(400, "wrong_apk_identity", fmt.Sprintf("APK versionName 为 %s，发布要求 %s。", id[3], strings.TrimPrefix(v.Tag, "v")))
	case id[2] != strconv.Itoa(v.Build):
		return issue(400, "wrong_apk_identity", fmt.Sprintf("APK versionCode 为 %s，发布要求 %d。", id[2], v.Build))
	}
	signature, err := runAPKTool(ctx, apkTool("UPDATE_APKSIGNER", "apksigner"), "verify", "--print-certs", path)
	if errors.Is(err, exec.ErrNotFound) {
		return issue(503, "apk_tool_unavailable", "服务未配置 APK 校验工具。")
	}
	signers := apkSigner.FindAllStringSubmatch(signature, 2)
	if err != nil || len(signers) != 1 || !strings.EqualFold(signers[0][1], p.APKCertificate) {
		return issue(400, "wrong_apk_certificate", "APK 必须通过签名校验，且证书指纹应与项目配置一致。")
	}
	return nil
}

func safeAPKArchive(files []*zip.File) bool {
	const maxExpanded = 512 << 20
	if len(files) > 12000 {
		return false
	}
	var total uint64
	var manifest bool
	for _, entry := range files {
		if entry.UncompressedSize64 > maxExpanded-total {
			return false
		}
		total += entry.UncompressedSize64
		manifest = manifest || entry.Name == "AndroidManifest.xml"
	}
	return manifest
}

type limitedOutput struct{ buffer bytes.Buffer }

func (o *limitedOutput) Write(p []byte) (int, error) {
	if len(p)+o.buffer.Len() > 128<<10 {
		return 0, errors.New("APK tool output exceeded limit")
	}
	return o.buffer.Write(p)
}

func runAPKTool(ctx context.Context, tool string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, tool, args...)
	command.WaitDelay = time.Second
	out := &limitedOutput{}
	command.Stdout, command.Stderr = out, out
	err := command.Run()
	return out.buffer.String(), err
}

func apkTool(name, fallback string) string {
	if tool := os.Getenv(name); tool != "" {
		return tool
	}
	return fallback
}
