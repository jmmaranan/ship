//go:build !linux

package tui

func processTTY(_ int) string { return "" }
