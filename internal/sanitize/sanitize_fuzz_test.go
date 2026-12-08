package sanitize_test

import (
	"strings"
	"testing"

	"github.com/opsllama/opsllama/internal/sanitize"
)

// FuzzScrubRedactBound checks that scrubbing never panics and never grows the
// text past MaxExpandedLen, the bound the tool output budgets rely on.
func FuzzScrubRedactBound(f *testing.F) {
	for _, seed := range []string{
		"",
		"plain log line without secrets",
		"password=hunter2 token: abc123",
		"Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.c2lnbmF0dXJlc2ln",
		"aws_access_key_id=AKIAIOSFODNN7EXAMPLE",
		"t=a t=b t=c t=d t=e",
		`secret = "quoted value" api_key='single'`,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, in string) {
		out := sanitize.ScrubRedact(in)
		if limit := sanitize.MaxExpandedLen(len(in)); len(in) > 0 && len(out) > limit {
			t.Fatalf("output length %d exceeds MaxExpandedLen(%d) = %d", len(out), len(in), limit)
		}
	})
}

// FuzzScrubRedactNoLeak plants well-known secret shapes inside arbitrary
// surrounding text and checks that none of them survive scrubbing.
func FuzzScrubRedactNoLeak(f *testing.F) {
	f.Add("level=info msg=", " done")
	f.Add("", "")
	f.Add("password=", "\n")
	f.Add("{\"k\":\"", "\"}")
	secrets := []struct{ lead, value string }{
		{"", "AKIAIOSFODNN7EXAMPLE"},
		{"", "ghp_1234567890abcdef1234567890abcdef1234"},
		{"Authorization: Bearer ", "s3cr3tT0kenValue123456"},
	}
	f.Fuzz(func(t *testing.T, prefix, suffix string) {
		for _, s := range secrets {
			in := prefix + " " + s.lead + s.value + " " + suffix
			if out := sanitize.ScrubRedact(in); strings.Contains(out, s.value) {
				t.Fatalf("secret %q survived scrubbing:\n in: %q\nout: %q", s.value, in, out)
			}
		}
	})
}
