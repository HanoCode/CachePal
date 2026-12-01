//go:build !linux

package gate

import "errors"

func readProcLoad() (float64, error) { return 0, errors.New("no /proc/loadavg") }
