package browsers

import (
	"slices"
	"testing"
)

func TestChromeOnlyBlocksFirefoxEdgeAndTheRest(t *testing.T) {
	b := BlockedExes([]string{"chrome"})
	for _, want := range []string{"firefox.exe", "msedge.exe", "brave.exe", "opera.exe", "vivaldi.exe"} {
		if !slices.Contains(b, want) {
			t.Errorf("%s should be blocked", want)
		}
	}
	for _, no := range []string{"chrome.exe", "msedgewebview2.exe", "notepad.exe"} {
		if slices.Contains(b, no) {
			t.Errorf("%s must not be blocked", no)
		}
	}
}

func TestAllowingEdgeUnblocksIt(t *testing.T) {
	if slices.Contains(BlockedExes([]string{"chrome", "edge"}), "msedge.exe") {
		t.Fatal("edge allowed but blocked")
	}
}

func TestLabels(t *testing.T) {
	if LabelForExe("MSEDGE.EXE") != "Microsoft Edge" || !Known("firefox") || Known("netscape") {
		t.Fatal("catalog lookups wrong")
	}
}
