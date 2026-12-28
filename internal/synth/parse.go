package synth

import (
	"regexp"
	"strings"
)

var fenceRE = regexp.MustCompile("(?ms)^[ \t]*```[ \t]*([A-Za-z0-9_+-]*)[ \t]*([A-Za-z_]*)[ \t]*\r?\n(.*?)\r?\n[ \t]*```[ \t]*$")

func ParseCode(reply string, u Unit) (Code, error) {
	var c Code
	var callbacks, regs []string
	for _, m := range fenceRE.FindAllStringSubmatch(reply, -1) {
		role := strings.ToLower(m[2])
		if role == "" {
			role = strings.ToLower(m[1])
		}
		body := strings.TrimSpace(m[3])
		switch role {
		case "helper":
			if body != "" {
				c.Helpers = append(c.Helpers, body)
			}
		case "callback":
			callbacks = append(callbacks, body)
		case "registration":
			regs = append(regs, body)
		}
	}
	switch len(callbacks) {
	case 0:
		return c, formatErr("no ```c callback block found")
	case 1:
		c.Callback = callbacks[0]
	default:
		return c, formatErr("%d callback blocks; send exactly one", len(callbacks))
	}
	if u.Callback != "" && !defines(c.Callback, u.Callback) {
		return c, formatErr("the callback block does not define %s(...)", u.Callback)
	}
	if strings.Count(c.Callback, "{") != strings.Count(c.Callback, "}") {
		return c, formatErr("the callback block has unbalanced braces")
	}
	if u.Registration != "" || u.SQLName != "" {
		if len(regs) != 1 {
			return c, formatErr("want exactly one ```c registration block, got %d", len(regs))
		}
		row := strings.TrimSpace(regs[0])
		if strings.Contains(row, "\n") {
			return c, formatErr("the registration block must be a single table row")
		}
		if u.Callback != "" && !regexp.MustCompile(`\b`+regexp.QuoteMeta(u.Callback)+`\b`).MatchString(row) {
			return c, formatErr("the registration row does not name %s", u.Callback)
		}
		if !strings.HasSuffix(row, ",") {
			row += ","
		}
		c.Registration = row
	}
	return c, nil
}

func defines(code, name string) bool {
	return regexp.MustCompile(`(?m)\b` + regexp.QuoteMeta(name) + `[ \t]*\(`).MatchString(code)
}
