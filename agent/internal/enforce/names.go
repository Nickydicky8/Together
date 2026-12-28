package enforce

import "regexp"

var validUser = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._@-]{0,63}$`)

// ValidUserName guards the one place a user name reaches a command line.
func ValidUserName(u string) bool { return validUser.MatchString(u) }
