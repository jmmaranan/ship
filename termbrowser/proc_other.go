//go:build !linux

package termbrowser

// AncestorPIDs returns just [pid] on platforms without /proc/<pid>/stat.
func AncestorPIDs(pid int) []int {
	if pid <= 0 {
		return nil
	}
	return []int{pid}
}

// ProcessTTY returns "" on platforms without Linux /proc TTY inspection.
func ProcessTTY(_ int) string { return "" }
