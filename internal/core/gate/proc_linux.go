//go:build linux

package gate

import (
	"os"
	"strconv"
	"strings"
)

func readProcLoad() (float64, error) {
	data, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0, err
	}
	v, err := strconv.ParseFloat(strings.Fields(string(data))[0], 64)
	return v, err
}
