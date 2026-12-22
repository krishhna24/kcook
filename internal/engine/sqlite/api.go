package sqlite

import (
	"os"
	"path/filepath"
	"regexp"
)

const APIHeader = "src/sqlite.h.in"

var (
	apiDefineRE  = regexp.MustCompile(`(?m)^[ \t]*#[ \t]*define[ \t]+([A-Za-z_][A-Za-z0-9_]*)`)
	apiFuncRE    = regexp.MustCompile(`\b(sqlite3_[A-Za-z0-9_]+)[ \t]*\(`)
	apiTypedefRE = regexp.MustCompile(`(?m)^[ \t]*typedef\b[^;]*?\b([A-Za-z_][A-Za-z0-9_]*)[ \t]*;`)
)

func APINames(root string) (map[string]bool, error) {
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(APIHeader)))
	if os.IsNotExist(err) {
		return map[string]bool{}, nil
	}
	if err != nil {
		return nil, err
	}
	return apiNames(b), nil
}

func apiNames(src []byte) map[string]bool {
	out := map[string]bool{}
	for _, re := range []*regexp.Regexp{apiDefineRE, apiFuncRE, apiTypedefRE} {
		for _, m := range re.FindAllSubmatch(src, -1) {
			out[string(m[1])] = true
		}
	}
	return out
}
