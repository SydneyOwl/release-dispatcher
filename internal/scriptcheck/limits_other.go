//go:build !linux

package scriptcheck

import "errors"

func limitMemory(_ uint64) error {
	return errors.New("custom artifact validation requires a Linux host")
}
