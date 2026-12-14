// Package runner bounds subprocess output and strips model API keys.
package runner

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

type buffer struct {
	sync.Mutex
	data     bytes.Buffer
	limit    int
	exceeded bool
}

func (b *buffer) Write(p []byte) (int, error) {
	b.Lock()
	defer b.Unlock()
	n := min(b.limit-b.data.Len(), len(p))
	b.data.Write(p[:n])
	if n < len(p) {
		b.exceeded = true
	}
	return len(p), nil
}

func Run(ctx context.Context, dir string, extra []string, maxBytes int, program string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = dir
	cmd.WaitDelay = 2 * time.Second
	for _, item := range os.Environ() {
		k, _, _ := strings.Cut(item, "=")
		if strings.HasPrefix(k, "TERRA_") || k == "OPENAI_API_KEY" || k == "DEEPSEEK_API_KEY" || k == "BRAVE_API_KEY" || k == "ANTHROPIC_API_KEY" || k == "PWD" {
			continue
		}
		if program != "/bin/sh" && program != "aws" && program != "gcloud" && program != "az" && (strings.HasPrefix(k, "BC_") || strings.HasPrefix(k, "PRISMA_") || strings.HasPrefix(k, "CKV_") || strings.HasPrefix(k, "TF_") || strings.HasPrefix(k, "AWS_") || strings.HasPrefix(k, "ARM_") || strings.HasPrefix(k, "GOOGLE_")) {
			continue
		}
		cmd.Env = append(cmd.Env, item)
	}
	cmd.Env = append(cmd.Env, extra...)
	stdout := &buffer{limit: maxBytes}
	cmd.Stdout = stdout
	if program == "/bin/sh" {
		cmd.Stderr = stdout
	}
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if stdout.exceeded {
		return nil, errors.New("output limit exceeded, narrow the request")
	}
	return stdout.data.Bytes(), err
}
