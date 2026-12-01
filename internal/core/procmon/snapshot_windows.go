//go:build windows

package procmon

import (
	"bytes"
	"context"
	"encoding/csv"
	"os/exec"
	"strconv"
	"strings"
)

var processCommand = []string{"tasklist", "/FO", "CSV", "/NH"}
var portCommand = []string{"netstat", "-ano", "-p", "tcp"}

// parseProcessOutput 解析 tasklist /FO CSV /NH 的输出。
func parseProcessOutput(out []byte) []Process {
	r := csv.NewReader(bytes.NewReader(out))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	recs, err := r.ReadAll()
	if err != nil {
		return nil
	}
	var procs []Process
	for _, rec := range recs {
		if len(rec) < 2 {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(rec[1]))
		if err != nil || pid <= 0 {
			continue
		}
		name := strings.TrimSpace(rec[0])
		procs = append(procs, Process{PID: pid, Name: filepathBase(name), Command: rec[0]})
	}
	return procs
}

func filepathBase(name string) string {
	name = strings.TrimSuffix(name, ".exe")
	if i := strings.LastIndexAny(name, `\/`); i >= 0 {
		return name[i+1:]
	}
	return name
}

func terminate(ctx context.Context, pid int) error {
	return exec.CommandContext(ctx, "taskkill", "/PID", strconv.Itoa(pid)).Run()
}
