package model

import "testing"

func TestMatchAny(t *testing.T) {
	tests := []struct {
		name     string
		keywords []string
		text     string
		want     bool
	}{
		{"exact word", []string{"promo"}, "big promo today", true},
		{"case insensitive", []string{"PROMO"}, "big promo today", true},
		{"substring rejected", []string{"promo"}, "promotion today", false},
		{"suffix substring rejected", []string{"promo"}, "big nopromo", false},
		{"punctuation boundary", []string{"sale"}, "(sale!)", true},
		{"underscore is word char", []string{"sale"}, "pre_sale", false},
		{"digit is word char", []string{"sale"}, "sale2", false},
		{"unicode letter is word char", []string{"sale"}, "résale", false},
		{"start of text", []string{"hi"}, "hi there", true},
		{"end of text", []string{"hi"}, "say hi", true},
		{"regex meta quoted", []string{"c++"}, "learn c++ now", true},
		{"regex meta not wildcard", []string{"a.b"}, "axb", false},
		{"multi-word phrase", []string{"new year"}, "happy new year!", true},
		{"any of several", []string{"x", "promo"}, "promo", true},
		{"none match", []string{"x", "y"}, "promo", false},
		{"empty keywords", nil, "promo", false},
		{"blank keyword ignored", []string{"  ", ""}, "promo", false},
		{"empty text", []string{"promo"}, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MatchAny(tt.keywords, tt.text); got != tt.want {
				t.Errorf("MatchAny(%q, %q) = %v, want %v", tt.keywords, tt.text, got, tt.want)
			}
		})
	}
}
