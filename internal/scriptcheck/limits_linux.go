package scriptcheck

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
)

func limitMemory(extraBytes uint64) error {
	stat, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return err
	}
	pages, err := strconv.ParseUint(strings.SplitN(string(stat), " ", 2)[0], 10, 64)
	if err != nil || pages == 0 {
		return errors.New("could not determine validation worker address space")
	}
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_AS, &limit); err != nil {
		return err
	}
	// The Go runtime reserves address space before main starts. Restrict new
	// mappings relative to that baseline instead of counting reservations as RSS.
	limit.Cur = min(limit.Cur, pages*uint64(os.Getpagesize())+extraBytes)
	limit.Max = limit.Cur
	return syscall.Setrlimit(syscall.RLIMIT_AS, &limit)
}
