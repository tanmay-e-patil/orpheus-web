package services

import (
	"math"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var whitespace = regexp.MustCompile(`\s+`)

func CleanString(input string) string {
	var b strings.Builder
	b.Grow(len(input))
	needSpace := false
	hasContent := false

	for i := 0; i < len(input); {
		c := input[i]
		if c < utf8.RuneSelf {
			i++
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' {
				if needSpace && hasContent {
					b.WriteByte(' ')
				}
				needSpace = false
				hasContent = true
				b.WriteByte(c)
			} else {
				needSpace = true
			}
			continue
		}
		r, size := utf8.DecodeRuneInString(input[i:])
		i += size
		r = unicode.ToLower(r)
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			if needSpace && hasContent {
				b.WriteByte(' ')
			}
			needSpace = false
			hasContent = true
			b.WriteRune(r)
		} else {
			needSpace = true
		}
	}
	return b.String()
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func StringSimilarity(a, b string) float64 {
	if a == b {
		return 1
	}
	if isASCII(a) && isASCII(b) {
		maxLen := max(len(a), len(b))
		if maxLen == 0 {
			return 1
		}
		return float64(maxLen-levenshteinASCII(a, b)) / float64(maxLen)
	}
	ar := []rune(a)
	br := []rune(b)
	maxLen := max(len(ar), len(br))
	if maxLen == 0 {
		return 1
	}
	return float64(maxLen-levenshteinRunes(ar, br)) / float64(maxLen)
}

func LevenshteinDistance(a, b string) int {
	if a == b {
		return 0
	}
	if isASCII(a) && isASCII(b) {
		return levenshteinASCII(a, b)
	}
	return levenshteinRunes([]rune(a), []rune(b))
}

func levenshteinASCII(a, b string) int {
	if len(a) > len(b) {
		a, b = b, a
	}
	m, n := len(a), len(b)
	if m == 0 {
		return n
	}
	var stack [128]int
	var prev []int
	if m+1 <= len(stack) {
		prev = stack[:m+1]
	} else {
		prev = make([]int, m+1)
	}
	for j := 0; j <= m; j++ {
		prev[j] = j
	}
	for i := 1; i <= n; i++ {
		bi := b[i-1]
		diag := prev[0]
		prev[0] = i
		for j := 1; j <= m; j++ {
			up := prev[j]
			if bi == a[j-1] {
				prev[j] = diag
			} else {
				cost := diag
				if prev[j-1] < cost {
					cost = prev[j-1]
				}
				if up < cost {
					cost = up
				}
				prev[j] = cost + 1
			}
			diag = up
		}
	}
	return prev[m]
}

func levenshteinRunes(a, b []rune) int {
	if len(a) > len(b) {
		a, b = b, a
	}
	m, n := len(a), len(b)
	if m == 0 {
		return n
	}
	var stack [128]int
	var prev []int
	if m+1 <= len(stack) {
		prev = stack[:m+1]
	} else {
		prev = make([]int, m+1)
	}
	for j := 0; j <= m; j++ {
		prev[j] = j
	}
	for i := 1; i <= n; i++ {
		bi := b[i-1]
		diag := prev[0]
		prev[0] = i
		for j := 1; j <= m; j++ {
			up := prev[j]
			if bi == a[j-1] {
				prev[j] = diag
			} else {
				cost := diag
				if prev[j-1] < cost {
					cost = prev[j-1]
				}
				if up < cost {
					cost = up
				}
				prev[j] = cost + 1
			}
			diag = up
		}
	}
	return prev[m]
}

func ParseISODurationSeconds(duration string) int {
	if len(duration) < 2 || duration[0] != 'P' || duration[1] != 'T' {
		return 0
	}
	i := 2
	n := len(duration)
	if i == n {
		return 0
	}

	var hours, minutes, secs int
	var frac float64
	stage := 0 // 0: H/M/S, 1: M/S, 2: S, 3: done

	for i < n {
		if stage >= 3 {
			return 0
		}
		start := i
		val := 0
		for i < n && duration[i] >= '0' && duration[i] <= '9' {
			val = val*10 + int(duration[i]-'0')
			i++
		}
		if i == start || i >= n {
			return 0
		}
		switch duration[i] {
		case 'H':
			if stage > 0 {
				return 0
			}
			hours = val
			stage = 1
			i++
		case 'M':
			if stage > 1 {
				return 0
			}
			minutes = val
			stage = 2
			i++
		case '.':
			i++
			fStart := i
			scale := 0.1
			fVal := 0.0
			for i < n && duration[i] >= '0' && duration[i] <= '9' {
				fVal += float64(duration[i]-'0') * scale
				scale *= 0.1
				i++
			}
			if i == fStart || i >= n || duration[i] != 'S' {
				return 0
			}
			secs = val
			frac = fVal
			stage = 3
			i++
		case 'S':
			secs = val
			stage = 3
			i++
		default:
			return 0
		}
	}

	total := hours*3600 + minutes*60 + secs
	if frac > 0 {
		return int(math.Round(float64(total) + frac))
	}
	return total
}

func ConfidenceFromScore(score int) string {
	switch {
	case score >= 70:
		return "high"
	case score >= 50:
		return "medium"
	case score > 0:
		return "low"
	default:
		return "none"
	}
}
