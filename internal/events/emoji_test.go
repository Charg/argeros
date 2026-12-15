package events

import "testing"

func TestIsEmoji(t *testing.T) {
	for s, want := range map[string]bool{
		"🎳":             true,
		"🏖️":            true, // with a variation selector
		"👩‍🍳":           true, // a ZWJ sequence
		"👍🏽":            true, // with a skin tone
		"🧑🏽‍🤝‍🧑🏻":       true,
		"❤️":            true,
		"⭐":             true,
		"🇩🇰":            true,
		"🏴󠁧󠁢󠁳󠁣󠁴󠁿":       true,
		"":              false,
		":)":            false,
		"ab":            false,
		"a":             false,
		"🎳🎳":            false,
		"🎳 x":           false,
		" 🎳":            false,
		"🏽":             false, // a skin tone alone
		"\xe2\x80\x8d":  false,
		"🎳\xe2\x80\x8d": false,
		"🇩":             false,
		"🇩🇰🇸🇪":          false,
		"1️⃣":           false,
	} {
		if got := isEmoji(s); got != want {
			t.Errorf("isEmoji(%q) = %v, want %v", s, got, want)
		}
	}
}
