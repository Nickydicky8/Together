package main

import "testing"

func TestSameAccount(t *testing.T) {
	if !sameAccount(`DESKTOP-1\Alex`, "alex") || !sameAccount("Alex", `PC\ALEX`) {
		t.Fatal("should match ignoring domain and case")
	}
	if sameAccount(`DESKTOP-1\Alex`, "kid") {
		t.Fatal("different accounts matched")
	}
}
