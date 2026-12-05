package services

import "testing"

func BenchmarkCleanString(b *testing.B) {
	input := "Katy Perry — Firework (Official Music Video) [4K Remastered]"
	for b.Loop() {
		_ = CleanString(input)
	}
}

func BenchmarkStringSimilarity(b *testing.B) {
	a := "david guetta titanium feat sia official video"
	target := "titanium feat sia david guetta"
	for b.Loop() {
		_ = StringSimilarity(a, target)
	}
}

func BenchmarkParseISODurationSeconds(b *testing.B) {
	for b.Loop() {
		_ = ParseISODurationSeconds("PT3M48S")
	}
}
