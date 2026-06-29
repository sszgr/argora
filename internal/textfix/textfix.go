package textfix

import (
	"bytes"
	"sync"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

var (
	reverseOnce sync.Once
	reverseMap  map[rune][]byte
)

// RepairLikelyUTF8AsGBK repairs the common Windows failure mode where UTF-8
// Chinese text was decoded as GBK before reaching Argora. It is deliberately
// conservative so normal CJK text is left alone.
func RepairLikelyUTF8AsGBK(value string) string {
	if !looksLikeMojibake(value) {
		return value
	}
	encoded, ok := encodeMojibakeAsGB18030(value)
	if !ok || !utf8.Valid(encoded) {
		return value
	}
	candidate := string(encoded)
	if suspiciousScore(candidate) >= suspiciousScore(value) {
		return value
	}
	return candidate
}

func looksLikeMojibake(value string) bool {
	return suspiciousScore(value) >= 1
}

func suspiciousScore(value string) int {
	score := 0
	for _, r := range value {
		switch {
		case r >= 0xe000 && r <= 0xf8ff:
			score += 2
		case r == 0x20ac:
			score++
		case r == 0xfffd:
			score += 2
		}
	}
	return score
}

func encodeMojibakeAsGB18030(value string) ([]byte, bool) {
	var out []byte
	for _, r := range value {
		if r < utf8.RuneSelf {
			out = append(out, byte(r))
			continue
		}
		if r == 0x20ac {
			out = append(out, 0x80)
			continue
		}
		if mapped, ok := cp936PUABytes(r); ok {
			out = append(out, mapped...)
			continue
		}
		encoded, _, err := transform.String(simplifiedchinese.GBK.NewEncoder(), string(r))
		if err == nil {
			out = append(out, []byte(encoded)...)
			continue
		}
		if mapped, ok := reverseGB18030Rune(r); ok {
			out = append(out, mapped...)
			continue
		}
		return nil, false
	}
	return out, true
}

func cp936PUABytes(r rune) ([]byte, bool) {
	if r < 0xe000 || r > 0xe4c5 {
		return nil, false
	}
	offset := int(r - 0xe000)
	return []byte{byte(0xaa + offset/94), byte(0xa1 + offset%94)}, true
}

func reverseGB18030Rune(r rune) ([]byte, bool) {
	reverseOnce.Do(buildReverseGB18030Map)
	value, ok := reverseMap[r]
	return value, ok
}

func buildReverseGB18030Map() {
	reverseMap = map[rune][]byte{}
	decoder := simplifiedchinese.GBK.NewDecoder()
	for b := 0; b <= 0x7f; b++ {
		reverseMap[rune(b)] = []byte{byte(b)}
	}
	for b1 := 0x81; b1 <= 0xfe; b1++ {
		for b2 := 0x40; b2 <= 0xfe; b2++ {
			if b2 == 0x7f {
				continue
			}
			raw := []byte{byte(b1), byte(b2)}
			decoded, err := decoder.Bytes(raw)
			if err != nil || bytes.ContainsRune(decoded, utf8.RuneError) {
				continue
			}
			runes := []rune(string(decoded))
			if len(runes) == 1 {
				if _, exists := reverseMap[runes[0]]; !exists {
					reverseMap[runes[0]] = raw
				}
			}
		}
	}
}
