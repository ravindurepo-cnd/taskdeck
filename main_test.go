package main

import (
	"strings"
	"testing"
)

func TestParseCommandLine(t *testing.T) {
	line, err := parseCommandLine(
		[]string{"Fix retries", "--next", "read logs", "code", "--due=tomorrow", "--wait"},
		[]string{"next", "due"}, []string{"wait"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(line.positionals, "|") != "Fix retries|code" || line.values["next"] != "read logs" ||
		line.values["due"] != "tomorrow" || !line.switches["wait"] {
		t.Errorf("line = %+v", line)
	}
	if _, err := parseCommandLine([]string{"--bogus"}, nil, nil); err == nil {
		t.Error("unknown flag accepted")
	}
	if _, err := parseCommandLine([]string{"--next"}, []string{"next"}, nil); err == nil {
		t.Error("flag without value accepted")
	}
}
