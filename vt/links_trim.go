package vt

import "strings"

func overlapsByteSpan(spans []byteLinkSpan, startByte, endByte int) bool {
	for i := range spans {
		if startByte < spans[i].endByte && endByte > spans[i].startByte {
			return true
		}
	}
	return false
}

func overlapsAnyLink(links []DetectedLink, startCol, endCol int) bool {
	for _, l := range links {
		if startCol <= l.EndCol && endCol >= l.StartCol {
			return true
		}
	}
	return false
}

func trimFilePathTail(raw string) string {
	for raw != "" {
		last := raw[len(raw)-1]
		if last == '.' || last == ',' || last == ';' || last == ':' || last == '!' || last == '?' {
			raw = raw[:len(raw)-1]
			continue
		}
		break
	}
	if len(raw) < 3 || strings.HasPrefix(raw, "-") || isNumericDotted(raw) {
		return ""
	}
	if !strings.ContainsRune(raw, '/') && !strings.ContainsRune(raw, '.') {
		return ""
	}
	return raw
}

func isNumericDotted(s string) bool {
	for i := range len(s) {
		c := s[i]
		if (c < '0' || c > '9') && c != '.' {
			return false
		}
	}
	return true
}

func isUnbalancedTrailingCloser(s string) bool {
	if s == "" {
		return false
	}
	switch s[len(s)-1] {
	case ')':
		return strings.Count(s, ")") > strings.Count(s, "(")
	case ']':
		return strings.Count(s, "]") > strings.Count(s, "[")
	case '}':
		return strings.Count(s, "}") > strings.Count(s, "{")
	default:
		return false
	}
}

func trimFilePathBounds(raw string) (start, end int, ok bool) {
	start, end = afterUnmatchedOpener(raw), len(raw)
	for start < end && raw[start] == '[' && end > start+1 && raw[end-1] == ']' {
		start++
		end--
	}
	for end > start {
		sub := raw[start:end]
		last := sub[len(sub)-1]
		if last == '.' || last == ',' || last == ';' || last == ':' || last == '!' || last == '?' || isUnbalancedTrailingCloser(sub) {
			end--
			continue
		}
		break
	}
	return start, end, end-start >= 3
}

func afterUnmatchedOpener(s string) int {
	var open []int
	for i := range len(s) {
		switch s[i] {
		case '(', '[':
			open = append(open, i)
		case ')', ']':
			if len(open) > 0 {
				open = open[:len(open)-1]
			}
		}
	}
	if len(open) == 0 {
		return 0
	}
	return open[0] + 1
}

func startsInsidePath(line string, start int) bool {
	if start == 0 || (line[start] != '/' && line[start] != '~' && line[start] != '.') {
		return false
	}
	c := line[start-1]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || strings.IndexByte("._@+-)]", c) >= 0
}

func trimURLTail(raw string) string {
	for raw != "" {
		last := raw[len(raw)-1]
		if last == '.' || last == ',' || last == ';' || last == ':' || last == '!' || last == '?' || isUnbalancedTrailingCloser(raw) {
			raw = raw[:len(raw)-1]
			continue
		}
		return raw
	}
	return ""
}
