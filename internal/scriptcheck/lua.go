package scriptcheck

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"sync"

	"github.com/SydneyOwl/release-dispatcher/internal/settings"
	lua "github.com/yuin/gopher-lua"
)

func evaluate(input job, limits settings.Limits) error {
	state := lua.NewState(lua.Options{SkipOpenLibs: true, CallStackSize: 128, RegistrySize: 4096})
	defer state.Close()
	source := strings.TrimPrefix(input.Source, "\uFEFF")
	chunk, err := state.Load(strings.NewReader(source), "validation.lua")
	if err != nil || input.Artifact == nil {
		return err
	}
	file := os.NewFile(3, "artifact")
	if file == nil {
		return errors.New("无法读取待校验产物。")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != input.Artifact.Size {
		return errors.New("无法读取待校验产物。")
	}

	ctx, cancel := context.WithTimeout(context.Background(), limits.ScriptTimeout())
	defer cancel()
	state.SetContext(ctx)
	env := scriptEnvironment(state)
	env.RawSetString("artifact", artifactTable(state, *input.Artifact, file, limits))
	state.SetFEnv(chunk, env)
	if err := state.CallByParam(lua.P{Fn: chunk, NRet: 2, Protect: true}); err != nil {
		if ctx.Err() != nil {
			return errors.New("校验脚本运行超时。")
		}
		return err
	}
	passed, isBool := state.Get(-2).(lua.LBool)
	if !isBool {
		return errors.New("校验脚本必须返回 true 或 false。")
	}
	if passed {
		return nil
	}
	if detail, ok := state.Get(-1).(lua.LString); ok && detail != "" {
		return errors.New(string(detail))
	}
	return errors.New("校验脚本拒绝了此产物。")
}

func scriptEnvironment(state *lua.LState) *lua.LTable {
	for _, library := range []struct {
		name string
		open lua.LGFunction
	}{{"_G", lua.OpenBase}, {"string", lua.OpenString}, {"table", lua.OpenTable}, {"math", lua.OpenMath}} {
		state.CallByParam(lua.P{Fn: state.NewFunction(library.open)}, lua.LString(library.name))
	}
	env := state.NewTable()
	for _, name := range []string{"assert", "error", "ipairs", "pairs", "next", "select", "tonumber", "tostring", "type", "unpack", "string", "table", "math"} {
		env.RawSetString(name, state.GetGlobal(name))
	}
	env.RawSetString("_G", env)
	return env
}

func artifactTable(state *lua.LState, info Artifact, file *os.File, limits settings.Limits) *lua.LTable {
	table := state.NewTable()
	for name, value := range map[string]string{
		"name": info.Name, "project": info.Project, "target": info.Target, "platform": info.Platform,
		"arch": info.Architecture, "tag": info.Tag, "sha256": info.SHA256, "md5": info.MD5,
	} {
		table.RawSetString(name, lua.LString(value))
	}
	table.RawSetString("build", lua.LNumber(info.Build))
	table.RawSetString("size", lua.LNumber(info.Size))

	maxReadBytes := limits.ScriptChunkBytes()
	remaining := limits.ScriptReadBytes()
	table.RawSetString("read_chunk_bytes", lua.LNumber(maxReadBytes))
	table.RawSetString("read_budget_bytes", lua.LNumber(remaining))
	table.RawSetString("read", state.NewFunction(func(state *lua.LState) int {
		offset := boundedInteger(state, 1, info.Size)
		count := boundedInteger(state, 2, maxReadBytes)
		count = min(count, info.Size-offset)
		if count > remaining {
			state.RaiseError("产物读取量超过 %d MiB。", limits.ScriptReadMiB)
		}
		remaining -= count
		data := make([]byte, int(count))
		if _, err := file.ReadAt(data, offset); err != nil {
			return pushFailure(state, "无法读取产物。")
		}
		state.Push(lua.LString(data))
		return 1
	}))

	readZip := sync.OnceValues(func() (map[string]*zip.File, error) { return indexZIP(file, info.Size, limits.ScriptZIPEntries) })
	table.RawSetString("zip_has", state.NewFunction(func(state *lua.LState) int {
		name := state.CheckString(1)
		files, err := readZip()
		if err != nil {
			return pushFailure(state, err.Error())
		}
		_, exists := files[name]
		state.Push(lua.LBool(exists))
		return 1
	}))
	table.RawSetString("zip_read", state.NewFunction(func(state *lua.LState) int {
		name := state.CheckString(1)
		files, err := readZip()
		if err != nil {
			return pushFailure(state, err.Error())
		}
		entry := files[name]
		if entry == nil || !entry.Mode().IsRegular() {
			return pushFailure(state, "ZIP 中没有唯一的普通文件。")
		}
		if entry.UncompressedSize64 > uint64(maxReadBytes) || entry.UncompressedSize64 > uint64(remaining) {
			return pushFailure(state, "ZIP 文件项超过读取限制。")
		}
		reader, err := entry.Open()
		if err != nil {
			return pushFailure(state, "无法打开 ZIP 文件项。")
		}
		defer reader.Close()
		remaining -= int64(entry.UncompressedSize64)
		data, err := io.ReadAll(io.LimitReader(reader, int64(entry.UncompressedSize64)+1))
		if err != nil || uint64(len(data)) != entry.UncompressedSize64 {
			return pushFailure(state, "ZIP 文件项损坏。")
		}
		state.Push(lua.LString(data))
		return 1
	}))
	return table
}

func indexZIP(file io.ReaderAt, size int64, maxEntries int) (map[string]*zip.File, error) {
	archive, err := zip.NewReader(file, size)
	if err != nil {
		return nil, errors.New("产物不是可读取的 ZIP。")
	}
	if len(archive.File) > maxEntries {
		return nil, errors.New("ZIP 条目数量超过全局设置的上限。")
	}
	files := make(map[string]*zip.File, len(archive.File))
	for _, entry := range archive.File {
		if _, exists := files[entry.Name]; exists {
			files[entry.Name] = nil
		} else {
			files[entry.Name] = entry
		}
	}
	return files, nil
}

func boundedInteger(state *lua.LState, argument int, maximum int64) int64 {
	number := float64(state.CheckNumber(argument))
	if !(number >= 0 && number <= float64(maximum) && number == math.Trunc(number)) {
		state.ArgError(argument, fmt.Sprintf("需要 0 到 %d 之间的整数", maximum))
	}
	return int64(number)
}

func pushFailure(state *lua.LState, message string) int {
	state.Push(lua.LNil)
	state.Push(lua.LString(message))
	return 2
}
