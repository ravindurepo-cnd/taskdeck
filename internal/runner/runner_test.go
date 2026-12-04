package runner

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestExecReturnsOutputAndStandardError(t *testing.T) {
	output, err := Exec{}.Run(context.Background(), Command{Name: "sh",
		Arguments: []string{"-c", "cat; echo out; echo explained >&2; exit 3"}, Stdin: "in\n"})
	if output != "in\nout\n" || err == nil || !strings.Contains(err.Error(), "sh -c: explained") {
		t.Errorf("output = %q, err = %v", output, err)
	}
}

func TestExecTimesOut(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := Exec{}.Run(ctx, Command{Name: "sleep", Arguments: []string{"5"}})
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("err = %v", err)
	}
}
