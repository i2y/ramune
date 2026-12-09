package nodecolor

import "testing"

// The depths were recorded from Node.js v26.14.0 with
// `env -i PATH=/opt/homebrew/bin:/usr/bin:/bin HOME=$HOME <vars> node -e`
// calling tty.WriteStream.prototype.getColorDepth().
var colorDepthNodeCases = []struct {
	name string
	env  map[string]string
	want int
}{
	{name: "empty", env: envVars(), want: 1},
	{name: "force-empty", env: envVars("FORCE_COLOR", ""), want: 4},
	{name: "force-1", env: envVars("FORCE_COLOR", "1"), want: 4},
	{name: "force-true", env: envVars("FORCE_COLOR", "true"), want: 4},
	{name: "force-2", env: envVars("FORCE_COLOR", "2"), want: 8},
	{name: "force-3", env: envVars("FORCE_COLOR", "3"), want: 24},
	{name: "force-0", env: envVars("FORCE_COLOR", "0"), want: 1},
	{name: "force-false", env: envVars("FORCE_COLOR", "false"), want: 1},
	{name: "force-yes", env: envVars("FORCE_COLOR", "yes"), want: 1},
	{name: "force-4", env: envVars("FORCE_COLOR", "4"), want: 1},
	{name: "force-TRUE", env: envVars("FORCE_COLOR", "TRUE"), want: 1},
	{name: "term-xterm-no-color-empty", env: envVars("TERM", "xterm", "NO_COLOR", ""), want: 4},
	{name: "term-xterm-no-color-0", env: envVars("TERM", "xterm", "NO_COLOR", "0"), want: 1},
	{name: "term-xterm-node-disable-empty", env: envVars("TERM", "xterm", "NODE_DISABLE_COLORS", ""), want: 4},
	{name: "term-xterm-node-disable-0", env: envVars("TERM", "xterm", "NODE_DISABLE_COLORS", "0"), want: 1},
	{name: "term-dumb", env: envVars("TERM", "dumb"), want: 1},
	{name: "term-dumb-force-2", env: envVars("TERM", "dumb", "FORCE_COLOR", "2"), want: 8},
	{name: "tmux", env: envVars("TMUX", "1"), want: 24},
	{name: "tmux-empty", env: envVars("TMUX", ""), want: 1},
	{name: "tmux-no-color", env: envVars("TMUX", "1", "NO_COLOR", "1"), want: 1},
	{name: "azure", env: envVars("TF_BUILD", "", "AGENT_NAME", ""), want: 4},
	{name: "azure-no-agent", env: envVars("TF_BUILD", "1"), want: 1},
	{name: "ci-empty", env: envVars("CI", ""), want: 1},
	{name: "ci-1", env: envVars("CI", "1"), want: 1},
	{name: "ci-github", env: envVars("CI", "true", "GITHUB_ACTIONS", "true"), want: 24},
	{name: "ci-github-without-ci", env: envVars("GITHUB_ACTIONS", "true"), want: 1},
	{name: "ci-gitlab", env: envVars("CI", "true", "GITLAB_CI", "true"), want: 8},
	{name: "ci-circle", env: envVars("CI", "true", "CIRCLECI", "true"), want: 24},
	{name: "ci-codeship", env: envVars("CI", "true", "CI_NAME", "codeship"), want: 8},
	{name: "codeship-without-ci", env: envVars("CI_NAME", "codeship"), want: 1},
	{name: "teamcity-empty", env: envVars("TEAMCITY_VERSION", ""), want: 1},
	{name: "teamcity-9", env: envVars("TEAMCITY_VERSION", "9.0.1"), want: 1},
	{name: "teamcity-9-1", env: envVars("TEAMCITY_VERSION", "9.1.0"), want: 4},
	{name: "teamcity-10", env: envVars("TEAMCITY_VERSION", "10.0"), want: 4},
	{name: "teamcity-2020", env: envVars("TEAMCITY_VERSION", "2020.2"), want: 4},
	{name: "iterm", env: envVars("TERM_PROGRAM", "iTerm.app"), want: 8},
	{name: "iterm-2", env: envVars("TERM_PROGRAM", "iTerm.app", "TERM_PROGRAM_VERSION", "2.9"), want: 8},
	{name: "iterm-3", env: envVars("TERM_PROGRAM", "iTerm.app", "TERM_PROGRAM_VERSION", "3.0"), want: 24},
	{name: "hyperterm", env: envVars("TERM_PROGRAM", "HyperTerm"), want: 24},
	{name: "macterm", env: envVars("TERM_PROGRAM", "MacTerm"), want: 24},
	{name: "apple-terminal", env: envVars("TERM_PROGRAM", "Apple_Terminal"), want: 8},
	{name: "colorterm-truecolor", env: envVars("COLORTERM", "truecolor"), want: 24},
	{name: "colorterm-24bit", env: envVars("COLORTERM", "24bit"), want: 24},
	{name: "colorterm-yes", env: envVars("COLORTERM", "yes"), want: 4},
	{name: "colorterm-empty", env: envVars("COLORTERM", ""), want: 1},
	{name: "term-truecolor", env: envVars("TERM", "xterm-truecolor"), want: 24},
	{name: "term-direct", env: envVars("TERM", "xterm-direct"), want: 4},
	{name: "term-xterm-256color", env: envVars("TERM", "xterm-256color"), want: 8},
	{name: "term-xterm", env: envVars("TERM", "xterm"), want: 4},
	{name: "term-screen", env: envVars("TERM", "screen"), want: 4},
	{name: "term-vt100", env: envVars("TERM", "vt100"), want: 4},
	{name: "term-ansi", env: envVars("TERM", "ansi"), want: 4},
	{name: "term-color", env: envVars("TERM", "foo-color"), want: 4},
	{name: "term-linux", env: envVars("TERM", "linux"), want: 4},
	{name: "term-rxvt", env: envVars("TERM", "rxvt-unicode"), want: 4},
	{name: "term-rxvt-unicode-24bit", env: envVars("TERM", "rxvt-unicode-24bit"), want: 24},
	{name: "term-kitty", env: envVars("TERM", "xterm-kitty"), want: 24},
	{name: "term-mosh", env: envVars("TERM", "mosh"), want: 24},
	{name: "term-st", env: envVars("TERM", "st"), want: 4},
	{name: "term-unknown", env: envVars("TERM", "unknown"), want: 1},
	{name: "term-empty", env: envVars("TERM", ""), want: 1},
	{name: "term-upper-xterm", env: envVars("TERM", "XTERM"), want: 4},
	{name: "term-upper-256", env: envVars("TERM", "XTERM-256COLOR"), want: 4},
	{name: "termprogram-over-colorterm", env: envVars("TERM_PROGRAM", "Apple_Terminal", "COLORTERM", "truecolor"), want: 8},
	{name: "colorterm16-under-xterm256", env: envVars("TERM", "xterm-256color", "COLORTERM", "yes"), want: 8},
	{name: "tmux-over-ci", env: envVars("TMUX", "1", "CI", "1", "GITHUB_ACTIONS", "1"), want: 24},
	{name: "ci-over-teamcity", env: envVars("CI", "1", "TEAMCITY_VERSION", "2020.2"), want: 1},
	{name: "azure-over-ci", env: envVars("TF_BUILD", "1", "AGENT_NAME", "a", "CI", "1", "GITHUB_ACTIONS", "1"), want: 4},
	{name: "force-invalid-over-tmux", env: envVars("FORCE_COLOR", "no", "TMUX", "1"), want: 1},
}

func envVars(pairs ...string) map[string]string {
	env := make(map[string]string, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		env[pairs[i]] = pairs[i+1]
	}
	return env
}

func TestGetColorDepthNodeCases(t *testing.T) {
	for _, tc := range colorDepthNodeCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := getColorDepth(tc.env, "darwin", ""); got != tc.want {
				t.Errorf("getColorDepth() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestShouldColorize(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
		tty  bool
		want bool
	}{
		{"pipe without force", envVars("TERM", "xterm"), false, false},
		{"pipe with force", envVars("FORCE_COLOR", "1"), false, true},
		{"pipe with invalid force", envVars("FORCE_COLOR", "yes"), false, false},
		{"terminal without variables", envVars(), true, false},
		{"terminal xterm", envVars("TERM", "xterm"), true, true},
		{"terminal dumb", envVars("TERM", "dumb"), true, false},
		{"terminal disabled", envVars("TERM", "xterm", "NO_COLOR", "1"), true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldColorize(tc.env, tc.tty, "darwin", ""); got != tc.want {
				t.Errorf("shouldColorize() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestGetColorDepthWindows(t *testing.T) {
	for _, tc := range []struct {
		release string
		want    int
	}{
		{"10.0.14931", 24},
		{"10.0.10586", 8},
		{"10.0.10585", 4},
		{"6.3.9600", 4},
	} {
		if got := getColorDepth(envVars(), "windows", tc.release); got != tc.want {
			t.Errorf("release %s: getColorDepth() = %d, want %d", tc.release, got, tc.want)
		}
	}
}
