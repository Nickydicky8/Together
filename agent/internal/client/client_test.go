package client

import "testing"

func TestRefusesPlainHTTPUnlessAllowed(t *testing.T) {
	if _, err := New("http://100.64.0.1:8080", "t", false); err == nil {
		t.Fatal("plain http accepted by default")
	}
	if _, err := New("http://100.64.0.1:8080", "t", true); err != nil {
		t.Fatal(err)
	}
	if _, err := New("https://together.example.ts.net", "t", false); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"ftp://x", "not a url", ""} {
		if _, err := New(bad, "t", true); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
