package handlers

import "testing"

func TestIfNoneMatchMatches(t *testing.T) {
	const etag = `"0123456789abcdef"`
	cases := []struct {
		header string
		want   bool
	}{
		{header: etag, want: true},
		{header: `W/` + etag, want: true},
		{header: `"other", W/` + etag, want: true},
		{header: `*`, want: true},
		{header: `"other"`, want: false},
		{header: ``, want: false},
	}
	for _, tc := range cases {
		if got := ifNoneMatchMatches(tc.header, etag); got != tc.want {
			t.Fatalf("ifNoneMatchMatches(%q, %q) = %v, want %v", tc.header, etag, got, tc.want)
		}
	}
}
