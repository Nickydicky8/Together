// Package browsers is the catalog of known browsers and the executables that implement them.
package browsers

import (
	_ "embed"
	"encoding/json"
	"sort"
	"strings"
)

//go:embed browsers.json
var raw []byte

type Browser struct {
	Label string   `json:"label"`
	Exes  []string `json:"exes"`
}

var catalog map[string]Browser

func init() {
	if err := json.Unmarshal(raw, &catalog); err != nil {
		panic("browsers.json is invalid: " + err.Error())
	}
}

func Known(key string) bool { _, ok := catalog[key]; return ok }

func Label(key string) string {
	if b, ok := catalog[key]; ok {
		return b.Label
	}
	return key
}

// BlockedExes returns the lower-case executable names of every known browser not in allowed.
func BlockedExes(allowed []string) []string {
	ok := map[string]bool{}
	for _, k := range allowed {
		ok[k] = true
	}
	var out []string
	for k, b := range catalog {
		if ok[k] {
			continue
		}
		for _, e := range b.Exes {
			out = append(out, strings.ToLower(e))
		}
	}
	sort.Strings(out)
	return out
}

// LabelForExe names the browser an executable belongs to (for user-facing messages).
func LabelForExe(exe string) string {
	exe = strings.ToLower(exe)
	for _, b := range catalog {
		for _, e := range b.Exes {
			if strings.ToLower(e) == exe {
				return b.Label
			}
		}
	}
	return exe
}

// AllowedLabels joins the labels of the allowed browsers for messages like "only Google Chrome".
func AllowedLabels(allowed []string) string {
	var l []string
	for _, k := range allowed {
		l = append(l, Label(k))
	}
	sort.Strings(l)
	return strings.Join(l, ", ")
}
