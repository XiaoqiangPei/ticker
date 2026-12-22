// Package cnsymbol normalizes China A-share symbols between user-facing forms
// (e.g. "600198", "600198.SH") and data-source-specific formats.
package cnsymbol

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

//nolint:gochecknoglobals
var suffixCodeRe = regexp.MustCompile(`^([0-9]{6})\.(SH|SS|SZ|BJ)$`)

//nolint:gochecknoglobals
var bareCodeRe = regexp.MustCompile(`^[0-9]{6}$`)

// Canonical returns the user-facing canonical form of an A-share symbol with
// an uppercase exchange suffix, e.g. "600198.SH" or "300608.SZ". Bare 6-digit
// codes are routed by leading digits: 60/68/9 -> SH, 00/30/2 -> SZ,
// 43/83/87/92 -> BJ.
func Canonical(input string) (string, error) {
	upper := strings.ToUpper(strings.TrimSpace(input))

	if match := suffixCodeRe.FindStringSubmatch(upper); match != nil {
		code, suffix := match[1], match[2]

		switch suffix {
		case "SH", "SS":
			return code + ".SH", nil
		case "SZ":
			return code + ".SZ", nil
		case "BJ":
			return code + ".BJ", nil
		}
	}

	if bareCodeRe.MatchString(upper) {
		if _, err := strconv.Atoi(upper); err != nil {
			return "", fmt.Errorf("无法识别的代码: %s", input)
		}

		switch {
		case strings.HasPrefix(upper, "60"), strings.HasPrefix(upper, "68"), strings.HasPrefix(upper, "9"):
			return upper + ".SH", nil
		case strings.HasPrefix(upper, "00"), strings.HasPrefix(upper, "30"), strings.HasPrefix(upper, "20"):
			return upper + ".SZ", nil
		case strings.HasPrefix(upper, "43"), strings.HasPrefix(upper, "83"), strings.HasPrefix(upper, "87"), strings.HasPrefix(upper, "92"):
			return upper + ".BJ", nil
		}

		return "", fmt.Errorf("无法识别的 A 股代码前缀: %s", input)
	}

	return "", fmt.Errorf("无法识别的 A 股代码: %s", input)
}

// Tencent converts a canonical symbol to the source symbol used by the
// mainland quote source, e.g. "600198.SH" -> "sh600198".
func Tencent(canonical string) string {
	upper := strings.ToUpper(strings.TrimSpace(canonical))

	if match := suffixCodeRe.FindStringSubmatch(upper); match != nil {
		code, suffix := match[1], match[2]

		switch suffix {
		case "SH", "SS":
			return "sh" + code
		case "SZ":
			return "sz" + code
		case "BJ":
			return "bj" + code
		}
	}

	return upper
}

// IsAShare reports whether the input looks like a China A-share symbol.
func IsAShare(input string) bool {
	_, err := Canonical(input)

	return err == nil
}
