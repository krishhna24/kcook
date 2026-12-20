package csrc

import (
	"bytes"
	"strings"
)

func IsIdentStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func IsIdentByte(c byte) bool {
	return IsIdentStart(c) || c >= '0' && c <= '9'
}

func IsIdent(s string) bool {
	if s == "" || !IsIdentStart(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !IsIdentByte(s[i]) {
			return false
		}
	}
	return true
}

func SplitLines(src []byte) []string {
	if len(src) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(src), "\n"), "\n")
}

func LineOf(src []byte, off int) int {
	return bytes.Count(src[:off], []byte("\n")) + 1
}
