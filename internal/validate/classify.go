package validate

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var diagRE = regexp.MustCompile(`^(.+?):(\d+):(?:(\d+):)?\s*(?:fatal )?error:\s*(.*)$`)

var toolErrRE = regexp.MustCompile(`^([\w.+-]+):\s*(?:fatal )?error:\s*(.*)$`)

var linkRules = []*regexp.Regexp{
	regexp.MustCompile("undefined reference to [`'‘\"]([^'’\"]+)['’\"]"),
	regexp.MustCompile(`undefined symbol:\s*(\S+)`),
	regexp.MustCompile("multiple definition of [`'‘\"]([^'’\"]+)['’\"]"),
	regexp.MustCompile(`duplicate symbol:?\s*'?([^'\s]+)'?`),
	regexp.MustCompile(`^\s*"_?([^"]+)", referenced from:`),
}

var linkSummaryRE = regexp.MustCompile(`ld returned \d+ exit status|linker command failed|Undefined symbols for architecture`)

type kindRule struct {
	kind Kind
	re   *regexp.Regexp
}

var kindRules = []kindRule{
	{KindUndeclared, regexp.MustCompile(`undeclared|implicit declaration of function|unknown type name|no member named|has no member named|use of undeclared`)},
	{KindRedefinition, regexp.MustCompile(`redefinition of|redeclared as different kind|duplicate member|duplicate case value`)},
	{KindTypeMismatch, regexp.MustCompile(`incompatible|makes pointer from integer|makes integer from pointer|conflicting types|` +
		`too few arguments|too many arguments|invalid operands|void value not ignored|subscripted value is|` +
		`invalid type argument|request for member|member reference base type|is not a function|lvalue required|` +
		`passing argument|initialization of .* from|assignment to .* from|returning .* from a function|` +
		`invalid conversion|cannot convert|used where .* is required`)},
	{KindSyntax, regexp.MustCompile(`expected|stray|missing terminating|unterminated|extraneous|invalid preprocessing directive|` +
		`without #if|unbalanced|parse error|syntax error|empty character constant|invalid suffix`)},
}

var quotedRE = regexp.MustCompile("[`'‘\"]([^'’\"]+)['’\"]")

func classifyMessage(msg string) Kind {
	for _, r := range kindRules {
		if r.re.MatchString(msg) {
			return r.kind
		}
	}
	return KindCompileError
}

var identRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func symbolOf(msg string) string {
	m := quotedRE.FindStringSubmatch(msg)
	if m == nil || !identRE.MatchString(m[1]) {
		return ""
	}
	return m[1]
}

func ParseCompilerOutput(out, root string) []Failure {
	var fails []Failure
	var cur *Failure
	sawLink, sawSummary := false, ""
	for line := range strings.SplitSeq(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		if m := matchLink(line); m != nil {
			fails = append(fails, *m)
			cur, sawLink = &fails[len(fails)-1], true
			continue
		}
		if linkSummaryRE.MatchString(line) {
			sawSummary = strings.TrimSpace(line)
			cur = nil
			continue
		}
		if m := diagRE.FindStringSubmatch(line); m != nil {
			ln, _ := strconv.Atoi(m[2])
			col, _ := strconv.Atoi(m[3])
			msg := strings.TrimSpace(m[4])
			fails = append(fails, Failure{
				Kind: classifyMessage(msg), File: relTo(root, m[1]), Line: ln, Col: col,
				Symbol: symbolOf(msg), Message: msg, Raw: line,
			})
			cur = &fails[len(fails)-1]
			continue
		}
		if m := toolErrRE.FindStringSubmatch(line); m != nil {
			msg := strings.TrimSpace(m[2])
			fails = append(fails, Failure{Kind: classifyMessage(msg), Message: m[1] + ": " + msg, Raw: line})
			cur = &fails[len(fails)-1]
			continue
		}
		if cur == nil || line == "" || strings.Contains(line, "warning:") || strings.HasSuffix(line, ":") ||
			strings.Count(cur.Raw, "\n") >= 8 {
			cur = nil
			continue
		}
		cur.Raw += "\n" + line
	}
	if !sawLink && sawSummary != "" {
		fails = append(fails, Failure{Kind: KindLinkError, Message: sawSummary, Raw: sawSummary})
	}
	return fails
}

func matchLink(line string) *Failure {
	for _, re := range linkRules {
		if m := re.FindStringSubmatch(line); m != nil {
			return &Failure{Kind: KindLinkError, Symbol: m[1], Message: strings.TrimSpace(line), Raw: line}
		}
	}
	return nil
}

func relTo(root, path string) string {
	if root == "" || !filepath.IsAbs(path) {
		return filepath.ToSlash(path)
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}
