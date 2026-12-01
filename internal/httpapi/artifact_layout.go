package httpapi

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"debug/elf"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

type metadataReader struct {
	ctx       context.Context
	file      io.ReaderAt
	remaining int
}

func (r *metadataReader) ReadAt(p []byte, offset int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) > r.remaining {
		return 0, errors.New("artifact metadata read limit exceeded")
	}
	r.remaining -= len(p)
	return r.file.ReadAt(p, offset)
}

type layoutKey struct {
	name       string
	occurrence int
}

type layoutEntry struct {
	size     int64
	expanded uint64
	crc      uint32
	method   uint16
}

type artifactLayout map[layoutKey]layoutEntry

func (layout artifactLayout) add(name string, counts map[string]int, entry layoutEntry) {
	counts[name]++
	layout[layoutKey{name, counts[name]}] = entry
}

func inspectZIP(ctx context.Context, file io.ReaderAt, path string, info *artifactSnapshot, apk bool) {
	info.Format = "zip"
	if apk {
		info.Format = "apk"
	}
	archive, err := zip.NewReader(file, info.Size)
	if (err != nil && !errors.Is(err, zip.ErrInsecurePath)) || len(archive.File) > 50_000 {
		info.Warning = "无法读取 ZIP 目录，文件格式无效或目录超出分析上限。"
		return
	}

	items := make(artifactLayout, len(archive.File))
	counts := make(map[string]int, len(archive.File))
	groups := make(map[string]int64)
	remaining := info.Size
	for _, entry := range archive.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		if entry.CompressedSize64 > uint64(remaining) {
			info.Warning = "ZIP 条目声明的压缩体积超过产物大小。"
			return
		}
		size := int64(entry.CompressedSize64)
		remaining -= size
		items.add(entry.Name, counts, layoutEntry{size, entry.UncompressedSize64, entry.CRC32, entry.Method})
		if apk {
			groups[apkGroup(entry.Name)] += size
		}
	}
	info.items = items
	if apk {
		groups["overhead"] = remaining
		info.Groups = groups
		if safeAPKArchive(archive.File) {
			info.APK = inspectAPK(ctx, path)
		} else {
			info.Warning = "APK 缺少清单或超出元数据分析上限。"
		}
	}
}

func apkGroup(name string) string {
	switch {
	case strings.HasPrefix(name, "lib/") && strings.HasSuffix(name, ".so"):
		return "native"
	case strings.HasPrefix(name, "classes") && strings.HasSuffix(name, ".dex") && !strings.Contains(name, "/"):
		return "dex"
	case strings.HasPrefix(name, "res/") || name == "resources.arsc":
		return "resources"
	case strings.HasPrefix(name, "assets/"):
		return "assets"
	default:
		return "other"
	}
}

type elfAnalysis struct {
	Machine string `json:"machine"`
	Class   string `json:"class"`
}

func inspectELF(reader io.ReaderAt, info *artifactSnapshot) {
	info.Format = "elf"
	info.Warning = "无法读取 ELF 段表，文件格式无效或段表超出分析上限。"
	if !boundedELFHeaders(reader, info.Size) {
		return
	}
	file, err := elf.NewFile(reader)
	if err != nil {
		return
	}
	info.ELF = &elfAnalysis{
		Machine: strings.TrimPrefix(file.Machine.String(), "EM_"),
		Class:   strings.TrimPrefix(file.Class.String(), "ELFCLASS"),
	}
	items := make(artifactLayout, len(file.Sections))
	counts := make(map[string]int, len(file.Sections))
	for i, section := range file.Sections {
		if section.Type == elf.SHT_NULL || section.Type == elf.SHT_NOBITS {
			continue
		}
		if section.Offset > uint64(info.Size) || section.FileSize > uint64(info.Size)-section.Offset {
			return
		}
		name := section.Name
		if name == "" {
			name = "段 #" + strconv.Itoa(i)
		}
		items.add(name, counts, layoutEntry{size: int64(section.FileSize)})
	}
	info.items = items
	info.Warning = ""
}

// debug/elf loads the section-name table into memory. Bound the header tables
// and the name table before invoking it on an uploaded file.
func boundedELFHeaders(reader io.ReaderAt, size int64) bool {
	var ident [16]byte
	if _, err := reader.ReadAt(ident[:], 0); err != nil {
		return false
	}
	var order binary.ByteOrder
	switch elf.Data(ident[elf.EI_DATA]) {
	case elf.ELFDATA2LSB:
		order = binary.LittleEndian
	case elf.ELFDATA2MSB:
		order = binary.BigEndian
	default:
		return false
	}
	var offset uint64
	var shnum, shsize, names, phnum, phsize uint16
	class := elf.Class(ident[elf.EI_CLASS])
	stream := io.NewSectionReader(reader, 0, size)
	switch class {
	case elf.ELFCLASS32:
		var h elf.Header32
		if binary.Read(stream, order, &h) != nil {
			return false
		}
		offset, shnum, shsize, names, phnum, phsize = uint64(h.Shoff), h.Shnum, h.Shentsize, h.Shstrndx, h.Phnum, h.Phentsize
	case elf.ELFCLASS64:
		var h elf.Header64
		if binary.Read(stream, order, &h) != nil {
			return false
		}
		offset, shnum, shsize, names, phnum, phsize = h.Shoff, h.Shnum, h.Shentsize, h.Shstrndx, h.Phnum, h.Phentsize
	default:
		return false
	}
	if phnum > 4096 || uint64(phnum)*uint64(phsize) > 1<<20 {
		return false
	}
	if shnum == 0 {
		return offset == 0
	}
	if shnum > 4096 || names >= shnum || offset > uint64(size) || uint64(shnum)*uint64(shsize) > min(1<<20, uint64(size)-offset) {
		return false
	}
	if names == 0 {
		return true
	}
	stream = io.NewSectionReader(reader, int64(offset)+int64(names)*int64(shsize), int64(shsize))
	var namesOffset, namesSize uint64
	var namesFlags elf.SectionFlag
	if class == elf.ELFCLASS32 {
		var h elf.Section32
		if binary.Read(stream, order, &h) != nil {
			return false
		}
		namesOffset, namesSize, namesFlags = uint64(h.Off), uint64(h.Size), elf.SectionFlag(h.Flags)
	} else {
		var h elf.Section64
		if binary.Read(stream, order, &h) != nil {
			return false
		}
		namesOffset, namesSize, namesFlags = h.Off, h.Size, elf.SectionFlag(h.Flags)
	}
	if namesFlags&elf.SHF_COMPRESSED != 0 || namesOffset > uint64(size) || namesSize > min(1<<20, uint64(size)-namesOffset) {
		return false
	}
	table := make([]byte, namesSize)
	if _, err := reader.ReadAt(table, int64(namesOffset)); err != nil {
		return false
	}
	for name := range bytes.SplitSeq(table, []byte{0}) {
		if len(name) > 1024 {
			return false
		}
	}
	return true
}

type artifactEntryChange struct {
	Name   string `json:"name"`
	Before *int64 `json:"before"`
	After  *int64 `json:"after"`
}

func artifactChanges(current, baseline artifactLayout) []artifactEntryChange {
	rows := make([]artifactEntryChange, 0, len(current))
	for key, entry := range current {
		old, found := baseline[key]
		if found && old == entry {
			continue
		}
		row := artifactEntryChange{Name: layoutName(key), After: &entry.size}
		if found {
			row.Before = &old.size
		}
		rows = append(rows, row)
	}
	for key, entry := range baseline {
		if _, found := current[key]; !found {
			rows = append(rows, artifactEntryChange{Name: layoutName(key), Before: &entry.size})
		}
	}
	slices.SortFunc(rows, func(a, b artifactEntryChange) int {
		if delta := cmp.Compare(changeMagnitude(b), changeMagnitude(a)); delta != 0 {
			return delta
		}
		return cmp.Compare(a.Name, b.Name)
	})
	return rows
}

func changeMagnitude(row artifactEntryChange) int64 {
	if row.Before == nil {
		return *row.After
	}
	if row.After == nil {
		return *row.Before
	}
	return max(*row.Before, *row.After) - min(*row.Before, *row.After)
}

func layoutName(key layoutKey) string {
	name := key.name
	if len(name) > 512 {
		name = name[:512] + "…"
	}
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '�'
		}
		return r
	}, name)
	if key.occurrence > 1 {
		name += " [" + strconv.Itoa(key.occurrence) + "]"
	}
	return name
}
