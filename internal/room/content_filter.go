package room

import (
	"io/fs"
	"regexp"
	"strings"
	"unicode"
)

var (
	secretText = regexp.MustCompile(`ghp_[A-Za-z0-9]{36}|github_pat_[A-Za-z0-9_]{10,}|sk-[A-Za-z0-9_-]{20,}|AKIA[0-9A-Z]{16}|-----BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY-----|xox[baprs]-[A-Za-z0-9-]+|(?i:(?:api[_-]?key|secret|token)[\s\p{Z}\x{FEFF}]*[:=][\s\p{Z}\x{FEFF}]*['"][A-Za-z0-9_-]{16,})`)
	codeText   = regexp.MustCompile("(?m)[{}`;]|=>|^[\\s\\p{Z}\\x{FEFF}]*(?:const|let|var|function|class|import|export|return|def|async|await|from|type|interface)\\s|^[\\s\\p{Z}\\x{FEFF}]*(?:if|for|while|switch|catch)\\s*\\(|^\\s*[\\w.$]+(?:\\s*\\([^\\n]*\\)\\s*:|\\s*[+*/?-]?=)")
)

// LooksLikeSecret reports a match against the Room post secret heuristic.
func LooksLikeSecret(text string) bool {
	return secretText.MatchString(text)
}

// UnsafeText checks the full field for the Room secret and code heuristics.
func UnsafeText(text string) bool {
	return LooksLikeSecret(text) || codeText.MatchString(text)
}

// SafeRelativePath checks a slash-separated literal for Room delivery.
func SafeRelativePath(path string) bool {
	return fs.ValidPath(path) && !strings.ContainsAny(path, "\\:~") &&
		strings.IndexFunc(path, unicode.IsControl) < 0 && !UnsafeText(path)
}
