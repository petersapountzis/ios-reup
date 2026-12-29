package tool

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

type Runner func(name string, args ...string) ([]byte, error)

func Run(tool string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	binary := "/usr/bin/" + tool
	if tool == "launchctl" {
		binary = "/bin/launchctl"
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(string(b))
		}
		if len(msg) > 600 {
			msg = msg[len(msg)-600:]
		}
		return nil, fmt.Errorf("%s: %w %s", tool, err, msg)
	}
	if tool == "codesign" && len(args) > 0 && args[0] == "-dv" {
		return stderr.Bytes(), nil
	}
	return b, nil
}
