package scriptcheck

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SydneyOwl/release-dispatcher/internal/settings"
)

const WorkerArg = "--validation-worker"
const workerLimitsEnv = "RD_VALIDATION_LIMITS"

type Artifact struct {
	Name, Project, Target, Platform, Architecture, Tag, SHA256, MD5 string
	Build                                                           int
	Size                                                            int64
}

type job struct {
	Source   string
	Artifact *Artifact
}

type result struct{ Failure string }

func CheckSource(ctx context.Context, limits settings.Limits, source string) error {
	return run(ctx, limits, job{Source: source}, nil)
}

func CheckArtifact(ctx context.Context, limits settings.Limits, source string, artifact Artifact, file *os.File) error {
	return run(ctx, limits, job{Source: source, Artifact: &artifact}, file)
}

func run(ctx context.Context, limits settings.Limits, input job, file *os.File) error {
	if err := validateSource(input.Source, limits); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, limits.ScriptTimeout())
	defer cancel()
	executable, err := os.Executable()
	if err != nil {
		return errors.New("无法启动校验脚本。")
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return err
	}
	encodedLimits, err := json.Marshal(limits)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, executable, WorkerArg)
	cmd.Env = []string{"GOMAXPROCS=1", fmt.Sprintf("GOMEMLIMIT=%dMiB", limits.ScriptMemoryMiB/2),
		workerLimitsEnv + "=" + string(encodedLimits)}
	cmd.Stdin = bytes.NewReader(payload)
	if file != nil {
		cmd.ExtraFiles = []*os.File{file}
	}
	output, err := cmd.Output()
	if ctx.Err() != nil {
		return errors.New("校验脚本运行超时。")
	}
	if err != nil {
		return errors.New("校验脚本运行失败或超出资源限制。")
	}
	var reply result
	if err := json.Unmarshal(output, &reply); err != nil {
		return errors.New("无法读取校验脚本结果。")
	}
	if reply.Failure != "" {
		return errors.New(reply.Failure)
	}
	return nil
}

// ServeWorker handles a single request before the service opens any database or keys.
func ServeWorker(r io.Reader, w io.Writer) error {
	var limits settings.Limits
	if err := json.Unmarshal([]byte(os.Getenv(workerLimitsEnv)), &limits); err != nil {
		return err
	}
	if err := limits.Validate(); err != nil {
		return err
	}
	if err := limitMemory(limits.ScriptMemoryBytes()); err != nil {
		return err
	}
	var input job
	decoder := json.NewDecoder(io.LimitReader(r, 6*limits.ScriptSourceBytes()+4096))
	if err := decoder.Decode(&input); err != nil {
		return err
	}
	reply := result{}
	if err := validateSource(input.Source, limits); err != nil {
		reply.Failure = err.Error()
	} else if err := evaluate(input, limits); err != nil {
		reply.Failure = failureMessage(err.Error())
	}
	return json.NewEncoder(w).Encode(reply)
}

func validateSource(source string, limits settings.Limits) error {
	if int64(len(source)) > limits.ScriptSourceBytes() || !utf8.ValidString(source) || strings.TrimSpace(source) == "" || strings.ContainsRune(source, 0) {
		return fmt.Errorf("请上传不超过 %d KiB 的 UTF-8 Lua 源文件。", limits.ScriptSourceKiB)
	}
	return nil
}

func failureMessage(message string) string {
	var result strings.Builder
	for _, character := range message {
		if result.Len() >= 400 {
			break
		}
		if unicode.IsControl(character) {
			character = ' '
		}
		result.WriteRune(character)
	}
	if message := strings.TrimSpace(result.String()); message != "" {
		return message
	}
	return "校验脚本拒绝了此产物。"
}
