package enforce

import "testing"

func TestValidUserName(t *testing.T) {
	for _, ok := range []string{"alex", "Alex Smith", "a.b-c_d", "user@example.com"} {
		if !ValidUserName(ok) {
			t.Errorf("%q should be valid", ok)
		}
	}
	for _, bad := range []string{"", "-rf", "a;b", "a&b", "a|b", "a\"b", "a\\b", "$(x)", "a/b", string(make([]byte, 80))} {
		if ValidUserName(bad) {
			t.Errorf("%q should be rejected", bad)
		}
	}
}
