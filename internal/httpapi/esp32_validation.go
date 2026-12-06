package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"io"
	"os"
)

// Application images start with a 24-byte header and an app descriptor in the
// first segment. Bootloader and merged flash images are not OTA applications.
func validateESP32(path string, chipID uint16) error {
	invalid := issue(400, "invalid_esp32_image", "请上传有效的 ESP32 应用固件 .bin（不含 bootloader、分区表或合并镜像）。")
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	imageHash := sha256.New()
	reader := io.TeeReader(file, imageHash)
	var header [24]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil || header[0] != 0xe9 ||
		header[1] == 0 || header[1] > 16 || header[23] > 1 {
		return invalid
	}
	if binary.LittleEndian.Uint16(header[12:14]) != chipID {
		return issue(400, "wrong_esp32_chip", "固件的 ESP32 芯片型号与项目不匹配。")
	}
	offset := int64(len(header))
	checksum := byte(0xef)
	var buffer [32 * 1024]byte
	for segment := byte(0); segment < header[1]; segment++ {
		var entry [8]byte
		if _, err := io.ReadFull(reader, entry[:]); err != nil {
			return invalid
		}
		offset += int64(len(entry))
		size := int64(binary.LittleEndian.Uint32(entry[4:]))
		if size > info.Size()-offset || (segment == 0 && size < 256) {
			return invalid
		}
		for remaining := size; remaining > 0; {
			count := min(remaining, int64(len(buffer)))
			data := buffer[:count]
			if _, err := io.ReadFull(reader, data); err != nil {
				return invalid
			}
			if segment == 0 && remaining == size && binary.LittleEndian.Uint32(data[:4]) != 0xabcd5432 {
				return invalid
			}
			for _, value := range data {
				checksum ^= value
			}
			remaining -= count
		}
		offset += size
	}
	// The checksum is the last byte of the next 16-byte boundary.
	footer := buffer[:16-offset%16]
	if _, err := io.ReadFull(reader, footer); err != nil || footer[len(footer)-1] != checksum {
		return invalid
	}
	if header[23] == 1 {
		var expected [sha256.Size]byte
		if _, err := io.ReadFull(file, expected[:]); err != nil || !bytes.Equal(imageHash.Sum(nil), expected[:]) {
			return invalid
		}
	}
	// Secure Boot signatures may follow the image. Their trust and chip revision
	// constraints are verified by the device's bootloader and OTA implementation.
	return nil
}
