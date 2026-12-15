package events

import "unicode"

// emojiBase are the runes that can start an emoji (or follow a ZWJ in one): the pictographic
// blocks and the older symbols that have an emoji presentation. Skin tones, regional indicators
// and tags are handled apart, since they only make an emoji with a base.
var emojiBase = &unicode.RangeTable{
	R16: []unicode.Range16{
		{Lo: 0x00a9, Hi: 0x00a9, Stride: 1}, // ©
		{Lo: 0x00ae, Hi: 0x00ae, Stride: 1}, // ®
		{Lo: 0x203c, Hi: 0x203c, Stride: 1}, // ‼
		{Lo: 0x2049, Hi: 0x2049, Stride: 1}, // ⁉
		{Lo: 0x2122, Hi: 0x2122, Stride: 1}, // ™
		{Lo: 0x2139, Hi: 0x2139, Stride: 1}, // ℹ
		{Lo: 0x2194, Hi: 0x21ff, Stride: 1}, // arrows
		{Lo: 0x2300, Hi: 0x23ff, Stride: 1}, // ⌚ ⏰
		{Lo: 0x24c2, Hi: 0x24c2, Stride: 1}, // Ⓜ
		{Lo: 0x25a0, Hi: 0x27bf, Stride: 1}, // shapes, ☀ ⚽, dingbats ✂ ❤
		{Lo: 0x2934, Hi: 0x2935, Stride: 1}, // ⤴ ⤵
		{Lo: 0x2b00, Hi: 0x2bff, Stride: 1}, // ⬛ ⭐
		{Lo: 0x3030, Hi: 0x3030, Stride: 1}, // 〰
		{Lo: 0x303d, Hi: 0x303d, Stride: 1}, // 〽
		{Lo: 0x3297, Hi: 0x3297, Stride: 1}, // ㊗
		{Lo: 0x3299, Hi: 0x3299, Stride: 1}, // ㊙
	},
	R32: []unicode.Range32{
		{Lo: 0x1f000, Hi: 0x1f1e5, Stride: 1}, // 🀄 🃏 🅰 🆗
		{Lo: 0x1f200, Hi: 0x1f3fa, Stride: 1}, // 🈁 … 🏺
		{Lo: 0x1f400, Hi: 0x1faff, Stride: 1}, // 🐀 … 🫿
	},
}

const (
	zwj        rune = 0x200d
	textStyle  rune = 0xfe0e
	emojiStyle rune = 0xfe0f
	blackFlag  rune = 0x1f3f4
	cancelTag  rune = 0xe007f
)

func isSkinTone(r rune) bool { return r >= 0x1f3fb && r <= 0x1f3ff }
func isRegional(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }
func isTag(r rune) bool      { return r >= 0xe0020 && r <= 0xe007e }

// isEmoji reports whether s is exactly one emoji: one grapheme cluster made only of emoji, ZWJs,
// variation selectors and skin-tone modifiers (🎳, 🏖️, 👩‍🍳, 👍🏽), or a flag (🇩🇰, 🏴󠁧󠁢󠁳󠁣󠁴󠁿).
func isEmoji(s string) bool {
	rs := []rune(s)
	if len(rs) == 2 && isRegional(rs[0]) && isRegional(rs[1]) {
		return true
	}
	i := 0
	// element reads one emoji with its modifiers, from rs[i].
	element := func() bool {
		if i >= len(rs) || !unicode.Is(emojiBase, rs[i]) {
			return false
		}
		base := rs[i]
		i++
		if i < len(rs) && (rs[i] == emojiStyle || rs[i] == textStyle) {
			i++
		}
		if i < len(rs) && isSkinTone(rs[i]) {
			i++
			if i < len(rs) && rs[i] == emojiStyle {
				i++
			}
		}
		if base == blackFlag && i < len(rs) && isTag(rs[i]) {
			for i < len(rs) && isTag(rs[i]) {
				i++
			}
			if i >= len(rs) || rs[i] != cancelTag {
				return false
			}
			i++
		}
		return true
	}
	if !element() {
		return false
	}
	for i < len(rs) && rs[i] == zwj {
		i++
		if !element() {
			return false
		}
	}
	return i == len(rs)
}
