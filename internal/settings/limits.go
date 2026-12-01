package settings

import (
	"fmt"
	"time"
)

type Limits struct {
	ScriptSeconds    int `json:"scriptSeconds"`
	ScriptSourceKiB  int `json:"scriptSourceKiB"`
	ScriptChunkKiB   int `json:"scriptChunkKiB"`
	ScriptReadMiB    int `json:"scriptReadMiB"`
	ScriptMemoryMiB  int `json:"scriptMemoryMiB"`
	ScriptZIPEntries int `json:"scriptZIPEntries"`
	// Keep the existing API key and SQLite column for saved settings.
	ArtifactUploadMiB int `json:"desktopUploadMiB" gorm:"column:desktop_upload_mi_b"`
}

type Range struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

type limitField struct {
	key, label string
	initial    int
	bounds     Range
	value      func(*Limits) *int
}

var fields = []limitField{
	{"scriptSeconds", "Lua 运行时间", 4, Range{1, 60}, func(l *Limits) *int { return &l.ScriptSeconds }},
	{"scriptSourceKiB", "脚本文件大小", 32, Range{1, 256}, func(l *Limits) *int { return &l.ScriptSourceKiB }},
	{"scriptChunkKiB", "单次读取大小", 64, Range{1, 4096}, func(l *Limits) *int { return &l.ScriptChunkKiB }},
	{"scriptReadMiB", "单次校验总读取量", 8, Range{1, 1024}, func(l *Limits) *int { return &l.ScriptReadMiB }},
	{"scriptMemoryMiB", "Lua 子进程地址空间余量", 128, Range{64, 512}, func(l *Limits) *int { return &l.ScriptMemoryMiB }},
	{"scriptZIPEntries", "ZIP 条目数量", 12000, Range{1, 50000}, func(l *Limits) *int { return &l.ScriptZIPEntries }},
	{"desktopUploadMiB", "产物上传大小", 128, Range{1, 2048}, func(l *Limits) *int { return &l.ArtifactUploadMiB }},
}

func DefaultLimits() Limits {
	var values Limits
	for _, field := range fields {
		*field.value(&values) = field.initial
	}
	return values
}

func LimitBounds() map[string]Range {
	bounds := make(map[string]Range, len(fields))
	for _, field := range fields {
		bounds[field.key] = field.bounds
	}
	return bounds
}

func (l Limits) Validate() error {
	for _, field := range fields {
		value := *field.value(&l)
		if value < field.bounds.Min || value > field.bounds.Max {
			return fmt.Errorf("%s须填写 %d 到 %d 之间的整数", field.label, field.bounds.Min, field.bounds.Max)
		}
	}
	if l.ScriptChunkBytes() > l.ScriptReadBytes() {
		return fmt.Errorf("单次读取大小不能超过总读取量")
	}
	return nil
}

func (l Limits) ScriptTimeout() time.Duration { return time.Duration(l.ScriptSeconds) * time.Second }
func (l Limits) ScriptSourceBytes() int64     { return int64(l.ScriptSourceKiB) << 10 }
func (l Limits) ScriptChunkBytes() int64      { return int64(l.ScriptChunkKiB) << 10 }
func (l Limits) ScriptReadBytes() int64       { return int64(l.ScriptReadMiB) << 20 }
func (l Limits) ScriptMemoryBytes() uint64    { return uint64(l.ScriptMemoryMiB) << 20 }
func (l Limits) ArtifactUploadBytes() int64   { return int64(l.ArtifactUploadMiB) << 20 }
