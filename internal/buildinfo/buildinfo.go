// Package buildinfo reports which Pannier a binary was built with, and
// compares dotted version numbers.
package buildinfo

import (
	"runtime/debug"
	"strconv"
	"strings"
)

const modulePath = "github.com/panniercms/pannier"

// Version reports the version of the Pannier module this binary was
// built with, or "devel" when it was built from a checkout.
func Version() string {
	info, found := debug.ReadBuildInfo()
	if !found {
		return "devel"
	}
	if info.Main.Path == modulePath && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	for _, dep := range info.Deps {
		if dep.Path != modulePath {
			continue
		}
		if dep.Replace != nil || dep.Version == "" || dep.Version == "(devel)" {
			return "devel"
		}
		return dep.Version
	}
	return "devel"
}

// Compare compares dotted numbers such as 1.27.4 and 1.27.
func Compare(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < max(len(pa), len(pb)); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x - y
		}
	}
	return 0
}
