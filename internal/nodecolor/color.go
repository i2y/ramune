// Package nodecolor translates Node.js's internal/tty.js color-depth rules.
package nodecolor

import (
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"golang.org/x/term"
)

const (
	Depth2   = 1
	Depth16  = 4
	Depth256 = 8
	Depth16m = 24
)

var termEnvs = map[string]int{
	"eterm": Depth16, "cons25": Depth16, "console": Depth16, "cygwin": Depth16,
	"dtterm": Depth16, "gnome": Depth16, "hurd": Depth16, "jfbterm": Depth16,
	"konsole": Depth16, "kterm": Depth16, "mlterm": Depth16, "mosh": Depth16m,
	"putty": Depth16, "st": Depth16, "rxvt-unicode-24bit": Depth16m,
	"terminator": Depth16m, "xterm-kitty": Depth16m,
}

var ciEnvs = []struct {
	name  string
	depth int
}{
	{"APPVEYOR", Depth256},
	{"BUILDKITE", Depth256},
	{"CIRCLECI", Depth16m},
	{"DRONE", Depth256},
	{"GITEA_ACTIONS", Depth16m},
	{"GITHUB_ACTIONS", Depth16m},
	{"GITLAB_CI", Depth256},
	{"TRAVIS", Depth256},
}

var termEnvPatterns = []*regexp.Regexp{
	regexp.MustCompile(`ansi`),
	regexp.MustCompile(`color`),
	regexp.MustCompile(`linux`),
	regexp.MustCompile(`direct`),
	regexp.MustCompile(`^con[0-9]*x[0-9]`),
	regexp.MustCompile(`^rxvt`),
	regexp.MustCompile(`^screen`),
	regexp.MustCompile(`^xterm`),
	regexp.MustCompile(`^vt100`),
	regexp.MustCompile(`^vt220`),
}

var teamcityColorPattern = regexp.MustCompile(`^(9\.(0*[1-9]\d*)\.|\d{2,}\.)`)
var itermOldPattern = regexp.MustCompile(`^[0-2]\.`)

func lookup(env map[string]string, name, platform string) (string, bool) {
	if value, ok := env[name]; ok || platform != "windows" {
		return value, ok
	}
	for key, value := range env {
		if strings.EqualFold(key, name) {
			return value, true
		}
	}
	return "", false
}

func has(env map[string]string, name, platform string) bool {
	_, ok := lookup(env, name, platform)
	return ok
}

func value(env map[string]string, name, platform string) string {
	value, _ := lookup(env, name, platform)
	return value
}

// GetColorDepth returns Node's color depth for env: 1, 4, 8 or 24.
func GetColorDepth(env map[string]string) int {
	return getColorDepth(env, runtime.GOOS, windowsRelease())
}

func getColorDepth(env map[string]string, platform, release string) int {
	if force, ok := lookup(env, "FORCE_COLOR", platform); ok {
		switch force {
		case "", "1", "true":
			return Depth16
		case "2":
			return Depth256
		case "3":
			return Depth16m
		default:
			return Depth2
		}
	}

	if (has(env, "NODE_DISABLE_COLORS", platform) && value(env, "NODE_DISABLE_COLORS", platform) != "") ||
		(has(env, "NO_COLOR", platform) && value(env, "NO_COLOR", platform) != "") ||
		value(env, "TERM", platform) == "dumb" {
		return Depth2
	}

	if platform == "windows" {
		parts := strings.SplitN(release, ".", 3)
		if len(parts) == 3 {
			major, _ := strconv.Atoi(parts[0])
			build, _ := strconv.Atoi(parts[2])
			if major >= 10 {
				if build >= 14931 {
					return Depth16m
				}
				if build >= 10586 {
					return Depth256
				}
			}
		}
		return Depth16
	}

	if value(env, "TMUX", platform) != "" {
		return Depth16m
	}
	if has(env, "TF_BUILD", platform) && has(env, "AGENT_NAME", platform) {
		return Depth16
	}
	if has(env, "CI", platform) {
		for _, provider := range ciEnvs {
			if has(env, provider.name, platform) {
				return provider.depth
			}
		}
		if value(env, "CI_NAME", platform) == "codeship" {
			return Depth256
		}
		return Depth2
	}
	if teamcity, ok := lookup(env, "TEAMCITY_VERSION", platform); ok {
		if teamcityColorPattern.MatchString(teamcity) {
			return Depth16
		}
		return Depth2
	}

	switch value(env, "TERM_PROGRAM", platform) {
	case "iTerm.app":
		version := value(env, "TERM_PROGRAM_VERSION", platform)
		if version == "" || itermOldPattern.MatchString(version) {
			return Depth256
		}
		return Depth16m
	case "HyperTerm", "MacTerm":
		return Depth16m
	case "Apple_Terminal":
		return Depth256
	}

	colorterm := value(env, "COLORTERM", platform)
	if colorterm == "truecolor" || colorterm == "24bit" {
		return Depth16m
	}
	if termValue := value(env, "TERM", platform); termValue != "" {
		if strings.Contains(termValue, "truecolor") {
			return Depth16m
		}
		if strings.HasPrefix(termValue, "xterm-256") {
			return Depth256
		}
		lower := strings.ToLower(termValue)
		if depth, ok := termEnvs[lower]; ok {
			return depth
		}
		for _, pattern := range termEnvPatterns {
			if pattern.MatchString(lower) {
				return Depth16
			}
		}
	}
	if colorterm != "" {
		return Depth16
	}
	return Depth2
}

func shouldColorize(env map[string]string, isTTY bool, platform, release string) bool {
	if _, ok := lookup(env, "FORCE_COLOR", platform); ok {
		return getColorDepth(env, platform, release) > Depth2
	}
	return isTTY && getColorDepth(env, platform, release) > Depth2
}

// ProcessEnvironment is the process environment as a presence-preserving map.
func ProcessEnvironment() map[string]string {
	pairs := os.Environ()
	env := make(map[string]string, len(pairs))
	for _, pair := range pairs {
		if i := strings.IndexByte(pair, '='); i >= 0 {
			env[pair[:i]] = pair[i+1:]
		}
	}
	return env
}

// ShouldColorize reports whether a stream with isTTY has more than two colors.
func ShouldColorize(env map[string]string, isTTY bool) bool {
	return shouldColorize(env, isTTY, runtime.GOOS, windowsRelease())
}

// ShouldColorizeFD is Node's shouldColorize for the process file descriptor fd.
func ShouldColorizeFD(fd int) bool {
	return ShouldColorize(ProcessEnvironment(), term.IsTerminal(fd))
}
