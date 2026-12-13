package apple

import (
	"fmt"
	"strings"
)

func envName(name string) bool {
	return name != "" && envNameStart(name[0]) &&
		strings.Trim(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ_0123456789") == ""
}

func envNameStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// unescapeComposeLiteral validates that word contains no unescaped Compose
// variable references ($VAR or ${...}) and unescapes Compose's $$ -> $.
// Non-variable shell syntax such as $(...), $?, and $1 is Compose-literal and
// preserved unchanged.
func unescapeComposeLiteral(word string) (string, error) {
	if strings.ContainsRune(word, 0) {
		return "", fmt.Errorf("contains NUL")
	}
	var out strings.Builder
	out.Grow(len(word))
	for i := 0; i < len(word); {
		if word[i] != '$' {
			out.WriteByte(word[i])
			i++
			continue
		}
		if i+1 < len(word) && word[i+1] == '$' {
			out.WriteByte('$')
			i += 2
			continue
		}
		if i+1 < len(word) && (word[i+1] == '{' || envNameStart(word[i+1])) {
			return "", fmt.Errorf("unescaped variable reference")
		}
		out.WriteByte('$')
		i++
	}
	return out.String(), nil
}

func expandPodEnv(input string, env map[string]string) (string, error) {
	var out strings.Builder
	for input != "" {
		before, rest, hasDollar := strings.Cut(input, "$")
		out.WriteString(before)
		if !hasDollar {
			break
		}
		if strings.HasPrefix(rest, "$") {
			out.WriteByte('$')
			input = rest[1:]
			continue
		}
		if strings.HasPrefix(rest, "{") {
			end, depth := 1, 1
			for end < len(rest) && depth > 0 {
				switch rest[end] {
				case '{':
					depth++
				case '}':
					depth--
				}
				end++
			}
			if depth != 0 {
				return "", fmt.Errorf("unterminated environment reference")
			}
			value, err := podEnvExpression(rest[1:end-1], env)
			if err != nil {
				return "", err
			}
			out.WriteString(value)
			input = rest[end:]
			continue
		}
		if rest != "" && envNameStart(rest[0]) {
			end := 1
			for end < len(rest) && (envNameStart(rest[end]) || rest[end] >= '0' && rest[end] <= '9') {
				end++
			}
			out.WriteString(env[rest[:end]])
			input = rest[end:]
			continue
		}
		out.WriteByte('$')
		input = rest
	}
	return out.String(), nil
}

func podEnvExpression(expr string, env map[string]string) (string, error) {
	name := expr
	operator := ""
	operand := ""
	if i := strings.IndexAny(expr, ":-+?"); i >= 0 {
		name = expr[:i]
		rest := expr[i:]
		afterColon := strings.TrimPrefix(rest, ":")
		if afterColon == "" || !strings.ContainsAny(afterColon[:1], "-+?") {
			return "", fmt.Errorf("invalid environment reference for %q", name)
		}
		operator = rest[:len(rest)-len(afterColon)+1]
		operand = afterColon[1:]
	}
	if !envName(name) {
		return "", fmt.Errorf("invalid environment variable reference")
	}
	value, set := env[name]
	available := set && (!strings.HasPrefix(operator, ":") || value != "")
	switch strings.TrimPrefix(operator, ":") {
	case "":
		return value, nil
	case "-":
		if !available {
			return expandPodEnv(operand, env)
		}
	case "+":
		if available {
			return expandPodEnv(operand, env)
		}
		return "", nil
	case "?":
		if !available {
			return "", fmt.Errorf("required variable %s is missing", name)
		}
	}
	return value, nil
}
