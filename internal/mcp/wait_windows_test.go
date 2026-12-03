package mcp

import "testing"

func TestPatternDisplay(t *testing.T) {
	for _, tc := range []struct{ in, want string }{{"abc", "/abc/m"}, {"(?is)a/b", "/a\\/b/mis"}, {"(?m)^x$", "/^x$/m"}} {
		if got := patternDisplay(tc.in); got != tc.want {
			t.Errorf("%q: got %q want %q", tc.in, got, tc.want)
		}
	}
}
