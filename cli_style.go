package main

import (
	"os"
	"strings"
)

func cliColorEnabled() bool {
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	fi, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

func ansiWrap(code, s string) string {
	if s == "" || !cliColorEnabled() {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func styleBold(s string) string   { return ansiWrap("1", s) }
func styleDim(s string) string    { return ansiWrap("2", s) }
func styleAccent(s string) string { return ansiWrap("38;2;129;140;248;1", s) }
func styleGreen(s string) string  { return ansiWrap("38;2;52;211;153;1", s) }
func styleRed(s string) string    { return ansiWrap("38;2;248;113;113;1", s) }

func styleProvider(name string) string {
	switch strings.ToLower(name) {
	case "claude", "claude-desktop":
		return ansiWrap("38;2;167;139;250;1", name)
	case "agy", "antigravity":
		return ansiWrap("38;2;129;140;248;1", name)
	case "codex":
		return ansiWrap("38;2;96;165;250;1", name)
	case "gemini":
		return ansiWrap("38;2;251;191;36;1", name)
	case "copilot":
		return ansiWrap("38;2;52;211;153;1", name)
	case "opencode":
		return ansiWrap("38;2;244;114;182;1", name)
	default:
		return ansiWrap("38;2;148;163;184;1", name)
	}
}
